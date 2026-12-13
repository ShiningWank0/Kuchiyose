package app.kuchiyose.send

import android.content.Context
import android.os.Handler
import android.os.Looper
import android.webkit.CookieManager
import app.kuchiyose.api.ApiClient
import app.kuchiyose.api.Session
import app.kuchiyose.identity.IdentityClient
import app.kuchiyose.identity.Registration
import app.kuchiyose.identity.ServerCheck
import app.kuchiyose.identity.ServerStore
import app.kuchiyose.library.CopyBook
import app.kuchiyose.library.LibraryDb
import app.kuchiyose.library.LibrarySync
import app.kuchiyose.outbox.JsonText
import app.kuchiyose.outbox.OpKind
import app.kuchiyose.outbox.OpRequest
import app.kuchiyose.outbox.OutboxDb
import app.kuchiyose.outbox.PendingOp
import java.io.IOException
import java.util.concurrent.Executors

/**
 * 送る手順(§17.4)を、アプリの中で 1 つずつ行う。アプリを開いている間だけ動く。
 *
 * 1. サーバーを確かめる(§19.6)。
 * 2. ログインしているかを問い合わせる。できていなければ送らず、「ログインが必要です」と出す。
 * 3. 連携の仕上げ(POST /api/pair/complete)が残っていれば行う。
 * 4. 貯めた操作を古い順に 1 件ずつ送る。文字のデータを画像より先に。送るかどうかは回線の種類と設定(§17.3)で決める。
 * 5. 食い違ったものは「要確認」に入れる(§17.5)。
 * 6. 最後に端末内の蔵書データを取り直す(§17.6)。
 *
 * 状態は [State] で知らせる(画面の処理の上で呼ぶ)。
 */
class SyncEngine private constructor(private val context: Context) {
    enum class Login { CHECKING, LOGGED_IN, LOGGED_OUT, UNREACHABLE, CHANGED }

    /** 確かめてから送る設定の回線で、送るデータがあるとき。[network] の回線で [summary] を送ってよいかを聞く。 */
    data class Confirm(val network: NetworkKind, val kinds: Set<DataKind>, val summary: SendPlan.Summary)

    data class State(
        val session: Login = Login.CHECKING,
        val syncing: Boolean = false,
        val syncFailed: Boolean = false,
        val sending: Boolean = false,
        /** 送れなかった(つながらない・サーバーの誤り)。次に条件がそろったときに送り直す。 */
        val sendFailed: Boolean = false,
        /** 送る候補の量。 */
        val pending: SendPlan.Summary = SendPlan.Summary(SendPlan.Amount(), SendPlan.Amount()),
        val review: Int = 0,
        val confirm: Confirm? = null,
        /** 最後に反映された回で、買う予定の本を持っている本へ移した数(サーバーの `moved_from_wanted`)。 */
        val movedFromWanted: Int = 0,
    )

    fun interface Listener {
        fun onState(state: State)
    }

    private val main = Handler(Looper.getMainLooper())
    private val worker = Executors.newSingleThreadExecutor()
    private val listeners = LinkedHashSet<Listener>()
    private val identity = IdentityClient()

    // 画面の処理の上でだけ読み書きする。
    private var state = State()

    // 次の回にまとめる求め(worker の上でだけ読み書きする)。
    private val lock = Any()
    private var queued = false
    private var queuedForce = false
    private val confirmed = HashSet<DataKind>()

    // 確かめに「後で」と答えた回線。回線が変わるか、アプリを開き直すまで聞かない。
    @Volatile
    private var declined: NetworkKind? = null

    // 最後に送った表紙の中身(送る処理の 1 本の中だけで使う)。
    private var sentCover: ByteArray? = null

    // 今の回で反映された操作の数と、そのうち買う予定の本を移した数(送る処理の 1 本の中だけで使う)。
    private var roundApplied = 0
    private var roundMoved = 0

    @Volatile
    var foreground = false
        private set

    /** サーバーを確かめ、ログインが通っているか。画面の処理の上で読む。 */
    val loggedIn: Boolean
        get() = state.session == Login.LOGGED_IN

    fun addListener(l: Listener) {
        listeners.add(l)
        l.onState(state)
    }

    fun removeListener(l: Listener) {
        listeners.remove(l)
    }

    /** アプリが前に出た・後ろに下がった(KuchiyoseApp が知らせる)。 */
    fun setForeground(value: Boolean) {
        foreground = value
        if (value) {
            declined = null
            request()
        }
    }

    /** 回線が変わった。 */
    fun networkChanged() {
        declined = null
        request()
    }

    /** 条件を確かめて送る(開いたとき・回線が変わったとき・操作を貯めたとき)。[force] は「今すぐ送信」。 */
    fun request(force: Boolean = false) {
        synchronized(lock) {
            queuedForce = queuedForce || force
            if (queued) return
            queued = true
        }
        worker.execute { run() }
    }

    /** 確かめてから送る設定の回線で「送信」と答えた。 */
    fun confirm(kinds: Set<DataKind>) {
        synchronized(lock) { confirmed.addAll(kinds) }
        post { it.copy(confirm = null) }
        request()
    }

    /** 確かめに「後で」と答えた。 */
    fun decline(network: NetworkKind) {
        declined = network
        post { it.copy(confirm = null) }
    }

    /** 貯めた量と要確認の数を数え直して知らせる(要確認を片付けたときなど)。 */
    fun refreshCounts() {
        worker.execute { publishCounts(ServerStore(context).load()) }
    }

    private fun run() {
        val force: Boolean
        val allowConfirmed: Set<DataKind>
        synchronized(lock) {
            queued = false
            force = queuedForce
            queuedForce = false
            allowConfirmed = confirmed.toSet()
            confirmed.clear()
        }
        if (!foreground && !force) return
        val registration = ServerStore(context).load() ?: return
        val origin = registration.origin.value
        post { it.copy(session = Login.CHECKING) }

        val session = checkSession(registration)
        post { it.copy(session = session) }
        publishCounts(registration)
        if (session != Login.LOGGED_IN) return

        // 送るデータを決める(§17.3)。「今すぐ送信」は設定にかかわらず両方。
        val network = NetworkKind.current(context)
        val settings = SendSettings(context)
        val decision = SendPlan.decide(network) { n, d -> settings.get(n, d) }
        val allowed = if (force) DataKind.entries.toSet() else decision.auto + (decision.confirm intersect allowConfirmed)

        val outbox = OutboxDb.get(context)
        val library = LibraryDb.get(context)
        val api = apiClient(registration)
        // 連携し直す前の送信待ちを、送るか破棄するかまだ選んでいなければ送らない(§19.6)。蔵書データの取り直しはする。
        if (!ServerStore(context).isOutboxHeld()) {
            post { it.copy(sending = true, sendFailed = false) }
            roundApplied = 0
            roundMoved = 0
            val sent = sendAll(api, outbox, library, origin, allowed)
            // 何か反映された回だけ、移した数を替える(何も送らなかった回では、前の知らせを残す)。
            val moved = roundMoved
            val applied = roundApplied > 0
            post { it.copy(sending = false, sendFailed = sent == Sent.FAILED, movedFromWanted = if (applied) moved else it.movedFromWanted) }
            if (sent == Sent.LOGGED_OUT) {
                post { it.copy(session = Login.LOGGED_OUT) }
                publishCounts(registration)
                return
            }

            // 確かめてから送るデータが残っていれば、聞く。
            val waiting = decision.confirm - allowed
            if (!force && network != null && waiting.isNotEmpty() && declined != network) {
                val summary = SendPlan.summary(outbox.all(origin))
                if (waiting.any { summary.of(it).count > 0 }) {
                    post { it.copy(confirm = Confirm(network, waiting, summary)) }
                }
            }
        }

        post { it.copy(syncing = true, syncFailed = false) }
        val sync = LibrarySync(library, api, origin).run()
        post {
            it.copy(
                syncing = false,
                syncFailed = sync == LibrarySync.Result.FAILED,
                session = if (sync == LibrarySync.Result.LOGGED_OUT) Login.LOGGED_OUT else it.session,
            )
        }
        publishCounts(registration)
    }

    private fun checkSession(registration: Registration): Login {
        when (ServerCheck.check(identity, registration)) {
            ServerCheck.Result.CHANGED -> return Login.CHANGED
            ServerCheck.Result.UNREACHABLE -> return Login.UNREACHABLE
            ServerCheck.Result.OK -> Unit
        }
        val api = apiClient(registration)
        val r = api.get(Session.PATH)
        if (r is ApiClient.Result.Failed) return Login.UNREACHABLE
        if (r !is ApiClient.Result.Response || !Session.isLoggedIn(r.code, r.contentType, r.body)) return Login.LOGGED_OUT
        val store = ServerStore(context)
        if (store.isPairPending()) {
            val done = api.post(Session.PAIR_COMPLETE_PATH)
            // 204 は使用済みにできた、409 は有効なコードがもうない(切れた・使用済み)。どちらも仕上げは終わり。
            if (done is ApiClient.Result.Response && (done.code == 204 || done.code == 409)) store.clearPairPending()
        }
        return Login.LOGGED_IN
    }

    private enum class Sent { DONE, FAILED, LOGGED_OUT }

    /** 送れるものを 1 件ずつ送る。1 件ごとに貯めた操作を読み直す(結果で ID や版が付け替わるため)。 */
    private fun sendAll(api: ApiClient, outbox: OutboxDb, library: LibraryDb, origin: String, allowed: Set<DataKind>): Sent {
        repeat(MAX_OPS_PER_RUN) {
            // アプリを閉じたら、今の 1 件で止める。残りは次に条件がそろったときに送る。
            if (!foreground) return Sent.DONE
            val op = SendPlan.next(outbox.all(origin), allowed) ?: return Sent.DONE
            // 表紙のファイルが読めなかった操作は、要確認に入れて次へ。
            val r = send(api, outbox, op) ?: return@repeat
            if (r !is ApiClient.Result.Response) return Sent.FAILED
            when {
                r.code in 300..399 || r.code == 401 || r.code == 403 -> return Sent.LOGGED_OUT
                // 形の誤り・大きすぎる・画像でない: 送り直しても同じなので、要確認(破棄だけ)に入れる。
                r.code == 400 || r.code == 413 || r.code == 415 -> {
                    outbox.toReview(op, reviewJson("rejected", null, null, r.code))
                    return@repeat
                }
                r.code != 200 -> return Sent.FAILED
                !Session.isJsonOk(r.code, r.contentType) -> return Sent.LOGGED_OUT
            }
            val result = OpResult.parse(r.body, op.opId) ?: return Sent.FAILED
            if (result.status == OpResult.Status.APPLIED) {
                roundApplied++
                if (result.movedFromWanted) roundMoved++
            }
            handle(outbox, library, origin, op, result, r.body)
        }
        return Sent.DONE
    }

    /** 1 件を送る。表紙のファイルが読めなければ null(要確認に入れる)。 */
    private fun send(api: ApiClient, outbox: OutboxDb, op: PendingOp): ApiClient.Result? = if (op.kind == OpKind.COVER) {
        val file = outbox.coverFileOf(op)
        val bytes = try {
            file?.takeIf { it.length() in 1..MAX_COVER_BYTES }?.readBytes()
        } catch (e: IOException) {
            null
        }
        sentCover = bytes
        if (bytes == null) {
            outbox.toReview(op, reviewJson("rejected", null, null, null))
            null
        } else {
            api.post(OpRequest.coverPath(op), "image/jpeg", bytes, MAX_RESPONSE_BYTES)
        }
    } else {
        api.post(SYNC_OPERATIONS, "application/json", OpRequest.body(op).toByteArray(Charsets.UTF_8), MAX_RESPONSE_BYTES)
    }

    private fun handle(outbox: OutboxDb, library: LibraryDb, origin: String, op: PendingOp, result: OpResult, body: String) {
        when (result.status) {
            OpResult.Status.APPLIED -> {
                outbox.applied(op, result.bookId, result.bookVersion)
                val id = result.bookId ?: op.bookId
                when {
                    result.copy != null -> library.put(origin, result.copy)
                    // 削除した本・買う予定にした本は、写しから外す。
                    op.kind == OpKind.DELETE || result.bookOwnership == "wanted" -> library.remove(origin, id)
                }
                if (op.kind == OpKind.COVER) coverSent(outbox, origin, op)
            }
            OpResult.Status.DUPLICATE, OpResult.Status.CHANGED, OpResult.Status.DELETED, OpResult.Status.REJECTED -> {
                // 「登録し直す」に使えるよう、削除されていた本の写しを一緒に残す。
                val snapshot = if (result.status == OpResult.Status.DELETED) library.findById(origin, op.bookId) else null
                outbox.toReview(op, reviewJson(result.status.wire, body, snapshot, null))
            }
        }
    }

    /**
     * 送った表紙のファイルを消す。送っている間に撮り直されて中身が替わっていたら、消さずに新しい表紙を送る操作として貯め直す
     * (撮り直したときは、送っていない同じファイルの操作があるので、新しい操作を足していない)。
     */
    private fun coverSent(outbox: OutboxDb, origin: String, op: PendingOp) {
        val file = outbox.coverFileOf(op) ?: return
        val now = try {
            if (file.isFile) file.readBytes() else null
        } catch (e: IOException) {
            null
        }
        when {
            now == null -> Unit
            now.contentEquals(sentCover) -> file.delete()
            else -> outbox.addCover(origin, op.bookId, file)
        }
    }

    private fun publishCounts(registration: Registration?) {
        val ops = registration?.let { OutboxDb.get(context).all(it.origin.value) } ?: emptyList()
        val summary = SendPlan.summary(ops)
        val review = ops.count { it.state == app.kuchiyose.outbox.OpState.REVIEW }
        post { it.copy(pending = summary, review = review) }
    }

    private fun post(change: (State) -> State) {
        main.post {
            state = change(state)
            listeners.toList().forEach { it.onState(state) }
        }
    }

    private fun apiClient(registration: Registration) =
        ApiClient(registration.origin, { CookieManager.getInstance().getCookie(it) })

    companion object {
        private const val SYNC_OPERATIONS = "/api/sync/operations"

        // 1 回に送る数の上限(続きは次の回)。
        private const val MAX_OPS_PER_RUN = 10_000

        // サーバーの表紙の上限(8MB)。撮った表紙は 100KB ほど。
        private const val MAX_COVER_BYTES = 8L * 1024 * 1024

        // 結果の本文(重なりの本は最大 20 冊)。
        private const val MAX_RESPONSE_BYTES = 256 * 1024

        /** 要確認に残すもの: 結果の種類、サーバーの答え、削除されていた本の写し、HTTP の番号。 */
        fun reviewJson(status: String, response: String?, snapshot: CopyBook?, httpCode: Int?): String {
            val j = JsonText().string("status", status)
            if (response != null) j.raw("response", response)
            if (snapshot != null) j.raw("snapshot", copyJson(snapshot))
            if (httpCode != null) j.number("http", httpCode.toLong())
            return j.build()
        }

        fun copyJson(b: CopyBook): String = JsonText()
            .string("id", b.id).string("isbn", b.isbn).string("title", b.title).string("series", b.series)
            .string("title_norm", b.titleNorm).string("series_norm", b.seriesNorm)
            .string("volume", b.volume).string("edition_name", b.editionName).string("ownership", b.ownership.wire)
            .bool("format_paper", b.formatPaper).bool("format_ebook", b.formatEbook).bool("is_read", b.isRead)
            .strings("tags", b.tags).number("version", b.version.toLong()).build()

        @Volatile
        private var instance: SyncEngine? = null

        fun get(context: Context): SyncEngine =
            instance ?: synchronized(this) { instance ?: SyncEngine(context.applicationContext).also { instance = it } }
    }
}

package app.kuchiyose

import android.app.AlertDialog
import android.content.Intent
import android.os.Bundle
import android.view.View
import android.view.WindowInsets
import android.webkit.CookieManager
import android.webkit.WebStorage
import android.widget.Button
import android.widget.EditText
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import app.kuchiyose.api.ApiClient
import app.kuchiyose.api.Online
import app.kuchiyose.api.Releases
import app.kuchiyose.api.Session
import app.kuchiyose.cover.CoverStore
import app.kuchiyose.identity.IdentityClient
import app.kuchiyose.identity.IdentityVerifier
import app.kuchiyose.identity.Origin
import app.kuchiyose.identity.OriginException
import app.kuchiyose.identity.PairingCode
import app.kuchiyose.identity.PairingCodeException
import app.kuchiyose.identity.PairingQr
import app.kuchiyose.identity.Registration
import app.kuchiyose.identity.ServerCheck
import app.kuchiyose.identity.ServerStore
import app.kuchiyose.library.LibraryDb
import app.kuchiyose.outbox.OutboxDb
import app.kuchiyose.send.DataKind
import app.kuchiyose.send.SendPlan
import app.kuchiyose.send.SyncEngine
import java.util.Locale
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 最初の画面。サーバーと連携していなければ連携の画面を、連携していれば連携したサーバーとログインの状態を出す。
 * 連携は、QR コードを読むか、アドレスとコードを手で入れ、サーバーの確かめが通ったときだけ保存する。
 * ログインの画面を開く前と、Cookie を付けて問い合わせる前には、毎回サーバーを確かめ直す(新しいナンスの署名)。
 */
class MainActivity : ComponentActivity() {
    private lateinit var store: ServerStore
    private val client = IdentityClient()

    // 通信は画面の外の 1 本の処理で行う。画面を閉じたら止める。
    private val worker: ExecutorService = Executors.newSingleThreadExecutor()

    // 登録の QR コードを読む画面の結果。読んだ値は信じず、手で入れたときと同じ確かめを通す。
    private val scan = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        val text = result.data?.getStringExtra(PairingScanActivity.EXTRA_TEXT)
        if (result.resultCode != RESULT_OK || text == null) return@registerForActivityResult
        val pieces = PairingQr.parse(text) ?: return@registerForActivityResult
        // この画面が作り直されて登録の画面でなくなっていれば、登録の画面を出し直す。
        if (findViewById<EditText>(R.id.address) == null) showPairing(null)
        findViewById<EditText>(R.id.address).setText(pieces.address)
        findViewById<EditText>(R.id.code).setText(pieces.code)
        submit(pieces.address, pieces.code)
    }

    // ログインの画面の結果。ログインできたら、状態を問い合わせ直す(連携の仕上げもそこで行う)。
    private val login = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        SyncEngine.get(this).request()
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        // 画面を端まで描く。システムバーとキーボードの分の余白は自分で取る。
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        store = ServerStore(this)
        val registration = store.load()
        if (registration == null) showPairing(null) else showRegistered(registration, justPaired = false)
    }

    override fun onResume() {
        super.onResume()
        // 開いたときと、新刊の画面(やログインの画面)から戻ったときに、答えていない新刊の数を取り直す。
        refreshReleaseCount()
    }

    /**
     * 「新刊」のボタンに、答えていない新刊の数を出す(§15。Web の見出しの帯の数と同じ数)。
     * オンラインでサーバーの確かめとログインが通ったときだけ出し、取れない・0 なら数字を出さない。
     */
    private fun refreshReleaseCount() {
        if (findViewById<View>(R.id.releases) == null) return
        worker.execute {
            val total = Online.verifiedClient(this)?.let { api ->
                val r = api.get(Releases.UNANSWERED_COUNT_PATH, MAX_RELEASE_COUNT_BYTES) as? ApiClient.Result.Response
                if (r != null && Session.isJsonOk(r.code, r.contentType)) Releases.parse(r.body)?.total else null
            }
            mainExecutor.execute {
                if (isDestroyed) return@execute
                val button = findViewById<Button>(R.id.releases) ?: return@execute
                val n = Releases.badge(total)
                button.text = if (n == null) getString(R.string.releases_open) else getString(R.string.releases_open_count, n)
            }
        }
    }

    override fun onDestroy() {
        outboxDialog?.dismiss()
        outboxDialog = null
        worker.shutdownNow()
        super.onDestroy()
    }

    private fun setScreen(layout: Int) {
        setContentView(layout)
        findViewById<View>(R.id.root).setOnApplyWindowInsetsListener { view, insets ->
            val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
            val ime = insets.getInsets(WindowInsets.Type.ime())
            view.setPadding(bars.left, bars.top, bars.right, maxOf(bars.bottom, ime.bottom))
            insets
        }
        // 漢字が中国語の字形にならないよう、文字の言語を日本語にする(DESIGN.md の 3.1)。
        setJapanese(findViewById(R.id.root))
    }

    private fun setJapanese(view: View) {
        if (view is TextView) view.textLocale = Locale.JAPANESE
        if (view is android.view.ViewGroup) for (i in 0 until view.childCount) setJapanese(view.getChildAt(i))
    }

    private fun showRegistered(registration: Registration, justPaired: Boolean) {
        setScreen(R.layout.activity_main)
        findViewById<TextView>(R.id.notice).visibility = if (justPaired) View.VISIBLE else View.GONE
        findViewById<TextView>(R.id.host).text = registration.origin.displayHost + port(registration.origin)
        findViewById<TextView>(R.id.punycode).apply {
            visibility = if (registration.origin.isInternationalized) View.VISIBLE else View.GONE
            text = getString(R.string.registered_punycode, registration.origin.value)
        }
        // 登録し直すときも、新しい確かめが通るまでは今の登録を残す。
        findViewById<Button>(R.id.pair_again).setOnClickListener { showPairing(registration.origin) }
        findViewById<Button>(R.id.book_scan).setOnClickListener { startActivity(Intent(this, BookScanActivity::class.java)) }
        findViewById<Button>(R.id.manual_add).setOnClickListener { startActivity(Intent(this, ManualAddActivity::class.java)) }
        findViewById<Button>(R.id.shelf).setOnClickListener { startActivity(Intent(this, ShelfActivity::class.java)) }
        findViewById<Button>(R.id.search).setOnClickListener { startActivity(Intent(this, SearchActivity::class.java)) }
        findViewById<Button>(R.id.releases).setOnClickListener { startActivity(Intent(this, ReleasesActivity::class.java)) }
        findViewById<Button>(R.id.wanted).setOnClickListener { startActivity(Intent(this, WantedActivity::class.java)) }
        findViewById<Button>(R.id.login).setOnClickListener { openLogin(registration) }
        findViewById<Button>(R.id.send_settings).setOnClickListener { startActivity(Intent(this, SendSettingsActivity::class.java)) }
        findViewById<Button>(R.id.review).setOnClickListener { startActivity(Intent(this, ReviewActivity::class.java)) }
        val next = {
            if (justPaired) {
                // 連携の確かめが今通ったばかりなので、そのままログインの画面を開く。
                setSession(R.string.session_checking, error = false, canLogin = false)
                login.launch(Intent(this, LoginActivity::class.java))
            } else {
                SyncEngine.get(this).request()
            }
        }
        // 連携し直す前の送信待ちが残っていれば、先に送るか破棄するかを選ぶ(§19.6)。
        // 連携し直したときに残っていたもの(同じサーバーでも)と、前のサーバー宛てのものを数える。
        val origin = registration.origin.value
        worker.execute {
            val held = store.isOutboxHeld()
            val count = OutboxDb.get(this).count(if (held) null else origin)
            mainExecutor.execute {
                if (isDestroyed) return@execute
                when {
                    count > 0 -> askOutbox(origin, held, count, next)
                    held -> worker.execute {
                        store.clearOutboxHeld()
                        mainExecutor.execute { if (!isDestroyed) next() }
                    }
                    else -> next()
                }
            }
        }
    }

    private var outboxDialog: AlertDialog? = null

    /** 連携し直す前の送信待ち(要確認も含む)を、新しいサーバーに送るか破棄するかを選ぶ。 */
    private fun askOutbox(origin: String, held: Boolean, count: Int, next: () -> Unit) {
        outboxDialog?.dismiss()
        outboxDialog = AlertDialog.Builder(this)
            .setTitle(R.string.repair_outbox_title)
            .setMessage(getString(R.string.repair_outbox_message, count))
            .setPositiveButton(R.string.repair_outbox_send) { _, _ -> settleOutbox(origin, held, send = true, next) }
            .setNegativeButton(R.string.repair_outbox_discard) { _, _ -> settleOutbox(origin, held, send = false, next) }
            .setOnDismissListener { outboxDialog = null }
            .setCancelable(false)
            .show()
    }

    /**
     * 送るなら、宛先を今のサーバーに付け替える(表紙のファイルも残す)。破棄なら、操作と表紙のファイルを消す。
     * 連携し直したときに残っていたものなら全部を、そうでなければ前のサーバー宛てのものだけを扱う。
     */
    private fun settleOutbox(origin: String, held: Boolean, send: Boolean, next: () -> Unit) {
        worker.execute {
            val outbox = OutboxDb.get(this)
            if (send) {
                outbox.retarget(origin)
            } else {
                outbox.discard(if (held) null else origin)
                // 連携し直す前の表紙は、前のサーバーの本に結び付いているので全部消す。
                if (held) CoverStore.forApp(this).clear()
            }
            store.clearOutboxHeld()
            mainExecutor.execute { if (!isDestroyed) next() }
        }
    }

    // 送る手順の状態を、この画面に出す。
    private val engineListener = SyncEngine.Listener { render(it) }
    private var confirmDialog: AlertDialog? = null

    override fun onStart() {
        super.onStart()
        SyncEngine.get(this).addListener(engineListener)
    }

    override fun onStop() {
        SyncEngine.get(this).removeListener(engineListener)
        confirmDialog?.dismiss()
        confirmDialog = null
        super.onStop()
    }

    /** 送る手順の状態を出す。連携した後の画面でなければ何もしない。 */
    private fun render(state: SyncEngine.State) {
        if (findViewById<View>(R.id.session) == null) return
        when (state.session) {
            SyncEngine.Login.CHECKING -> setSession(R.string.session_checking, error = false, canLogin = false)
            SyncEngine.Login.LOGGED_IN -> setSession(R.string.session_ok, error = false, canLogin = false)
            SyncEngine.Login.LOGGED_OUT -> setSession(R.string.session_needed, error = false, canLogin = true)
            SyncEngine.Login.UNREACHABLE -> setSession(R.string.pairing_network, error = true, canLogin = true)
            SyncEngine.Login.CHANGED -> setSession(R.string.server_changed, error = true, canLogin = false)
        }
        findViewById<TextView>(R.id.sync).apply {
            val message = when {
                state.sending -> getString(R.string.send_running)
                state.syncing -> getString(R.string.sync_running)
                state.sendFailed -> getString(R.string.send_failed)
                state.syncFailed -> getString(R.string.sync_failed)
                // 送った追加で、サーバーが買う予定の本を持っている本へ移したとき(§8)。
                state.movedFromWanted > 0 -> getString(R.string.send_moved_from_wanted, state.movedFromWanted)
                else -> null
            }
            visibility = if (message == null) View.GONE else View.VISIBLE
            if (message != null) text = message
            val error = !state.sending && !state.syncing && (state.sendFailed || state.syncFailed)
            setTextColor(getColor(if (error) R.color.danger else R.color.text_muted))
        }
        val count = state.pending.text.count + state.pending.image.count
        findViewById<TextView>(R.id.pending).apply {
            visibility = if (count > 0) View.VISIBLE else View.GONE
            text = getString(R.string.send_pending, count)
        }
        findViewById<Button>(R.id.send_now).apply {
            visibility = if (count > 0 && state.session != SyncEngine.Login.CHANGED) View.VISIBLE else View.GONE
            isEnabled = !state.sending
            setOnClickListener { confirmSendNow(state.pending) }
        }
        findViewById<Button>(R.id.review).apply {
            visibility = if (state.review > 0) View.VISIBLE else View.GONE
            text = getString(R.string.review_open, state.review)
        }
        val confirm = state.confirm
        if (confirm == null) {
            confirmDialog?.dismiss()
            confirmDialog = null
        } else if (confirmDialog == null) {
            // 確かめてから送る設定の回線(§17.3)。件数とおおよその容量を出して聞く。
            confirmDialog = AlertDialog.Builder(this)
                .setTitle(R.string.send_confirm_title)
                .setMessage(
                    getString(R.string.send_confirm_network, getString(SendSettingsActivity.networkLabel(confirm.network))) +
                        "\n" + amounts(confirm.summary, confirm.kinds),
                )
                .setPositiveButton(R.string.send_confirm_ok) { _, _ -> SyncEngine.get(this).confirm(confirm.kinds) }
                .setNegativeButton(R.string.send_confirm_later) { _, _ -> SyncEngine.get(this).decline(confirm.network) }
                .setOnDismissListener { confirmDialog = null }
                .setCancelable(false)
                .show()
        }
    }

    /** 「今すぐ送信」(§17.3): 設定にかかわらず送る。件数とおおよその容量を出して確かめる。 */
    private fun confirmSendNow(summary: SendPlan.Summary) {
        AlertDialog.Builder(this)
            .setTitle(R.string.send_now)
            .setMessage(getString(R.string.send_now_message) + "\n" + amounts(summary, DataKind.entries.toSet()))
            .setPositiveButton(R.string.send_confirm_ok) { _, _ -> SyncEngine.get(this).request(force = true) }
            .setNegativeButton(R.string.send_settings_cancel, null)
            .show()
    }

    private fun amounts(summary: SendPlan.Summary, kinds: Set<DataKind>): String = buildList {
        if (DataKind.TEXT in kinds && summary.text.count > 0) {
            add(getString(R.string.send_amount_text, summary.text.count, size(summary.text.bytes)))
        }
        if (DataKind.IMAGE in kinds && summary.image.count > 0) {
            add(getString(R.string.send_amount_image, summary.image.count, size(summary.image.bytes)))
        }
    }.joinToString("\n")

    /** おおよその容量(KB・MB)。 */
    private fun size(bytes: Long): String {
        val kb = maxOf(1, (bytes + 1023) / 1024)
        return if (kb < 1024) "${kb}KB" else String.format(Locale.ROOT, "%.1fMB", kb / 1024.0)
    }

    /** ログインの画面を開く前に、サーバーを確かめ直す。 */
    private fun openLogin(registration: Registration) {
        setSession(R.string.session_checking, error = false, canLogin = false)
        worker.execute {
            val check = ServerCheck.check(client, registration)
            mainExecutor.execute {
                if (isDestroyed || findViewById<View>(R.id.session) == null) return@execute
                when (check) {
                    ServerCheck.Result.OK -> login.launch(Intent(this, LoginActivity::class.java))
                    ServerCheck.Result.CHANGED -> setSession(R.string.server_changed, error = true, canLogin = false)
                    ServerCheck.Result.UNREACHABLE -> setSession(R.string.pairing_network, error = true, canLogin = true)
                }
            }
        }
    }

    private fun setSession(message: Int, error: Boolean, canLogin: Boolean) {
        findViewById<TextView>(R.id.session).apply {
            setText(message)
            setTextColor(getColor(if (error) R.color.danger else R.color.text_muted))
        }
        findViewById<Button>(R.id.login).visibility = if (canLogin) View.VISIBLE else View.GONE
    }

    private fun port(origin: Origin): String = origin.value.removePrefix("https://").removePrefix(origin.host)

    private fun showPairing(prefill: Origin?) {
        setScreen(R.layout.activity_pairing)
        val address = findViewById<EditText>(R.id.address)
        val code = findViewById<EditText>(R.id.code)
        if (prefill != null) address.setText(prefill.value.removePrefix("https://"))
        findViewById<Button>(R.id.submit).setOnClickListener { submit(address.text.toString(), code.text.toString()) }
        findViewById<Button>(R.id.scan).setOnClickListener { scan.launch(Intent(this, PairingScanActivity::class.java)) }
    }

    private fun submit(addressInput: String, codeInput: String) {
        val origin = try {
            Origin.parse(addressInput)
        } catch (e: OriginException) {
            showError(
                when (e.reason) {
                    OriginException.Reason.EMPTY -> R.string.origin_empty
                    OriginException.Reason.NOT_HTTPS -> R.string.origin_not_https
                    OriginException.Reason.NOT_HOST_ONLY -> R.string.origin_not_host_only
                    OriginException.Reason.BAD_PORT -> R.string.origin_bad_port
                    OriginException.Reason.BAD_HOST -> R.string.origin_bad_host
                },
            )
            return
        }
        val code = try {
            PairingCode.normalize(codeInput)
        } catch (e: PairingCodeException) {
            showError(
                when (e.reason) {
                    PairingCodeException.Reason.LENGTH -> R.string.code_length
                    PairingCodeException.Reason.CHARACTERS -> R.string.code_characters
                },
            )
            return
        }
        if (!origin.isInternationalized) {
            pair(origin, code)
            return
        }
        // 国際化ドメイン名は、元の文字と Punycode の両方を出して確かめてもらう。
        AlertDialog.Builder(this)
            .setTitle(R.string.idn_title)
            .setMessage(getString(R.string.idn_message, origin.displayHost, origin.host))
            .setPositiveButton(R.string.idn_continue) { _, _ -> pair(origin, code) }
            .setNegativeButton(R.string.idn_fix, null)
            .show()
    }

    /** 確かめの結果。 */
    private sealed interface Outcome {
        class Paired(val registration: Registration) : Outcome
        class Error(val message: String) : Outcome
    }

    private fun pair(origin: Origin, code: String) {
        val submit = findViewById<Button>(R.id.submit)
        val scanButton = findViewById<Button>(R.id.scan)
        submit.isEnabled = false
        scanButton.isEnabled = false
        showMessage(getString(R.string.pairing_checking), error = false)
        worker.execute {
            val outcome = verifyServer(origin, code)
            // 連携できたら、前のサーバーの蔵書データを消す(取り直しは、ログインの後に新しいサーバーから行う)。
            // 送信待ちが残っていれば、送るか破棄するかを選ぶまで送らない(§19.6)。表紙のファイルも、選ぶまで残す。
            // 送信待ちが無ければ、送信待ちの表紙は前のサーバーの本に結び付いているので消す。
            val held = outcome is Outcome.Paired && OutboxDb.get(this).count() > 0
            if (outcome is Outcome.Paired) {
                LibraryDb.get(this).clear()
                if (!held) CoverStore.forApp(this).clear()
            }
            mainExecutor.execute {
                if (isDestroyed) return@execute
                when (outcome) {
                    is Outcome.Paired -> {
                        // 前のサーバーのログインの Cookie と WebView の保存したデータは消す。
                        CookieManager.getInstance().removeAllCookies(null)
                        WebStorage.getInstance().deleteAllData()
                        store.save(outcome.registration, pairPending = true, outboxHeld = held)
                        showRegistered(outcome.registration, justPaired = true)
                    }
                    is Outcome.Error -> {
                        submit.isEnabled = true
                        scanButton.isEnabled = true
                        showMessage(outcome.message, error = true)
                    }
                }
            }
        }
    }

    /** 新しいナンスで問い合わせ、署名と登録の証明を確かめる。画面の外の処理で呼ぶ。 */
    private fun verifyServer(origin: Origin, code: String): Outcome {
        val nonce = IdentityVerifier.newNonce()
        val error = when (val result = client.fetch(origin, nonce)) {
            is IdentityClient.Result.Ok -> {
                val publicKey = IdentityVerifier.verifyPairing(origin, nonce, code, result.response)
                if (publicKey != null) return Outcome.Paired(Registration(origin, publicKey))
                getString(R.string.pairing_not_this_server)
            }
            is IdentityClient.Result.Status -> when (result.code) {
                404 -> getString(R.string.pairing_not_found)
                429 -> getString(R.string.pairing_too_many)
                else -> getString(R.string.pairing_status, result.code)
            }
            IdentityClient.Result.Malformed -> getString(R.string.pairing_not_this_server)
            is IdentityClient.Result.Failed ->
                getString(if (result.tls) R.string.pairing_tls else R.string.pairing_network)
        }
        return Outcome.Error(error)
    }

    private fun showError(message: Int) = showMessage(getString(message), error = true)

    private fun showMessage(text: String, error: Boolean) {
        findViewById<TextView>(R.id.message).apply {
            this.text = text
            setTextColor(if (error) getColor(R.color.danger) else getColor(R.color.text_muted))
            visibility = View.VISIBLE
        }
    }
}

/** 答えていない新刊の数の問い合わせの答えの上限(一覧は 1 件だけなので小さい)。 */
private const val MAX_RELEASE_COUNT_BYTES = 64 * 1024

package app.kuchiyose

import android.Manifest
import android.content.Intent
import android.content.res.ColorStateList
import android.graphics.Typeface
import android.os.Bundle
import android.util.TypedValue
import android.view.View
import android.view.ViewGroup
import android.view.ViewOutlineProvider
import android.view.WindowInsets
import android.widget.Button
import android.widget.ImageView
import android.webkit.CookieManager
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.camera.view.PreviewView
import app.kuchiyose.api.ApiClient
import app.kuchiyose.api.CoverPath
import app.kuchiyose.cover.CoverDecode
import app.kuchiyose.identity.Origin
import app.kuchiyose.identity.ServerStore
import app.kuchiyose.isbn.ConsecutiveMatch
import app.kuchiyose.isbn.Isbn
import app.kuchiyose.library.LibraryDb
import app.kuchiyose.library.OnlineCheck
import app.kuchiyose.library.OwnershipStatus
import app.kuchiyose.outbox.NewBook
import app.kuchiyose.outbox.OutboxDb
import app.kuchiyose.outbox.PendingOverlay
import app.kuchiyose.outbox.TargetOwnership
import app.kuchiyose.send.SendPlan
import app.kuchiyose.send.SyncEngine
import app.kuchiyose.scan.BarcodeAnalyzer
import app.kuchiyose.scan.CameraScanner
import app.kuchiyose.ui.BookText
import com.google.mlkit.vision.barcode.common.Barcode
import java.util.Locale
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 本のバーコードを読む画面。今は「確認だけ」のモードだけで、読んでも登録しない。
 * 続けて何冊も読めるよう、読んだ後も閉じずに読み続ける。
 * 所持状況は、まず端末内の蔵書データ(§17.6)に、まだ送っていない操作を重ねて出す(オフラインでも出せる)。
 * ログインが通っていれば、続けてサーバーの確認の API に問い合わせ、答えが来たらその判定に替える
 * (「別の版を所持しています」はサーバーだけが分かる)。
 * 読んだ本は、ボタンで「所持として登録」「購入予定に追加」できる(Web の確認の画面と同じ)。登録は操作として貯め、後で送る。
 * 登録した後は「表紙を撮影」で、その本の表紙をその場で撮れる(§8 の 5・6。撮った表紙も貯めて後で送る)。
 * サーバーの答えがあれば、サーバーが情報源から引いたタイトル・著者・出版社・発売日も出す(Web のスキャンの札と同じ並び)。
 * 情報源の表紙が取れれば、書誌の左に出す(取れなければ場所ごと消す)。
 * 続けて読むときのために、この画面で登録した本の数と未送信の件数を控えめな 1 行で出す。
 */
class BookScanActivity : ComponentActivity() {
    private var scanner: CameraScanner? = null
    private val match = ConsecutiveMatch()

    // 蔵書データを引く処理。画面を閉じたら止める。
    private val worker: ExecutorService = Executors.newSingleThreadExecutor()

    // サーバーへの問い合わせ(30 秒ほどかかることがある)。登録のボタンを待たせないよう、蔵書データの処理と分ける。
    private val checker: ExecutorService = Executors.newSingleThreadExecutor()

    // 情報源の表紙を取る。表紙を待つ間も、次の本の問い合わせを待たせないよう、問い合わせと分ける。
    private val coverLoader: ExecutorService = Executors.newSingleThreadExecutor()

    // この画面で登録のボタンを押した本の数(画面の処理の上でだけ読み書きする)。画面が作り直されたら数え直す。
    private var registered = 0

    // 送る手順が知らせる未送信の件数を、件数の行に映す。
    private val engineListener = SyncEngine.Listener { state ->
        showSessionCount(state.pending.text.count + state.pending.image.count)
    }

    private val permission = registerForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (granted) startCamera() else showMessage(R.string.book_scan_no_permission)
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_book_scan)
        findViewById<View>(R.id.root).setOnApplyWindowInsetsListener { _, insets ->
            val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
            findViewById<View>(R.id.panel).setPadding(bars.left, 0, bars.right, bars.bottom)
            insets
        }
        setJapanese(findViewById(R.id.panel))
        findViewById<Button>(R.id.close).setOnClickListener { finish() }

        findViewById<ImageView>(R.id.book_cover).apply {
            outlineProvider = ViewOutlineProvider.BOUNDS
            clipToOutline = true
        }

        if (CameraScanner.hasPermission(this)) startCamera() else permission.launch(Manifest.permission.CAMERA)
    }

    override fun onStart() {
        super.onStart()
        SyncEngine.get(this).addListener(engineListener)
    }

    override fun onStop() {
        SyncEngine.get(this).removeListener(engineListener)
        super.onStop()
    }

    override fun onDestroy() {
        scanner?.close()
        worker.shutdownNow()
        checker.shutdownNow()
        coverLoader.shutdownNow()
        super.onDestroy()
    }

    private fun setJapanese(view: View) {
        if (view is TextView) view.textLocale = Locale.JAPANESE
        if (view is ViewGroup) for (i in 0 until view.childCount) setJapanese(view.getChildAt(i))
    }

    private fun startCamera() {
        if (scanner != null) return
        val analyzer = BarcodeAnalyzer(
            Barcode.FORMAT_EAN_13,
            onValues = ::onValues,
            onUnavailable = { showMessage(R.string.scan_preparing) },
        )
        scanner = CameraScanner(this, this, findViewById<PreviewView>(R.id.preview), analyzer).also {
            it.start(onError = { showMessage(R.string.book_scan_no_camera) })
        }
    }

    private fun onValues(values: List<String>) {
        if (isDestroyed) return
        var secondRow = false
        for (value in values) {
            when (val read = Isbn.classify(value)) {
                is Isbn.Read.Book -> {
                    val isbn = match.offer(read.isbn13) ?: continue
                    showResult(isbn)
                    return
                }
                Isbn.Read.SecondRow -> secondRow = true
                Isbn.Read.Other -> Unit
            }
        }
        if (secondRow) showMessage(R.string.book_scan_second_row)
    }

    private fun showResult(isbn: String) {
        val registration = ServerStore(this).load()
        val origin = registration?.origin?.value
        worker.execute {
            val status = origin?.let { statusOf(it, isbn) }
            mainExecutor.execute {
                if (isDestroyed) return@execute
                findViewById<TextView>(R.id.message).visibility = View.GONE
                findViewById<View>(R.id.result).visibility = View.VISIBLE
                findViewById<TextView>(R.id.isbn).text = isbn
                showRecord(null, found = true)
                showStatus(status)
                showRegister(origin, isbn, status)
                if (registration != null && SyncEngine.get(this).loggedIn) checkOnline(registration.origin, isbn)
            }
        }
    }

    /** サーバーの確認の API に問い合わせ、答えが来たら所持状況を出し直す。答えが無ければ、端末の判定のままにする。 */
    private fun checkOnline(origin: Origin, isbn: String) {
        checker.execute {
            val api = ApiClient(origin, { CookieManager.getInstance().getCookie(it) }, OnlineCheck.TIMEOUT_MILLIS)
            val online = OnlineCheck.fetch(api, isbn) ?: return@execute
            // 問い合わせている間に登録したかもしれないので、端末の判定は引き直す。
            val db = LibraryDb.get(this)
            val ready = db.isReady(origin.value)
            val plain = if (ready) OwnershipStatus.of(db.findByIsbn(origin.value, isbn)) else null
            val chosen = OnlineCheck.choose(plain, statusOf(origin.value, isbn), online)
            mainExecutor.execute {
                if (isDestroyed) return@execute
                // 別の本を読んだ後なら、出し直さない。
                if (findViewById<TextView>(R.id.isbn).text.toString() != isbn) return@execute
                showRecord(online.record, found = online.record != null)
                loadCover(origin, isbn, online.record)
                // 登録のボタンを押した後なら、所持状況とボタンは出し直さない。
                if (chosen == null || findViewById<TextView>(R.id.register_done).visibility == View.VISIBLE) return@execute
                showStatus(chosen.status, chosen.editionNames)
                showRegister(origin.value, isbn, chosen.status)
            }
        }
    }

    /** 端末内の蔵書データに、まだ送っていない操作を重ねた所持状況。蔵書データがまだ無ければ null。画面の外で呼ぶ。 */
    private fun statusOf(origin: String, isbn: String): OwnershipStatus? {
        val db = LibraryDb.get(this)
        if (!db.isReady(origin)) return null
        val books = PendingOverlay.apply(db.findByIsbn(origin, isbn), OutboxDb.get(this).all(origin))
        return OwnershipStatus.of(books.filter { it.isbn == isbn })
    }

    /**
     * 登録のボタン。持っていない(か分からない)本は「所持として登録」(主)、持っている・手放した本は
     * 「このまま登録する」(控えめ。2 冊目として登録する)。どちらの本にも「購入予定に追加」(控えめ)を出す。
     */
    private fun showRegister(origin: String?, isbn: String, status: OwnershipStatus?) {
        val owned = findViewById<Button>(R.id.register_owned)
        val again = findViewById<Button>(R.id.register_again)
        val wanted = findViewById<Button>(R.id.register_wanted)
        findViewById<TextView>(R.id.register_done).visibility = View.GONE
        // 前に読んで登録した本の「表紙を撮影」は、別の本を読んだら隠す。
        findViewById<Button>(R.id.register_cover).visibility = View.GONE
        if (origin == null) {
            listOf(owned, again, wanted).forEach { it.visibility = View.GONE }
            return
        }
        val known = status != null && status != OwnershipStatus.NOT_OWNED
        owned.visibility = if (known) View.GONE else View.VISIBLE
        again.visibility = if (known) View.VISIBLE else View.GONE
        wanted.visibility = View.VISIBLE
        listOf(owned, again, wanted).forEach { it.isEnabled = true }
        owned.setOnClickListener { register(origin, isbn, TargetOwnership.OWNED, allowDuplicate = false) }
        again.setOnClickListener { register(origin, isbn, TargetOwnership.OWNED, allowDuplicate = true) }
        wanted.setOnClickListener { register(origin, isbn, TargetOwnership.WANTED, allowDuplicate = false) }
    }

    /** 登録を操作として貯め、送る手順に知らせる。所持状況を出し直す。 */
    private fun register(origin: String, isbn: String, ownership: TargetOwnership, allowDuplicate: Boolean) {
        val buttons = listOf(R.id.register_owned, R.id.register_again, R.id.register_wanted).map { findViewById<Button>(it) }
        buttons.forEach { it.isEnabled = false }
        worker.execute {
            val outbox = OutboxDb.get(this)
            // 追加した本の仮の ID。表紙を撮ったら、この ID の本の表紙として貯める(送るときに本の ID に替わる)。
            val bookId = outbox.addIsbn(origin, NewBook(isbn = isbn, ownership = ownership), allowDuplicate)
            val status = statusOf(origin, isbn)
            // 連携後の画面の「未送信」と同じ数え方。
            val summary = SendPlan.summary(outbox.all(origin))
            mainExecutor.execute {
                if (isDestroyed) return@execute
                registered++
                showSessionCount(summary.text.count + summary.image.count)
                SyncEngine.get(this).request()
                // 別の本を読んでいれば、出し直さない。
                if (findViewById<TextView>(R.id.isbn).text.toString() != isbn) return@execute
                showStatus(status)
                buttons.forEach { it.visibility = View.GONE }
                findViewById<TextView>(R.id.register_done).apply {
                    setText(if (ownership == TargetOwnership.WANTED) R.string.register_wanted_done else R.string.register_owned_done)
                    visibility = View.VISIBLE
                }
                // その場で表紙を撮れるようにする(手入力の画面と同じく、仮の ID で表紙の撮影を開く)。
                findViewById<Button>(R.id.register_cover).apply {
                    visibility = View.VISIBLE
                    setOnClickListener {
                        startActivity(Intent(this@BookScanActivity, CoverCaptureActivity::class.java).putExtra(CoverCaptureActivity.EXTRA_BOOK_ID, bookId))
                    }
                }
            }
        }
    }

    /**
     * 所持状況を、DESIGN.md の「確認モードの色」で出す。[status] が null なら、蔵書データがまだ無い。
     * [editionNames] は別の版の名前(サーバーの判定が「別の版を所持しています」のとき)。
     */
    private fun showStatus(status: OwnershipStatus?, editionNames: List<String> = emptyList()) {
        val result = findViewById<View>(R.id.result)
        val icon = findViewById<ImageView>(R.id.status_icon)
        val label = findViewById<TextView>(R.id.status)
        val tone = when (status) {
            OwnershipStatus.OWNED_PAPER, OwnershipStatus.OWNED_EBOOK -> Tone.WARNING
            OwnershipStatus.OTHER_EDITION, OwnershipStatus.PREVIOUSLY_OWNED -> Tone.PRIMARY
            OwnershipStatus.NOT_OWNED -> Tone.OK
            null -> Tone.NONE
        }
        label.text = when (status) {
            OwnershipStatus.OWNED_PAPER -> getString(R.string.check_owned_paper)
            OwnershipStatus.OWNED_EBOOK -> getString(R.string.check_owned_ebook)
            OwnershipStatus.OTHER_EDITION ->
                if (editionNames.isEmpty()) getString(R.string.check_other_edition)
                else getString(R.string.check_other_edition_named, editionNames.joinToString("・"))
            OwnershipStatus.PREVIOUSLY_OWNED -> getString(R.string.check_previously_owned)
            OwnershipStatus.NOT_OWNED -> getString(R.string.check_not_owned)
            null -> getString(R.string.book_scan_no_data)
        }
        result.setBackgroundResource(
            when (tone) {
                Tone.WARNING -> R.drawable.bg_check_warning
                Tone.PRIMARY -> R.drawable.bg_check_primary
                Tone.OK, Tone.NONE -> R.drawable.bg_card
            },
        )
        // 金の面では、字も印も「注意の上の文字」の色にする。
        val textColor = getColor(
            when (tone) {
                Tone.WARNING -> R.color.on_warning
                Tone.PRIMARY -> R.color.primary
                Tone.OK -> R.color.text
                Tone.NONE -> R.color.text_muted
            },
        )
        label.setTextColor(textColor)
        val sub = if (tone == Tone.WARNING) textColor else getColor(R.color.text_muted)
        listOf(R.id.isbn_label, R.id.book_volume, R.id.book_subtitle, R.id.book_meta, R.id.book_series, R.id.book_not_found)
            .forEach { findViewById<TextView>(it).setTextColor(sub) }
        val strong = if (tone == Tone.WARNING) textColor else getColor(R.color.text)
        listOf(R.id.isbn, R.id.book_title).forEach { findViewById<TextView>(it).setTextColor(strong) }

        // 字の大きさ: 「所持しています」は Display、ほかは H2 の大きさで太く(Web の確認の結果と同じ)。
        val display = tone == Tone.WARNING
        label.setTextSize(
            TypedValue.COMPLEX_UNIT_PX,
            resources.getDimension(if (display) R.dimen.text_display_size else if (tone == Tone.NONE) R.dimen.text_body_size else R.dimen.text_h2_size),
        )
        label.lineHeight = resources.getDimensionPixelSize(
            if (display) R.dimen.text_display_line else if (tone == Tone.NONE) R.dimen.text_body_line else R.dimen.text_h2_line,
        )
        label.typeface = Typeface.create(Typeface.DEFAULT, if (tone == Tone.NONE) 400 else 800, false)

        when (tone) {
            Tone.NONE -> icon.visibility = View.GONE
            else -> {
                icon.visibility = View.VISIBLE
                icon.setImageResource(if (tone == Tone.OK) R.drawable.ic_check else R.drawable.ic_alert)
                icon.imageTintList = ColorStateList.valueOf(if (tone == Tone.OK) getColor(R.color.success) else textColor)
                val size = TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, if (display) 30f else 26f, resources.displayMetrics).toInt()
                icon.layoutParams = icon.layoutParams.apply {
                    width = size
                    height = size
                }
            }
        }
    }

    private enum class Tone { WARNING, PRIMARY, OK, NONE }

    /**
     * サーバーが情報源から引いた書誌を出す(Web のスキャンの札と同じ並び: タイトル・巻・副題・著者と出版社と発売日・シリーズ)。
     * [record] が null なら書誌の欄を隠す。[found] が false なら「書誌データベースに見つかりませんでした。」を出す。
     */
    private fun showRecord(record: OnlineCheck.Record?, found: Boolean) {
        findViewById<View>(R.id.book_head).visibility = if (record == null) View.GONE else View.VISIBLE
        // 前の本の表紙は、ここで消す(表紙は loadCover が後から出す)。
        findViewById<ImageView>(R.id.book_cover).apply {
            setImageDrawable(null)
            visibility = View.GONE
        }
        fun show(id: Int, text: String) = findViewById<TextView>(id).apply {
            this.text = text
            visibility = if (text.isEmpty()) View.GONE else View.VISIBLE
        }
        val title = show(R.id.book_title, record?.title.orEmpty())
        if (record != null) BookText.applyTitleFace(title, record.title)
        show(R.id.book_volume, record?.let { BookText.volume(it.volume, it.editionName) }.orEmpty())
        show(R.id.book_subtitle, record?.subtitle.orEmpty())
        show(R.id.book_meta, record?.meta().orEmpty())
        show(R.id.book_series, record?.series?.takeIf { it.isNotEmpty() }?.let { getString(R.string.book_scan_series, it) }.orEmpty())
        findViewById<TextView>(R.id.book_not_found).visibility = if (found) View.GONE else View.VISIBLE
    }

    /**
     * 情報源の表紙を取って、書誌の左に出す。取りに行くのは、連携したオリジンの中の
     * `/api/check/cover?isbn=<読んだ本の ISBN>` だけ。本の画面の表紙と同じく、大きさの上限を付け、
     * JPEG であることを確かめてから読む。取れない・無い(404)ときは何も出さない。
     */
    private fun loadCover(origin: Origin, isbn: String, record: OnlineCheck.Record?) {
        val path = record?.coverPath?.takeIf { CoverPath.isCheckCover(it, isbn) } ?: return
        coverLoader.execute {
            val api = ApiClient(origin, { CookieManager.getInstance().getCookie(it) })
            val img = api.getBytes(path, CoverPath.MAX_BYTES, JPEG) as? ApiClient.Result.Bytes
            val bitmap = img?.takeIf { it.code == 200 && it.contentType?.substringBefore(';')?.trim()?.lowercase() == JPEG }
                ?.let { CoverDecode.jpeg(it.body) } ?: return@execute
            mainExecutor.execute {
                if (isDestroyed) return@execute
                // 別の本を読んだ後に届いた表紙は、出さない。
                if (findViewById<TextView>(R.id.isbn).text.toString() != isbn) return@execute
                if (findViewById<View>(R.id.book_head).visibility != View.VISIBLE) return@execute
                findViewById<ImageView>(R.id.book_cover).apply {
                    setImageBitmap(bitmap)
                    visibility = View.VISIBLE
                }
            }
        }
    }

    /** この画面で登録した本の数と未送信の件数。まだ 1 冊も登録していなければ出さない。 */
    private fun showSessionCount(pending: Int) {
        findViewById<TextView>(R.id.session_count).apply {
            visibility = if (registered > 0) View.VISIBLE else View.GONE
            text = getString(R.string.book_scan_session_count, registered, pending)
        }
    }

    private fun showMessage(message: Int) {
        findViewById<TextView>(R.id.message).apply {
            setText(message)
            visibility = View.VISIBLE
        }
    }

    private companion object {
        const val JPEG = "image/jpeg"
    }
}

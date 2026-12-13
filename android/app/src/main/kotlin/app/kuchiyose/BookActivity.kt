package app.kuchiyose

import android.content.Intent
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Typeface
import android.os.Bundle
import android.view.LayoutInflater
import android.view.View
import android.view.ViewOutlineProvider
import android.widget.Button
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import app.kuchiyose.api.ApiClient
import app.kuchiyose.api.BookDetail
import app.kuchiyose.api.CoverPath
import app.kuchiyose.api.Online
import app.kuchiyose.api.Session
import app.kuchiyose.api.authorsLine
import app.kuchiyose.cover.CoverDecode
import app.kuchiyose.cover.CoverStore
import app.kuchiyose.identity.ServerStore
import app.kuchiyose.library.CopyBook
import app.kuchiyose.library.LibraryDb
import app.kuchiyose.text.LanguageName
import app.kuchiyose.text.Normalize
import app.kuchiyose.ui.BookText
import app.kuchiyose.ui.ClothCoverView
import app.kuchiyose.ui.Screens
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 本の画面(§4 の「本の詳しい画面」)。まず端末内の蔵書データにある項目を出す。
 * オンラインなら、サーバーを新しいナンスで確かめてから GET /api/books/{id} を呼び、
 * 表紙の画像・著者・出版社・発売日・言語・別の版を足す。取れなければ端末内の項目だけのまま。
 * 端末内の写しに無い本(別の版から開いた買う予定の本など)は、サーバーから取れたときだけ出す。
 * 「表紙を撮影」で撮った表紙は、この本の送信待ちの表紙として置き、表紙の代わりに出す。
 */
class BookActivity : ComponentActivity() {
    private val worker: ExecutorService = Executors.newSingleThreadExecutor()
    private lateinit var bookId: String

    private var local: CopyBook? = null
    private var photo: Bitmap? = null
    private var localLoaded = false
    private var detail: BookDetail? = null
    private var serverCover: Bitmap? = null
    private var onlineStarted = false
    private var onlineDone = false

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        bookId = intent.getStringExtra(EXTRA_BOOK_ID)?.takeIf(CoverStore::isId) ?: run {
            finish()
            return
        }
        setContentView(R.layout.activity_book)
        val root = findViewById<View>(R.id.root)
        Screens.applyInsets(root)
        Screens.setJapanese(root)
        findViewById<ImageView>(R.id.photo).apply {
            outlineProvider = ViewOutlineProvider.BOUNDS
            clipToOutline = true
        }
        findViewById<Button>(R.id.cover).setOnClickListener {
            startActivity(Intent(this, CoverCaptureActivity::class.java).putExtra(CoverCaptureActivity.EXTRA_BOOK_ID, bookId))
        }
        render()
    }

    override fun onResume() {
        super.onResume()
        // 撮影から戻ったときにも読み直し、送信待ちの表紙を出す。
        worker.execute {
            val origin = ServerStore(this).load()?.origin?.value
            val book = origin?.let { LibraryDb.get(this).findById(it, bookId) }
            val pending: Bitmap? = CoverStore.forApp(this).pending(bookId)?.let { BitmapFactory.decodeFile(it.path) }
            mainExecutor.execute {
                if (isDestroyed) return@execute
                local = book
                photo = pending
                localLoaded = true
                render()
            }
        }
        // サーバーの項目は、画面に入ったときに 1 回だけ取る(確かめもそのたびに行う)。
        if (!onlineStarted) {
            onlineStarted = true
            worker.execute {
                val online = fetchOnline()
                mainExecutor.execute {
                    if (isDestroyed) return@execute
                    detail = online?.first
                    serverCover = online?.second
                    onlineDone = true
                    render()
                }
            }
        }
    }

    override fun onDestroy() {
        worker.shutdown()
        super.onDestroy()
    }

    /**
     * 連携したサーバーを確かめてから、本の詳しい情報と表紙の画像を取る。取れなければ null。画面の外の処理で呼ぶ。
     * 表紙は、答えにあった連携したオリジンの中のパス(/covers/…)だけを、大きさの上限を付けて取る。
     */
    private fun fetchOnline(): Pair<BookDetail, Bitmap?>? {
        val api = Online.verifiedClient(this) ?: return null
        val r = api.get(BookDetail.path(bookId), MAX_BOOK_BYTES) as? ApiClient.Result.Response ?: return null
        if (!Session.isJsonOk(r.code, r.contentType)) return null
        val d = BookDetail.parse(bookId, r.body) ?: return null
        val cover = d.coverPath.takeIf(CoverPath::isServerCover)?.let { path ->
            val img = api.getBytes(path, CoverPath.MAX_BYTES, JPEG) as? ApiClient.Result.Bytes
            img?.takeIf { it.code == 200 && it.contentType?.substringBefore(';')?.trim()?.lowercase() == JPEG }
                ?.let { CoverDecode.jpeg(it.body) }
        }
        return d to cover
    }

    private fun render() {
        val b = local
        val d = detail
        val title = findViewById<TextView>(R.id.title)
        val bodyViews = listOf(R.id.cover, R.id.state, R.id.cloth, R.id.info_title, R.id.info)
        if (b == null && d == null) {
            // 写しを読み終え、サーバーからも取れなかったときだけ「見つかりません」と出す。
            title.text = if (localLoaded && onlineDone) getString(R.string.book_not_found) else ""
            for (id in bodyViews + listOf(R.id.photo, R.id.cover_pending, R.id.series_line, R.id.open_series,
                R.id.subtitle, R.id.authors, R.id.meta, R.id.editions)) {
                findViewById<View>(id).visibility = View.GONE
            }
            return
        }
        for (id in bodyViews) findViewById<View>(id).visibility = View.VISIBLE

        val name = d?.title?.ifEmpty { null } ?: b?.let { BookText.title(this, it) } ?: getString(R.string.book_untitled)
        title.text = name
        BookText.applyTitleFace(title, name)

        // 表紙: 送信待ちの写真、サーバーの表紙、布装の順。
        val image = photo ?: serverCover
        findViewById<ClothCoverView>(R.id.cloth).apply {
            set(bookId, name)
            visibility = if (image == null) View.VISIBLE else View.GONE
        }
        findViewById<ImageView>(R.id.photo).apply {
            setImageBitmap(image)
            contentDescription = if (photo != null) getString(R.string.book_cover_pending_alt) else getString(R.string.book_cover_alt, name)
            visibility = if (image != null) View.VISIBLE else View.GONE
        }
        findViewById<View>(R.id.cover_pending).visibility = if (photo != null) View.VISIBLE else View.GONE

        showText(R.id.subtitle, d?.subtitle.orEmpty())
        showText(R.id.authors, d?.let { authorsLine(it.authors) }.orEmpty())
        showText(R.id.meta, d?.let { listOf(it.publisher, it.releaseDate).filter(String::isNotEmpty).joinToString(getString(R.string.state_separator)) }.orEmpty())
        showText(R.id.series_line, if (d != null) BookText.volume(d.volume, d.editionName) else BookText.volume(b!!))

        findViewById<TextView>(R.id.state).text =
            if (d != null) BookText.state(this, d.ownership, d.formatPaper, d.formatEbook, d.isRead) else BookText.state(this, b!!)
        val seriesKey = b?.seriesNorm ?: d?.series?.let(Normalize::seriesKey).orEmpty()
        findViewById<Button>(R.id.open_series).apply {
            visibility = if (seriesKey.isEmpty()) View.GONE else View.VISIBLE
            setOnClickListener {
                startActivity(Intent(this@BookActivity, SeriesActivity::class.java).putExtra(SeriesActivity.EXTRA_KEY, seriesKey))
            }
        }

        renderEditions(d?.editions.orEmpty())

        val info = findViewById<LinearLayout>(R.id.info)
        info.removeAllViews()
        val isbn = d?.isbn ?: b!!.isbn
        val edition = d?.editionName ?: b!!.editionName
        val tags = d?.tags ?: b!!.tags
        if (d != null && d.titleReading.isNotEmpty()) addInfo(info, R.string.book_reading, d.titleReading, mono = false)
        if (edition.isNotEmpty()) addInfo(info, R.string.book_edition, edition, mono = false)
        val language = d?.let { LanguageName.of(it.language) }.orEmpty()
        if (language.isNotEmpty()) addInfo(info, R.string.book_language, language, mono = false)
        if (isbn.isNotEmpty()) addInfo(info, R.string.book_isbn, isbn, mono = true)
        if (tags.isNotEmpty()) addInfo(info, R.string.book_tags, tags.joinToString("、"), mono = false)
        info.visibility = if (info.childCount == 0) View.GONE else View.VISIBLE
        findViewById<View>(R.id.info_title).visibility = info.visibility
    }

    private fun showText(id: Int, text: String) {
        findViewById<TextView>(id).apply {
            this.text = text
            visibility = if (text.isEmpty()) View.GONE else View.VISIBLE
        }
    }

    /** 別の版の本を並べる。押すとその本の画面を開く。 */
    private fun renderEditions(editions: List<BookDetail.Edition>) {
        val box = findViewById<View>(R.id.editions)
        val list = findViewById<LinearLayout>(R.id.editions_list)
        list.removeAllViews()
        for (e in editions) {
            val row = LayoutInflater.from(this).inflate(R.layout.item_edition, list, false)
            val name = e.title.ifEmpty { getString(R.string.book_untitled) }
            row.findViewById<TextView>(R.id.title).apply {
                text = name
                BookText.applyTitleFace(this, name)
            }
            row.findViewById<TextView>(R.id.line).text = listOf(
                BookText.volume(e.volume, e.editionName),
                BookText.state(this, e.ownership, e.formatPaper, e.formatEbook, e.isRead),
            ).filter(String::isNotEmpty).joinToString(getString(R.string.state_separator))
            row.setOnClickListener {
                startActivity(Intent(this, BookActivity::class.java).putExtra(EXTRA_BOOK_ID, e.id))
            }
            Screens.setJapanese(row)
            list.addView(row)
        }
        box.visibility = if (editions.isEmpty()) View.GONE else View.VISIBLE
    }

    private fun addInfo(parent: LinearLayout, label: Int, value: String, mono: Boolean) {
        val row = LayoutInflater.from(this).inflate(R.layout.item_info, parent, false)
        row.findViewById<TextView>(R.id.label).setText(label)
        row.findViewById<TextView>(R.id.value).apply {
            text = value
            // 数字・ISBN は等幅の字体(DESIGN.md の 3.2)。
            if (mono) typeface = Typeface.MONOSPACE
        }
        Screens.setJapanese(row)
        parent.addView(row)
    }

    companion object {
        /** 本の ID(必須)。 */
        const val EXTRA_BOOK_ID = "book_id"

        /** 本の答えの本文の上限(別の版は最大 20 冊。メモが長くても入る大きさ)。 */
        private const val MAX_BOOK_BYTES = 256 * 1024

        private const val JPEG = "image/jpeg"
    }
}

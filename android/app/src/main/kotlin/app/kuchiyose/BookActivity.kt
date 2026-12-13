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
import app.kuchiyose.cover.CoverStore
import app.kuchiyose.identity.ServerStore
import app.kuchiyose.library.CopyBook
import app.kuchiyose.library.LibraryDb
import app.kuchiyose.ui.BookText
import app.kuchiyose.ui.ClothCoverView
import app.kuchiyose.ui.Screens
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 本の画面(§4 の「本の詳しい画面」)。今は端末内の蔵書データにある項目だけを出す。
 * 著者・出版社・表紙の画像などは、サーバーの本の API ができたら、オンラインのときに取って足す。
 * 「表紙を撮影」で撮った表紙は、この本の送信待ちの表紙として置き、表紙の代わりに出す。
 */
class BookActivity : ComponentActivity() {
    private val worker: ExecutorService = Executors.newSingleThreadExecutor()
    private lateinit var bookId: String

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
    }

    override fun onResume() {
        super.onResume()
        // 撮影から戻ったときにも読み直し、送信待ちの表紙を出す。
        worker.execute {
            val origin = ServerStore(this).load()?.origin?.value
            val book = origin?.let { LibraryDb.get(this).findById(it, bookId) }
            val photo: Bitmap? = CoverStore.forApp(this).pending(bookId)?.let { BitmapFactory.decodeFile(it.path) }
            mainExecutor.execute { if (!isDestroyed) render(book, photo) }
        }
    }

    override fun onDestroy() {
        worker.shutdown()
        super.onDestroy()
    }

    private fun render(b: CopyBook?, photo: Bitmap?) {
        val title = findViewById<TextView>(R.id.title)
        if (b == null) {
            title.setText(R.string.book_not_found)
            for (id in listOf(R.id.cover, R.id.state, R.id.series_line, R.id.open_series, R.id.info_title, R.id.info)) {
                findViewById<View>(id).visibility = View.GONE
            }
            return
        }
        val name = BookText.title(this, b)
        title.text = name
        BookText.applyTitleFace(title, name)
        findViewById<ClothCoverView>(R.id.cloth).apply {
            set(b.id, name)
            visibility = if (photo == null) View.VISIBLE else View.GONE
        }
        findViewById<ImageView>(R.id.photo).apply {
            setImageBitmap(photo)
            visibility = if (photo != null) View.VISIBLE else View.GONE
        }
        findViewById<View>(R.id.cover_pending).visibility = if (photo != null) View.VISIBLE else View.GONE
        findViewById<TextView>(R.id.series_line).apply {
            text = BookText.volume(b)
            visibility = if (text.isEmpty()) View.GONE else View.VISIBLE
        }
        findViewById<TextView>(R.id.state).text = BookText.state(this, b)
        findViewById<Button>(R.id.open_series).apply {
            visibility = if (b.seriesNorm.isEmpty()) View.GONE else View.VISIBLE
            setOnClickListener {
                startActivity(Intent(this@BookActivity, SeriesActivity::class.java).putExtra(SeriesActivity.EXTRA_KEY, b.seriesNorm))
            }
        }

        val info = findViewById<LinearLayout>(R.id.info)
        info.removeAllViews()
        if (b.isbn.isNotEmpty()) addInfo(info, R.string.book_isbn, b.isbn, mono = true)
        if (b.editionName.isNotEmpty()) addInfo(info, R.string.book_edition, b.editionName, mono = false)
        if (b.tags.isNotEmpty()) addInfo(info, R.string.book_tags, b.tags.joinToString("、"), mono = false)
        info.visibility = if (info.childCount == 0) View.GONE else View.VISIBLE
        findViewById<View>(R.id.info_title).visibility = info.visibility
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
    }
}

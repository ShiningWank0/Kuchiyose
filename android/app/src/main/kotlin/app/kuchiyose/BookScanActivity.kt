package app.kuchiyose

import android.Manifest
import android.content.res.ColorStateList
import android.graphics.Typeface
import android.os.Bundle
import android.util.TypedValue
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.widget.Button
import android.widget.ImageView
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.camera.view.PreviewView
import app.kuchiyose.identity.ServerStore
import app.kuchiyose.isbn.ConsecutiveMatch
import app.kuchiyose.isbn.Isbn
import app.kuchiyose.library.LibraryDb
import app.kuchiyose.library.OwnershipStatus
import app.kuchiyose.scan.BarcodeAnalyzer
import app.kuchiyose.scan.CameraScanner
import com.google.mlkit.vision.barcode.common.Barcode
import java.util.Locale
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 本のバーコードを読む画面。今は「確認だけ」のモードだけで、読んでも登録しない。
 * 続けて何冊も読めるよう、読んだ後も閉じずに読み続ける。
 * 所持状況は、端末内の蔵書データ(§17.6)と照らして出す。通信はしないので、オフラインでも出せる。
 */
class BookScanActivity : ComponentActivity() {
    private var scanner: CameraScanner? = null
    private val match = ConsecutiveMatch()

    // 蔵書データを引く処理。画面を閉じたら止める。
    private val worker: ExecutorService = Executors.newSingleThreadExecutor()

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

        if (CameraScanner.hasPermission(this)) startCamera() else permission.launch(Manifest.permission.CAMERA)
    }

    override fun onDestroy() {
        scanner?.close()
        worker.shutdownNow()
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
        val origin = ServerStore(this).load()?.origin?.value
        val db = LibraryDb.get(this)
        worker.execute {
            val status = if (origin != null && db.isReady(origin)) OwnershipStatus.of(db.findByIsbn(origin, isbn)) else null
            mainExecutor.execute {
                if (isDestroyed) return@execute
                findViewById<TextView>(R.id.message).visibility = View.GONE
                findViewById<View>(R.id.result).visibility = View.VISIBLE
                findViewById<TextView>(R.id.isbn).text = isbn
                showStatus(status)
            }
        }
    }

    /** 所持状況を、DESIGN.md の「確認モードの色」で出す。[status] が null なら、蔵書データがまだ無い。 */
    private fun showStatus(status: OwnershipStatus?) {
        val result = findViewById<View>(R.id.result)
        val icon = findViewById<ImageView>(R.id.status_icon)
        val label = findViewById<TextView>(R.id.status)
        val tone = when (status) {
            OwnershipStatus.OWNED_PAPER, OwnershipStatus.OWNED_EBOOK -> Tone.WARNING
            OwnershipStatus.PREVIOUSLY_OWNED -> Tone.PRIMARY
            OwnershipStatus.NOT_OWNED -> Tone.OK
            null -> Tone.NONE
        }
        label.setText(
            when (status) {
                OwnershipStatus.OWNED_PAPER -> R.string.check_owned_paper
                OwnershipStatus.OWNED_EBOOK -> R.string.check_owned_ebook
                OwnershipStatus.PREVIOUSLY_OWNED -> R.string.check_previously_owned
                OwnershipStatus.NOT_OWNED -> R.string.check_not_owned
                null -> R.string.book_scan_no_data
            },
        )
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
        findViewById<TextView>(R.id.isbn_label).setTextColor(sub)
        findViewById<TextView>(R.id.isbn).setTextColor(if (tone == Tone.WARNING) textColor else getColor(R.color.text))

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

    private fun showMessage(message: Int) {
        findViewById<TextView>(R.id.message).apply {
            setText(message)
            visibility = View.VISIBLE
        }
    }
}

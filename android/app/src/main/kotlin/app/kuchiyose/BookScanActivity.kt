package app.kuchiyose

import android.Manifest
import android.os.Bundle
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.widget.Button
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.camera.view.PreviewView
import app.kuchiyose.isbn.ConsecutiveMatch
import app.kuchiyose.isbn.Isbn
import app.kuchiyose.scan.BarcodeAnalyzer
import app.kuchiyose.scan.CameraScanner
import com.google.mlkit.vision.barcode.common.Barcode
import java.util.Locale

/**
 * 本のバーコードを読む画面。今は「確認だけ」のモードだけで、読んでも登録しない。
 * 続けて何冊も読めるよう、読んだ後も閉じずに読み続ける。
 * 所持状況(端末内の蔵書データと照らす)は、蔵書データの同期を入れる PR で足す。
 */
class BookScanActivity : ComponentActivity() {
    private var scanner: CameraScanner? = null
    private val match = ConsecutiveMatch()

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
        findViewById<TextView>(R.id.message).visibility = View.GONE
        findViewById<View>(R.id.result).visibility = View.VISIBLE
        findViewById<TextView>(R.id.isbn).text = isbn
    }

    private fun showMessage(message: Int) {
        findViewById<TextView>(R.id.message).apply {
            setText(message)
            visibility = View.VISIBLE
        }
    }
}

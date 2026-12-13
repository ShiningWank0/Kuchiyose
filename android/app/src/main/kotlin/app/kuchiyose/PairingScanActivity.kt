package app.kuchiyose

import android.Manifest
import android.content.Intent
import android.os.Bundle
import android.view.View
import android.view.WindowInsets
import android.widget.Button
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.camera.view.PreviewView
import app.kuchiyose.identity.PairingQr
import app.kuchiyose.scan.BarcodeAnalyzer
import app.kuchiyose.scan.CameraScanner
import com.google.mlkit.vision.barcode.common.Barcode
import java.util.Locale

/**
 * 登録の QR コードを読む画面。形の合う QR を読めたら、その文字列をそのまま返して閉じる。
 * アドレスとコードの確かめと、サーバーの確かめは、呼んだ側(登録の画面)で手入力と同じように行う。
 */
class PairingScanActivity : ComponentActivity() {
    private var scanner: CameraScanner? = null
    private var done = false

    private val permission = registerForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (granted) startCamera() else showMessage(R.string.scan_no_permission)
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_scan)
        findViewById<View>(R.id.root).setOnApplyWindowInsetsListener { _, insets ->
            val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
            findViewById<View>(R.id.panel).setPadding(bars.left, 0, bars.right, bars.bottom)
            insets
        }
        listOf(R.id.hint, R.id.message, R.id.cancel).forEach { findViewById<TextView>(it).textLocale = Locale.JAPANESE }
        findViewById<Button>(R.id.cancel).setOnClickListener { finish() }

        if (CameraScanner.hasPermission(this)) startCamera() else permission.launch(Manifest.permission.CAMERA)
    }

    override fun onDestroy() {
        scanner?.close()
        super.onDestroy()
    }

    private fun startCamera() {
        if (scanner != null) return
        val analyzer = BarcodeAnalyzer(
            Barcode.FORMAT_QR_CODE,
            onValues = ::onValues,
            onUnavailable = { showMessage(R.string.scan_preparing) },
        )
        scanner = CameraScanner(this, this, findViewById<PreviewView>(R.id.preview), analyzer).also {
            it.start(onError = { showMessage(R.string.scan_no_camera) })
        }
    }

    private fun onValues(values: List<String>) {
        if (done) return
        val text = values.firstOrNull { PairingQr.parse(it) != null }
        if (text == null) {
            showMessage(R.string.scan_not_pairing_qr)
            return
        }
        done = true
        setResult(RESULT_OK, Intent().putExtra(EXTRA_TEXT, text))
        finish()
    }

    private fun showMessage(message: Int) {
        findViewById<TextView>(R.id.message).apply {
            setText(message)
            visibility = View.VISIBLE
        }
    }

    companion object {
        const val EXTRA_TEXT = "text"
    }
}

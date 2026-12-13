package app.kuchiyose

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.ImageDecoder
import android.net.Uri
import android.os.Bundle
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.widget.Button
import android.widget.ImageView
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.IntentSenderRequest
import androidx.activity.result.contract.ActivityResultContracts
import app.kuchiyose.cover.CoverJpeg
import app.kuchiyose.cover.CoverSize
import app.kuchiyose.cover.CoverStore
import app.kuchiyose.identity.ServerStore
import app.kuchiyose.outbox.OutboxDb
import app.kuchiyose.outbox.Uuid
import app.kuchiyose.send.SyncEngine
import com.google.mlkit.vision.documentscanner.GmsDocumentScannerOptions
import com.google.mlkit.vision.documentscanner.GmsDocumentScanning
import com.google.mlkit.vision.documentscanner.GmsDocumentScanningResult
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.util.Locale
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 表紙の撮影(§9 の 1)。撮影か端末の写真の選択、四隅の自動検出・手での直し・歪みの補正は ML Kit の書類スキャナー
 * (Google Play 開発者サービスの画面)に任せ、受け取った画像を長辺 800px の JPEG に縮めて保存する。
 * 書類スキャナーがこのアプリのキャッシュに置いた画像は縮めた後に消す(選んだ端末の写真そのものには触れない)。表紙は本 1 冊に結び付け、その本の送信待ちの表紙として置く
 * (撮り直したら替える)。置いたら、表紙を送る操作として貯め、送る手順に知らせる(§17.1・§17.4)。
 */
class CoverCaptureActivity : ComponentActivity() {
    private lateinit var store: CoverStore

    // 表紙を結び付ける本の ID。
    private lateinit var bookId: String

    // 縮める処理は画面の外の 1 本の処理で行う。
    private val worker: ExecutorService = Executors.newSingleThreadExecutor()

    // 結果を出したか。出す前に撮影をやめたら、この画面も閉じる。
    private var shown = false

    // 表紙 1 枚、書類スキャナーの基本の画面(切り取りと回転だけ。色の加工はしない)。
    // 撮るほかに、書類スキャナーの画面から端末の写真も選べる(写真を選ぶのも書類スキャナーの画面で、このアプリの権限は増えない)。
    private val scanner by lazy {
        GmsDocumentScanning.getClient(
            GmsDocumentScannerOptions.Builder()
                .setPageLimit(1)
                .setResultFormats(GmsDocumentScannerOptions.RESULT_FORMAT_JPEG)
                .setScannerMode(GmsDocumentScannerOptions.SCANNER_MODE_BASE)
                .setGalleryImportAllowed(true)
                .build(),
        )
    }

    private val scan = registerForActivityResult(ActivityResultContracts.StartIntentSenderForResult()) { result ->
        val pages = GmsDocumentScanningResult.fromActivityResultIntent(result.data)
            ?.pages?.mapNotNull { it.imageUri }.orEmpty()
        if (result.resultCode != RESULT_OK || pages.isEmpty()) {
            pages.forEach(::deleteOriginal)
            if (!shown) finish()
            return@registerForActivityResult
        }
        save(pages)
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        bookId = intent.getStringExtra(EXTRA_BOOK_ID)?.takeIf(CoverStore::isId) ?: run {
            finish()
            return
        }
        setContentView(R.layout.activity_cover_capture)
        findViewById<View>(R.id.root).setOnApplyWindowInsetsListener { view, insets ->
            val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
            view.setPadding(bars.left, bars.top, bars.right, bars.bottom)
            insets
        }
        // 漢字が中国語の字形にならないよう、文字の言語を日本語にする(DESIGN.md の 3.1)。
        setJapanese(findViewById(R.id.root))
        store = CoverStore.forApp(this)
        findViewById<Button>(R.id.again).setOnClickListener { startScan() }
        findViewById<Button>(R.id.close).setOnClickListener { finish() }

        shown = savedInstanceState?.getBoolean(STATE_SHOWN) ?: false
        // 画面が作り直されたときは、撮影の結果が届くのを待つ(撮影を始め直さない)。
        if (savedInstanceState == null) startScan()
    }

    override fun onSaveInstanceState(outState: Bundle) {
        super.onSaveInstanceState(outState)
        outState.putBoolean(STATE_SHOWN, shown)
    }

    override fun onDestroy() {
        worker.shutdown()
        super.onDestroy()
    }

    private fun setJapanese(view: View) {
        if (view is TextView) view.textLocale = Locale.JAPANESE
        if (view is ViewGroup) for (i in 0 until view.childCount) setJapanese(view.getChildAt(i))
    }

    private fun startScan() {
        setBusy(R.string.cover_starting)
        scanner.getStartScanIntent(this)
            .addOnSuccessListener(this) { sender -> scan.launch(IntentSenderRequest.Builder(sender).build()) }
            .addOnFailureListener(this) { showResult(getString(R.string.cover_unavailable), null) }
    }

    private fun save(pages: List<Uri>) {
        setBusy(R.string.cover_saving)
        worker.execute {
            var preview: Bitmap? = null
            val saved = try {
                store.save(bookId, shrink(pages.first())).also { file ->
                    preview = BitmapFactory.decodeFile(file.path)
                    // サーバーの本の ID は UUID。それ以外の ID の本の表紙は、端末に置くだけにする。
                    val origin = ServerStore(this).load()?.origin?.value
                    if (origin != null && Uuid.isUuid(bookId)) OutboxDb.get(this).addCover(origin, bookId, file)
                }
            } catch (e: IOException) {
                null
            } finally {
                pages.forEach(::deleteOriginal)
            }
            if (saved != null) SyncEngine.get(this).request()
            mainExecutor.execute {
                if (isDestroyed) return@execute
                showResult(getString(if (saved != null) R.string.cover_saved else R.string.cover_failed), preview)
            }
        }
    }

    /** 書類スキャナーの画像を、長辺 800px・100KB 程度の JPEG にする。画面の外の処理で呼ぶ。 */
    private fun shrink(uri: Uri): ByteArray {
        val bitmap = ImageDecoder.decodeBitmap(ImageDecoder.createSource(contentResolver, uri)) { decoder, info, _ ->
            val size = CoverSize.fit(info.size.width, info.size.height)
            decoder.setTargetSize(size.width, size.height)
            // compress で読むので、画面用(HARDWARE)ではなく普通のメモリに置く。
            decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
        }
        try {
            return CoverJpeg.encode { quality ->
                ByteArrayOutputStream().use { out ->
                    if (!bitmap.compress(Bitmap.CompressFormat.JPEG, quality, out)) throw IOException("compress failed")
                    out.toByteArray()
                }
            }
        } finally {
            bitmap.recycle()
        }
    }

    /** 書類スキャナーがこのアプリのキャッシュに置いた元の写真を消す。ほかの場所のものには触れない。 */
    private fun deleteOriginal(uri: Uri) {
        if (uri.scheme != "file") return
        val file = File(uri.path ?: return).canonicalFile
        val cache = cacheDir.canonicalFile
        if (file.toPath().startsWith(cache.toPath())) file.delete()
    }

    private fun setBusy(message: Int) {
        findViewById<TextView>(R.id.message).apply {
            text = getString(message)
            setTextColor(getColor(R.color.text_muted))
        }
        findViewById<ImageView>(R.id.preview).visibility = View.GONE
        findViewById<View>(R.id.actions).visibility = View.GONE
    }

    private fun showResult(message: String, preview: Bitmap?) {
        shown = true
        findViewById<TextView>(R.id.message).apply {
            text = message
            setTextColor(getColor(if (preview != null) R.color.text_primary else R.color.danger))
        }
        findViewById<ImageView>(R.id.preview).apply {
            setImageBitmap(preview)
            visibility = if (preview != null) View.VISIBLE else View.GONE
        }
        findViewById<View>(R.id.actions).visibility = View.VISIBLE
    }

    companion object {
        /** 表紙を結び付ける本の ID(必須)。 */
        const val EXTRA_BOOK_ID = "book_id"

        private const val STATE_SHOWN = "shown"
    }
}

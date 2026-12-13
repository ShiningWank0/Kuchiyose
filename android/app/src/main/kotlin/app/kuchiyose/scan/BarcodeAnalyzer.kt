package app.kuchiyose.scan

import androidx.annotation.OptIn
import androidx.camera.core.ExperimentalGetImage
import androidx.camera.core.ImageAnalysis
import androidx.camera.core.ImageProxy
import com.google.mlkit.common.MlKitException
import com.google.mlkit.vision.barcode.BarcodeScanner
import com.google.mlkit.vision.barcode.BarcodeScannerOptions
import com.google.mlkit.vision.barcode.BarcodeScanning
import com.google.mlkit.vision.common.InputImage

/**
 * カメラの 1 枚ごとに ML Kit でバーコードを探す。
 *
 * [formats] は ML Kit の `Barcode.FORMAT_*`(探す種類を絞ると速く、読み違いも減る)。
 * 読めた値は [onValues] に、読み取りのモデルがまだ使えないこと(Play 開発者サービスが初めて取ってくる間など)は
 * [onUnavailable] に、どちらも画面の処理(メインスレッド)で渡す。
 * 1 枚を調べ終わるまで次の 1 枚は来ない(ImageAnalysis の STRATEGY_KEEP_ONLY_LATEST と組み合わせる)。
 */
class BarcodeAnalyzer(
    formats: Int,
    private val onValues: (List<String>) -> Unit,
    private val onUnavailable: () -> Unit,
) : ImageAnalysis.Analyzer {
    private val scanner: BarcodeScanner =
        BarcodeScanning.getClient(BarcodeScannerOptions.Builder().setBarcodeFormats(formats).build())

    @OptIn(markerClass = [ExperimentalGetImage::class])
    override fun analyze(proxy: ImageProxy) {
        val image = proxy.image
        if (image == null) {
            proxy.close()
            return
        }
        scanner.process(InputImage.fromMediaImage(image, proxy.imageInfo.rotationDegrees))
            .addOnSuccessListener { barcodes ->
                val values = barcodes.mapNotNull { it.rawValue }
                if (values.isNotEmpty()) onValues(values)
            }
            .addOnFailureListener { e ->
                if (e is MlKitException && e.errorCode == MlKitException.UNAVAILABLE) onUnavailable()
            }
            .addOnCompleteListener { proxy.close() }
    }

    /** 画面を閉じるときに呼ぶ。 */
    fun close() = scanner.close()
}

package app.kuchiyose.scan

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import androidx.camera.core.CameraSelector
import androidx.camera.core.ImageAnalysis
import androidx.camera.core.Preview
import androidx.camera.lifecycle.ProcessCameraProvider
import androidx.camera.view.PreviewView
import androidx.lifecycle.LifecycleOwner
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 後ろのカメラを、プレビューとバーコードの読み取り([BarcodeAnalyzer])につなぐ。
 * 画面([owner])の生きている間だけ動き、画面が止まればカメラも止まる。
 */
class CameraScanner(
    private val context: Context,
    private val owner: LifecycleOwner,
    private val preview: PreviewView,
    private val analyzer: BarcodeAnalyzer,
) {
    // 1 枚ごとの読み取りは画面の外の 1 本の処理で行う。
    private val executor: ExecutorService = Executors.newSingleThreadExecutor()

    /** カメラを動かす。動かせなければ(後ろのカメラがないなど)[onError] を画面の処理で呼ぶ。 */
    fun start(onError: () -> Unit) {
        val future = ProcessCameraProvider.getInstance(context)
        future.addListener({
            try {
                val provider = future.get()
                val previewUseCase = Preview.Builder().build().also { it.setSurfaceProvider(preview.surfaceProvider) }
                val analysis = ImageAnalysis.Builder()
                    .setBackpressureStrategy(ImageAnalysis.STRATEGY_KEEP_ONLY_LATEST)
                    .build()
                    .also { it.setAnalyzer(executor, analyzer) }
                provider.unbindAll()
                provider.bindToLifecycle(owner, CameraSelector.DEFAULT_BACK_CAMERA, previewUseCase, analysis)
            } catch (e: Exception) {
                // getInstance の失敗(ExecutionException)と、カメラがないときの IllegalArgumentException など。
                onError()
            }
        }, context.mainExecutor)
    }

    /** 画面を閉じるときに呼ぶ。 */
    fun close() {
        executor.shutdown()
        analyzer.close()
    }

    companion object {
        fun hasPermission(context: Context): Boolean =
            context.checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED
    }
}

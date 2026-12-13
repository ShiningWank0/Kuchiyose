package app.kuchiyose.cover

import android.graphics.Bitmap
import android.graphics.BitmapFactory

/** サーバーから取った表紙の画像を、大きさを確かめてから読む。 */
object CoverDecode {
    /** 画面に出すときの長い辺の上限(px)。本の画面の表紙は幅の 4 割ほどなので、これで足りる。 */
    const val MAX_EDGE = 1200

    /** 読む前に断る大きさ(サーバーの表紙の上限より十分大きい)。 */
    private const val MAX_SOURCE_EDGE = 8000

    /** JPEG の本文を読む。JPEG でない・大きすぎる・読めないときは null。画面の外の処理で呼ぶ。 */
    fun jpeg(bytes: ByteArray): Bitmap? {
        if (!isJpeg(bytes)) return null
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds)
        val w = bounds.outWidth
        val h = bounds.outHeight
        if (w <= 0 || h <= 0 || w > MAX_SOURCE_EDGE || h > MAX_SOURCE_EDGE) return null
        val opts = BitmapFactory.Options().apply { inSampleSize = sampleSize(w, h, MAX_EDGE) }
        return BitmapFactory.decodeByteArray(bytes, 0, bytes.size, opts)
    }

    /** JPEG の始まりの印(FF D8 FF)があるか。 */
    fun isJpeg(bytes: ByteArray): Boolean =
        bytes.size >= 3 && bytes[0] == 0xFF.toByte() && bytes[1] == 0xD8.toByte() && bytes[2] == 0xFF.toByte()

    /** 長い辺が [maxEdge] 以下になる、いちばん小さい 2 の累乗の間引き。 */
    fun sampleSize(width: Int, height: Int, maxEdge: Int): Int {
        var n = 1
        while (maxOf(width, height) / n > maxEdge) n *= 2
        return n
    }
}

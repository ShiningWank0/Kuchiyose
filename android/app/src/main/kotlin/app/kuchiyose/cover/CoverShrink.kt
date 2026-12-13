package app.kuchiyose.cover

import kotlin.math.roundToInt

/** 表紙の画像の大きさ。長辺を 800px にそろえ、それより小さい画像は引き伸ばさない。 */
object CoverSize {
    const val LONG_SIDE = 800

    data class Size(val width: Int, val height: Int)

    /** 縦横の比を保ったまま、長辺が [longSide] 以下になる大きさを返す。 */
    fun fit(width: Int, height: Int, longSide: Int = LONG_SIDE): Size {
        require(width > 0 && height > 0) { "size must be positive: ${width}x$height" }
        require(longSide > 0) { "longSide must be positive: $longSide" }
        val long = maxOf(width, height)
        if (long <= longSide) return Size(width, height)
        val scale = longSide.toDouble() / long
        return if (width >= height) {
            Size(longSide, maxOf(1, (height * scale).roundToInt()))
        } else {
            Size(maxOf(1, (width * scale).roundToInt()), longSide)
        }
    }
}

/** 表紙の JPEG の画質の選び方。1 枚 100KB 程度を目安に、高い画質から順に試す。 */
object CoverJpeg {
    const val TARGET_BYTES = 100 * 1024

    /** 試す画質。下げすぎると題名の字が崩れるので 60 で止める。 */
    val QUALITIES = listOf(85, 80, 75, 70, 65, 60)

    /**
     * [encodeAt] で画質ごとに JPEG を作り、[target] バイト以下になった最初のものを返す。
     * どの画質でも超えるときは、いちばん低い画質のものを返す(目安なので止めない)。
     */
    fun encode(target: Int = TARGET_BYTES, encodeAt: (quality: Int) -> ByteArray): ByteArray {
        var last = ByteArray(0)
        for (quality in QUALITIES) {
            last = encodeAt(quality)
            if (last.size <= target) return last
        }
        return last
    }
}

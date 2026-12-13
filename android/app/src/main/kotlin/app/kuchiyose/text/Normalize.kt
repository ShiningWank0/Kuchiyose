package app.kuchiyose.text

import java.text.Normalizer
import java.util.Locale

/**
 * 探す・比べるための文字の整え(§11・§12・§17.6)。サーバーの internal/normalize と同じ結果にする。
 * 端末内の蔵書データのタイトル・シリーズはサーバーがこの形にして渡すので、検索の語も同じ形にしてから比べる。
 *
 * - [search]: NFKC(全角・半角をそろえる)、英字を小文字に、カタカナをひらがなに、空白を 1 つに。
 * - [seriesKey]: [search] のうえで「新装版」などの語と、空白・記号を除く。
 * - [volumeNumber]: 巻の表記から数字の巻を取り出す。
 */
object Normalize {
    fun search(s: String): String {
        val n = Normalizer.normalize(s, Normalizer.Form.NFKC)
        val b = StringBuilder(n.length)
        var space = false
        var i = 0
        while (i < n.length) {
            val cp = n.codePointAt(i)
            i += Character.charCount(cp)
            if (isSpace(cp)) {
                space = b.isNotEmpty()
                continue
            }
            if (space) {
                b.append(' ')
                space = false
            }
            b.appendCodePoint(foldKana(Character.toLowerCase(cp)))
        }
        return b.toString()
    }

    /** シリーズの比べる用の形(books.series_norm と同じ)。 */
    fun seriesKey(s: String): String {
        var t = search(s)
        for (w in editionKeys) t = t.replace(w, " ")
        return compact(t)
    }

    /** 比べる用の形(サーバーの normalize.Key)。[search] のうえで、空白・句読点・記号を除く。 */
    fun key(s: String): String = compact(search(s))

    /**
     * 巻の表記 [a] と [b] が同じ巻か(サーバーの books の sameVolume)。両方が数字の巻なら番号で、
     * 両方が数字でない巻なら [key] の形で比べる。片方だけ数字なら違う巻。
     */
    fun sameVolume(a: String, b: String): Boolean {
        val an = volumeNumber(a)
        val bn = volumeNumber(b)
        return when {
            an != null && bn != null -> an == bn
            (an == null) != (bn == null) -> false
            else -> key(a) == key(b)
        }
    }

    /** 数字の巻として扱う番号の上限(サーバーの MaxVolumeNumber)。 */
    const val MAX_VOLUME_NUMBER = 9999

    /**
     * 巻の表記から数字の巻を取り出す。"3"・"３"・"第3巻"・"Vol.3"・"(3)" は 3。
     * "上"・"外伝"・"3.5"・"1-2"・漢数字、上限を超える番号は null。
     */
    fun volumeNumber(volume: String): Int? {
        var s = Normalizer.normalize(volume, Normalizer.Form.NFKC).lowercase(Locale.ROOT).trim(::isSpaceChar)
        volumePrefixes.firstOrNull { s.startsWith(it) }?.let { s = s.substring(it.length).trim(::isSpaceChar) }
        volumeSuffixes.firstOrNull { s.endsWith(it) }?.let { s = s.substring(0, s.length - it.length).trim(::isSpaceChar) }
        if (s.isEmpty() || s.length > 9 || !s.all { it in '0'..'9' }) return null
        return s.toInt().takeIf { it <= MAX_VOLUME_NUMBER }
    }

    private val volumePrefixes = listOf("volume", "vol.", "vol", "no.", "no", "第", "#", "(", "[")
    private val volumeSuffixes = listOf("巻", "集", "号", ")", "]")

    // シリーズ名から除く版の語(§13)。サーバーと同じ並び。search の形にし、長いものから順に除く。
    private val editionWords = listOf(
        "初回限定版", "新装改訂版", "改訂新版", "完全限定版",
        "新装版", "特装版", "限定版", "愛蔵版", "完全版", "豪華版", "通常版", "普及版",
        "決定版", "文庫版", "新書版", "復刻版", "合本版", "改訂版", "電子版", "ワイド版", "新版",
        "deluxe edition", "special edition", "limited edition", "new edition", "revised edition",
    )
    private val editionKeys = editionWords.map(::search).sortedByDescending { it.codePointCount(0, it.length) }

    /** Go の unicode.IsSpace と同じ。 */
    private fun isSpace(cp: Int): Boolean = when (cp) {
        '\t'.code, '\n'.code, 0x0B, 0x0C, '\r'.code, ' '.code, 0x85, 0xA0 -> true
        else -> cp > 0xFF && Character.getType(cp).let {
            it == Character.SPACE_SEPARATOR.toInt() || it == Character.LINE_SEPARATOR.toInt() ||
                it == Character.PARAGRAPH_SEPARATOR.toInt()
        }
    }

    private fun isSpaceChar(c: Char): Boolean = isSpace(c.code)

    private fun isPunctOrSymbol(cp: Int): Boolean = when (Character.getType(cp).toByte()) {
        Character.CONNECTOR_PUNCTUATION, Character.DASH_PUNCTUATION, Character.START_PUNCTUATION,
        Character.END_PUNCTUATION, Character.INITIAL_QUOTE_PUNCTUATION, Character.FINAL_QUOTE_PUNCTUATION,
        Character.OTHER_PUNCTUATION, Character.MATH_SYMBOL, Character.CURRENCY_SYMBOL,
        Character.MODIFIER_SYMBOL, Character.OTHER_SYMBOL,
        -> true
        else -> false
    }

    private fun compact(s: String): String {
        val b = StringBuilder(s.length)
        var i = 0
        while (i < s.length) {
            val cp = s.codePointAt(i)
            i += Character.charCount(cp)
            if (!isSpace(cp) && !isPunctOrSymbol(cp)) b.appendCodePoint(cp)
        }
        return b.toString()
    }

    /** カタカナをひらがなにする(ァ〜ヶ、ヽ・ヾ)。 */
    private fun foldKana(cp: Int): Int = when (cp) {
        in 0x30A1..0x30F6, 0x30FD, 0x30FE -> cp - 0x60
        else -> cp
    }
}

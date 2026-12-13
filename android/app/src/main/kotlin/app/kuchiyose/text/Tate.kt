package app.kuchiyose.text

/**
 * 縦組みの布装の表紙の題名を、立てる所(縦中横)とそのままの所に分ける(DESIGN.md の「布装の表紙」)。
 * サーバーの internal/web/tate.go と同じ決まり。
 *
 * 立てるのは、半角の 1〜2 桁の数字(前後が英数字・「.」「,」でないもの)と、半角の「!」「?」の 1〜2 個のつながり。
 * 3 桁以上の数字や英字の中の数字(「10th」など)は、横に寝たままにする。
 */
object Tate {
    data class Run(val text: String, val up: Boolean)

    fun runs(s: String): List<Run> {
        val out = mutableListOf<Run>()
        val plain = StringBuilder()
        fun flush() {
            if (plain.isNotEmpty()) {
                out += Run(plain.toString(), false)
                plain.setLength(0)
            }
        }
        fun up(t: String) {
            flush()
            out += Run(t, true)
        }
        var i = 0
        while (i < s.length) {
            val c = s[i]
            when {
                isDigit(c) -> {
                    var j = i
                    while (j < s.length && isDigit(s[j])) j++
                    if (j - i <= 2 && !isWord(s, i - 1) && !isWord(s, j)) up(s.substring(i, j)) else plain.append(s, i, j)
                    i = j
                }
                c == '!' || c == '?' -> {
                    var j = i
                    while (j < s.length && (s[j] == '!' || s[j] == '?')) j++
                    var k = i
                    while (k < j) {
                        up(s.substring(k, minOf(k + 2, j)))
                        k += 2
                    }
                    i = j
                }
                else -> {
                    plain.append(c)
                    i++
                }
            }
        }
        flush()
        return out
    }

    private fun isDigit(c: Char) = c in '0'..'9'

    /** s[i] が数字につながる英数字や小数点・桁の区切りか(範囲の外は false)。 */
    private fun isWord(s: String, i: Int): Boolean {
        if (i < 0 || i >= s.length) return false
        val c = s[i]
        return isDigit(c) || c == '.' || c == ',' || c in 'a'..'z' || c in 'A'..'Z'
    }
}

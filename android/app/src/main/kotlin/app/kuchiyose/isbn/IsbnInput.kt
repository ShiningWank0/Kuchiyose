package app.kuchiyose.isbn

/**
 * 手で打った ISBN を確かめ、保存する形の ISBN-13 にする(サーバーの internal/isbn の Clean・Parse と同じ決まり)。
 * ハイフンや空白・全角の数字が入っていてもよい。ISBN-10 は ISBN-13 に直す。
 */
object IsbnInput {
    /** 正しければ ISBN-13、そうでなければ null(雑誌・2 段目のバーコード・チェックの数字の誤り・形の誤り)。 */
    fun parse(s: String): String? {
        val c = clean(s)
        return when (c.length) {
            10 -> toIsbn13(c)
            13 -> c.takeIf { it.all(Char::isDigit09) && (it.startsWith("978") || it.startsWith("979")) && Isbn.checkDigitOk(it) }
            else -> null
        }
    }

    /** 区切り(ハイフンの仲間と空白)を除き、全角の数字と X を半角に、小文字の x を大文字にする。ほかの文字は残す。 */
    fun clean(s: String): String = buildString {
        for (ch in s) {
            when {
                ch in '0'..'9' || ch == 'X' -> append(ch)
                ch == 'x' || ch == 'Ｘ' || ch == 'ｘ' -> append('X')
                ch in '０'..'９' -> append('0' + (ch - '０'))
                ch in SEPARATORS -> Unit
                else -> append(ch)
            }
        }
    }

    private const val SEPARATORS = "- \t\n\r ‐‑‒–—−ー－　"

    private fun toIsbn13(s: String): String? {
        if (!s.substring(0, 9).all(Char::isDigit09)) return null
        val last = s[9]
        if (last != 'X' && !last.isDigit09()) return null
        var sum = 0
        for (i in 0 until 9) sum += (s[i] - '0') * (10 - i)
        val c = (11 - sum % 11) % 11
        if (last != (if (c == 10) 'X' else '0' + c)) return null
        val d12 = "978" + s.substring(0, 9)
        var e = 0
        for (i in 0 until 12) e += (d12[i] - '0') * (if (i % 2 == 0) 1 else 3)
        return d12 + ((10 - e % 10) % 10)
    }

    private fun Char.isDigit09(): Boolean = this in '0'..'9'
}

package app.kuchiyose.library

import app.kuchiyose.text.Normalize

/** 一覧の絞り込み(§11 の APK)。端末内の蔵書データの項目(タイトル・シリーズ・ISBN・タグ)だけで探す。 */
data class ShelfQuery(
    val ownership: Ownership = Ownership.OWNED,
    val text: String = "",
    val format: Format = Format.ANY,
    val read: ReadFilter = ReadFilter.ANY,
    /** すべて付いている本だけ。 */
    val tags: Set<String> = emptySet(),
) {
    enum class Format { ANY, PAPER, EBOOK }
    enum class ReadFilter { ANY, UNREAD, READ }

    /** 状態のタブと検索の語のほかに、条件があるか(絞り込みのボタンの印に使う)。 */
    val filtered: Boolean get() = format != Format.ANY || read != ReadFilter.ANY || tags.isNotEmpty()
}

object Shelf {
    /** [q] に合う本を、タイトル・巻・ID の順に並べて返す。 */
    fun filter(books: List<CopyBook>, q: ShelfQuery): List<CopyBook> {
        val text = Words.of(q.text)
        return books.filter { b ->
            b.ownership == q.ownership &&
                when (q.format) {
                    ShelfQuery.Format.ANY -> true
                    ShelfQuery.Format.PAPER -> b.formatPaper
                    ShelfQuery.Format.EBOOK -> b.formatEbook
                } &&
                when (q.read) {
                    ShelfQuery.ReadFilter.ANY -> true
                    ShelfQuery.ReadFilter.UNREAD -> !b.isRead
                    ShelfQuery.ReadFilter.READ -> b.isRead
                } &&
                b.tags.containsAll(q.tags) &&
                (text == null || text.matches(b))
        }.sortedWith(ORDER)
    }

    /** タイトル(探す用の形)、数字の巻は番号の順で数字でない巻の前、巻の表記、ID の順。 */
    val ORDER: Comparator<CopyBook> = compareBy<CopyBook> { it.titleNorm }
        .thenBy { Normalize.volumeNumber(it.volume) ?: Int.MAX_VALUE }
        .thenBy { Normalize.search(it.volume) }
        .thenBy { it.id }

    /** [ownership] の本に付いているタグと、その本の数。名前の順。 */
    fun tagCounts(books: List<CopyBook>, ownership: Ownership): List<Pair<String, Int>> =
        books.asSequence().filter { it.ownership == ownership }.flatMap { it.tags.asSequence() }
            .groupingBy { it }.eachCount().toList().sortedBy { it.first }

    /** 検索の語を、比べる項目ごとの形にしたもの。サーバーの一覧の検索(internal/books/search.go)と同じ考え方。 */
    private class Words(val search: String, val series: String, val isbn: String?) {
        fun matches(b: CopyBook): Boolean =
            (search.isNotEmpty() && b.titleNorm.contains(search)) ||
                (series.isNotEmpty() && b.seriesNorm.contains(series)) ||
                (isbn != null && b.isbn.contains(isbn)) ||
                (search.isNotEmpty() && b.tags.any { Normalize.search(it).contains(search) })

        companion object {
            fun of(text: String): Words? {
                val t = text.trim()
                if (t.isEmpty()) return null
                return Words(Normalize.search(t), Normalize.seriesKey(t), isbnWords(t))
            }
        }
    }

    /** ISBN として打った語なら、区切りを除いた形(ISBN-10 は ISBN-13 に直す)。そうでなければ null。 */
    internal fun isbnWords(text: String): String? {
        val c = StringBuilder()
        for (ch in java.text.Normalizer.normalize(text, java.text.Normalizer.Form.NFKC)) {
            when {
                ch in '0'..'9' -> c.append(ch)
                ch == 'X' || ch == 'x' -> c.append('X')
                ch in SEPARATORS -> Unit
                else -> return null
            }
        }
        if (c.isEmpty()) return null
        val s = c.toString()
        return toIsbn13(s) ?: s
    }

    // ハイフンの仲間と空白。全角のものは NFKC で半角になる。
    private const val SEPARATORS = "- \t\n\r ‐‑‒–—−ー"

    /** 正しい ISBN-10 なら ISBN-13 に直す。 */
    internal fun toIsbn13(s: String): String? {
        if (s.length != 10 || !s.substring(0, 9).all { it in '0'..'9' }) return null
        val last = s[9]
        if (last != 'X' && last !in '0'..'9') return null
        var sum = 0
        for (i in 0 until 10) {
            val d = if (i == 9 && last == 'X') 10 else s[i] - '0'
            sum += (10 - i) * d
        }
        if (sum % 11 != 0) return null
        val d12 = "978" + s.substring(0, 9)
        var e = 0
        for (i in 0 until 12) e += (d12[i] - '0') * (if (i % 2 == 0) 1 else 3)
        return d12 + ((10 - e % 10) % 10)
    }
}

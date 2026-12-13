package app.kuchiyose.library

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * テスト用の 1 冊。title・series は探す用・比べる用に整えた形(title_norm・series_norm)、
 * display・seriesName は表示用の形(title・series)。
 */
internal fun book(
    id: String,
    title: String = "",
    series: String = "",
    display: String = "",
    seriesName: String = "",
    volume: String = "",
    isbn: String = "",
    ownership: Ownership = Ownership.OWNED,
    paper: Boolean = true,
    ebook: Boolean = false,
    read: Boolean = false,
    tags: List<String> = emptyList(),
) = CopyBook(
    id = id, isbn = isbn, title = display, series = seriesName, titleNorm = title, seriesNorm = series, volume = volume, editionName = "",
    ownership = ownership, formatPaper = paper, formatEbook = ebook, isRead = read, tags = tags, version = 1,
)

class ShelfTest {
    private val books = listOf(
        book("a3", title = "わんぴーす", series = "onepiece", volume = "10", isbn = "9784088820798", tags = listOf("漫画")),
        book("a1", title = "わんぴーす", series = "onepiece", volume = "2", read = true, tags = listOf("漫画", "完結")),
        book("a2", title = "わんぴーす", series = "onepiece", volume = "外伝"),
        book("b1", title = "涼宮はるひの憂鬱", series = "涼宮はるひ", volume = "1", ebook = true, paper = false),
        book("c1", title = "手放した本", ownership = Ownership.RELEASED),
    )

    private fun ids(q: ShelfQuery) = Shelf.filter(books, q).map { it.id }

    @Test
    fun ownedTabSortsByTitleThenVolume() {
        assertEquals(listOf("a1", "a3", "a2", "b1"), ids(ShelfQuery()))
    }

    @Test
    fun releasedTab() {
        assertEquals(listOf("c1"), ids(ShelfQuery(ownership = Ownership.RELEASED)))
    }

    @Test
    fun searchesTheTitleInTheSameShape() {
        // カタカナ・全角で打っても、探す用の形にしてから比べる。
        assertEquals(listOf("a1", "a3", "a2"), ids(ShelfQuery(text = "ワンピース")))
        assertEquals(listOf("b1"), ids(ShelfQuery(text = "ハルヒ")))
    }

    @Test
    fun searchesTheSeriesInTheCompactShape() {
        assertEquals(listOf("a1", "a3", "a2"), ids(ShelfQuery(text = "ＯＮＥ ＰＩＥＣＥ")))
    }

    @Test
    fun searchesTheIsbnWithHyphensAndIsbn10() {
        assertEquals(listOf("a3"), ids(ShelfQuery(text = "978-4-08-882079-8")))
        assertEquals(listOf("a3"), ids(ShelfQuery(text = "4-08-882079-7")))
    }

    @Test
    fun searchesTags() {
        assertEquals(listOf("a1"), ids(ShelfQuery(text = "完結")))
    }

    @Test
    fun filtersFormatReadAndAllTags() {
        assertEquals(listOf("b1"), ids(ShelfQuery(format = ShelfQuery.Format.EBOOK)))
        assertEquals(listOf("a1"), ids(ShelfQuery(read = ShelfQuery.ReadFilter.READ)))
        assertEquals(listOf("a3", "a2", "b1"), ids(ShelfQuery(read = ShelfQuery.ReadFilter.UNREAD)))
        assertEquals(listOf("a1", "a3"), ids(ShelfQuery(tags = setOf("漫画"))))
        assertEquals(listOf("a1"), ids(ShelfQuery(tags = setOf("漫画", "完結"))))
    }

    @Test
    fun filteredMark() {
        assertFalse(ShelfQuery(text = "x").filtered)
        assertTrue(ShelfQuery(tags = setOf("漫画")).filtered)
    }

    @Test
    fun tagCounts() {
        assertEquals(listOf("完結" to 1, "漫画" to 2), Shelf.tagCounts(books, Ownership.OWNED))
        assertEquals(emptyList<Pair<String, Int>>(), Shelf.tagCounts(books, Ownership.RELEASED))
    }

    @Test
    fun isbnWords() {
        assertEquals("9784088820798", Shelf.isbnWords("４０８８８２０７９７"))
        assertEquals("9784000000086", Shelf.isbnWords("400000008x"))
        assertEquals("4088820798", Shelf.isbnWords("4088820798")) // 誤った ISBN-10 はそのまま
        assertEquals("978", Shelf.isbnWords("978"))
        assertNull(Shelf.isbnWords("進撃"))
        assertNull(Shelf.isbnWords("--"))
    }
}

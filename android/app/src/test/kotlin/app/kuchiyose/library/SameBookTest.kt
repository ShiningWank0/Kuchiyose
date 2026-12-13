package app.kuchiyose.library

import org.junit.Assert.assertEquals
import org.junit.Test

class SameBookTest {
    private val books = listOf(
        book("a", title = "わんぴーす", display = "ワンピース", volume = "10", isbn = "9784088820798"),
        book("b", title = "わんぴーす", display = "ワンピース", volume = "第11巻"),
        book("c", title = "うえのほん", display = "上の本", volume = "上"),
        // 送信待ちの追加の本(整えたタイトルが無い)。
        book("d", title = "", display = "ﾅﾂﾉﾎﾝ", volume = ""),
    )

    private fun ids(isbn: String, title: String, volume: String) = SameBook.find(books, isbn, title, volume).map { it.id }

    @Test
    fun matchesByIsbnWhenGiven() {
        assertEquals(listOf("a"), ids("9784088820798", "別の本", "1"))
        assertEquals(emptyList<String>(), ids("9784088725093", "ワンピース", "11"))
    }

    @Test
    fun matchesTheNormalizedTitleAndTheSameVolume() {
        assertEquals(listOf("b"), ids("", "ワンピース", "11"))
        assertEquals(listOf("a"), ids("", "わんぴーす", "10"))
        assertEquals(emptyList<String>(), ids("", "ワンピース", "12"))
        assertEquals(listOf("c"), ids("", "上の本", "上"))
        assertEquals(emptyList<String>(), ids("", "上の本", "1"))
    }

    @Test
    fun comparesPendingAddsByTheirDisplayTitle() {
        assertEquals(listOf("d"), ids("", "ナツノホン", ""))
    }

    @Test
    fun needsATitle() {
        assertEquals(emptyList<String>(), ids("", " ", ""))
    }
}

class SameVolumeTest {
    @Test
    fun comparesNumbersByValueAndWordsByKey() {
        assertEquals(true, app.kuchiyose.text.Normalize.sameVolume("3", "第３巻"))
        assertEquals(false, app.kuchiyose.text.Normalize.sameVolume("3", "上"))
        assertEquals(true, app.kuchiyose.text.Normalize.sameVolume("上", " 上 "))
        assertEquals(true, app.kuchiyose.text.Normalize.sameVolume("", ""))
    }
}

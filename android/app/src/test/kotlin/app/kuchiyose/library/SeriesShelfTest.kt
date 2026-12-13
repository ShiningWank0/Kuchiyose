package app.kuchiyose.library

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class SeriesShelfTest {
    private val books = listOf(
        book("x5", series = "onepiece", volume = "第5巻"),
        book("x1", series = "onepiece", volume = "1"),
        book("x3", series = "onepiece", volume = "Vol.3"),
        book("xg", series = "onepiece", volume = "外伝"),
        book("xr", series = "onepiece", volume = "2", ownership = Ownership.RELEASED),
        book("y1", series = "あずまんが大王", volume = "上"),
        book("z1", series = "", volume = "1"),
    )

    @Test
    fun allListsOwnedSeriesByName() {
        val all = SeriesShelf.all(books)
        assertEquals(listOf("onepiece", "あずまんが大王"), all.map { it.key })
    }

    @Test
    fun missingVolumesUpToTheOwnedMax() {
        val s = SeriesShelf.byKey(books, "onepiece")!!
        // 手放した 2 巻は所持していない巻に数える。
        assertEquals(listOf(2, 4), s.missing)
        assertEquals(0, s.missingMore)
        assertEquals(5, s.ownedMax)
        assertEquals(listOf("x1", "x3", "x5", "xg"), s.books.map { it.id })
    }

    @Test
    fun nonNumericVolumesAreListedButNotCounted() {
        val s = SeriesShelf.byKey(books, "あずまんが大王")!!
        assertEquals(0, s.ownedMax)
        assertEquals(emptyList<Int>(), s.missing)
        assertEquals(listOf("y1"), s.books.map { it.id })
    }

    @Test
    fun unknownSeries() {
        assertNull(SeriesShelf.byKey(books, "nothing"))
        assertNull(SeriesShelf.byKey(books, ""))
    }

    @Test
    fun missingIsCapped() {
        val (m, more) = SeriesShelf.missingVolumes(setOf(1000), 1000)
        assertEquals(SeriesShelf.MAX_MISSING, m.size)
        assertEquals(1, m.first())
        assertEquals(999 - SeriesShelf.MAX_MISSING, more)
    }
}

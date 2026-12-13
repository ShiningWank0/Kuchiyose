package app.kuchiyose.library

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class SeriesShelfTest {
    private val books = listOf(
        book("x5", series = "onepiece", volume = "第5巻", seriesName = "ONE PIECE（新装版）"),
        book("x1", series = "onepiece", volume = "1", seriesName = "ＯＮＥ ＰＩＥＣＥ"),
        book("x3", series = "onepiece", volume = "Vol.3"),
        book("xg", series = "onepiece", volume = "外伝"),
        book("xr", series = "onepiece", volume = "2", ownership = Ownership.RELEASED),
        book("y1", series = "あずまんが大王", volume = "上", seriesName = "あずまんが大王"),
        book("n1", series = "noraがみ", volume = "1"),
        book("z1", series = "", volume = "1"),
    )

    @Test
    fun allListsOwnedSeriesByName() {
        val all = SeriesShelf.all(books)
        // 表に出す名前を探す用の形にした順(「noraがみ」「one piece」「あずまんが大王」)。
        assertEquals(listOf("noraがみ", "onepiece", "あずまんが大王"), all.map { it.key })
    }

    @Test
    fun nameIsTheDisplayNameOfTheFirstVolumeWithOne() {
        // 巻の順で最初の、シリーズ名のある本(1 巻)の名前。
        assertEquals("ＯＮＥ ＰＩＥＣＥ", SeriesShelf.byKey(books, "onepiece")!!.name)
        assertEquals("あずまんが大王", SeriesShelf.byKey(books, "あずまんが大王")!!.name)
        // どの本にも表示用の名前が無ければ(前のサーバーの写し)、整えた名前を出す。
        assertEquals("noraがみ", SeriesShelf.byKey(books, "noraがみ")!!.name)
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
    fun missingVolumesUpToTheKnownLatestWhenItIsLarger() {
        val latest = mapOf("onepiece" to 7, "あずまんが大王" to 2)
        val s = SeriesShelf.byKey(books, "onepiece", latest)!!
        assertEquals(listOf(2, 4, 6, 7), s.missing)
        // 所持している最大の巻は所持している本だけで数える(知っている最新の巻では変わらない)。
        assertEquals(5, s.ownedMax)
        // 数字の巻を持っていないシリーズも、知っている最新の巻までを数える。
        assertEquals(listOf(1, 2), SeriesShelf.byKey(books, "あずまんが大王", latest)!!.missing)
        // all でも同じ。
        assertEquals(listOf(2, 4, 6, 7), SeriesShelf.all(books, latest).first { it.key == "onepiece" }.missing)
    }

    @Test
    fun knownLatestBelowTheOwnedMaxChangesNothing() {
        assertEquals(listOf(2, 4), SeriesShelf.byKey(books, "onepiece", mapOf("onepiece" to 3))!!.missing)
        // 知っている最新の巻の無いシリーズは 0 として扱う。
        assertEquals(emptyList<Int>(), SeriesShelf.byKey(books, "noraがみ", mapOf("onepiece" to 9))!!.missing)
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

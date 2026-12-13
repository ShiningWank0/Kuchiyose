package app.kuchiyose.library

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test

class OwnershipStatusTest {
    private fun book(ownership: Ownership, paper: Boolean = false, ebook: Boolean = false, id: String = "1") = CopyBook(
        id = id, isbn = "9784000000000", title = "", series = "", titleNorm = "", seriesNorm = "", volume = "", editionName = "",
        ownership = ownership, formatPaper = paper, formatEbook = ebook, isRead = false, tags = emptyList(), version = 1,
    )

    @Test
    fun followsThePriorityOfTheServer() {
        assertEquals(OwnershipStatus.NOT_OWNED, OwnershipStatus.of(emptyList()))
        assertEquals(OwnershipStatus.PREVIOUSLY_OWNED, OwnershipStatus.of(listOf(book(Ownership.RELEASED, paper = true))))
        assertEquals(OwnershipStatus.OWNED_EBOOK, OwnershipStatus.of(listOf(book(Ownership.OWNED, ebook = true))))
        assertEquals(OwnershipStatus.OWNED_PAPER, OwnershipStatus.of(listOf(book(Ownership.OWNED, paper = true, ebook = true))))
        // 紙の本は、電子版・手放した本より先。
        assertEquals(
            OwnershipStatus.OWNED_PAPER,
            OwnershipStatus.of(
                listOf(
                    book(Ownership.RELEASED, id = "1"),
                    book(Ownership.OWNED, ebook = true, id = "2"),
                    book(Ownership.OWNED, paper = true, id = "3"),
                ),
            ),
        )
        // 電子版は、手放した本より先。
        assertEquals(
            OwnershipStatus.OWNED_EBOOK,
            OwnershipStatus.of(listOf(book(Ownership.RELEASED, paper = true, id = "1"), book(Ownership.OWNED, ebook = true, id = "2"))),
        )
        // 形の印のない「持っている」本は、紙とも電子とも言えないので、持っていないと同じ(サーバーと同じ)。
        assertEquals(OwnershipStatus.NOT_OWNED, OwnershipStatus.of(listOf(book(Ownership.OWNED))))
    }

    @Test
    fun readsOnlyKnownOwnership() {
        assertEquals(Ownership.OWNED, Ownership.fromWire("owned"))
        assertEquals(Ownership.RELEASED, Ownership.fromWire("released"))
        // 買う予定の本は端末内に持たない。
        assertEquals(null, Ownership.fromWire("wanted"))
        assertEquals(null, Ownership.fromWire("OWNED"))
    }

    @Test
    fun buildsChangesPaths() {
        assertEquals("/api/sync/changes?since=0&limit=500", ChangesPage.path(0, null))
        assertEquals("/api/sync/changes?since=42&limit=500", ChangesPage.path(42, null))
        val cursor = "f.12.0b9c3c5e-6f1a-4d7e-9a43-2a8c1f0e7d21"
        assertEquals("/api/sync/changes?cursor=$cursor&limit=500", ChangesPage.path(42, cursor))
        assertThrows(IllegalArgumentException::class.java) { ChangesPage.path(-1, null) }
        assertThrows(IllegalArgumentException::class.java) { ChangesPage.path(0, "f.1.x&since=0") }
    }

    @Test
    fun checksIdsAndCursors() {
        assertTrue(ChangesPage.isId("0b9c3c5e-6f1a-4d7e-9a43-2a8c1f0e7d21"))
        assertFalse(ChangesPage.isId(""))
        assertFalse(ChangesPage.isId("../x"))
        assertFalse(ChangesPage.isId("A"))
        assertTrue(ChangesPage.isCursor("d.7."))
        assertFalse(ChangesPage.isCursor("d.7.%26"))
        assertFalse(ChangesPage.isCursor("d 7"))
        assertFalse(ChangesPage.isCursor(""))
    }
}

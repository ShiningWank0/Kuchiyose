package app.kuchiyose.outbox

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class BookStatusTest {
    private val id = "0d6f3c1e-8a2b-4c5d-9e7f-1a2b3c4d5e6f"
    private val other = "1d6f3c1e-8a2b-4c5d-9e7f-1a2b3c4d5e6f"
    private val owned = BookStatus("owned", formatPaper = true, formatEbook = false, isRead = false)

    private fun op(seq: Long, kind: OpKind, bookId: String = id, ownership: TargetOwnership? = null, isRead: Boolean? = null) =
        PendingOp(
            seq = seq, opId = "op$seq", origin = "https://books.example.com", kind = kind, bookId = bookId,
            provisional = false, baseVersion = 3, allowDuplicate = false, bookJson = null, add = null,
            ownership = ownership, isRead = isRead, coverFile = null, bytes = 0, state = OpState.PENDING,
            review = null, createdAt = 0,
        )

    @Test
    fun appliesThisBooksChangesInOrder() {
        val ops = listOf(
            op(2, OpKind.SET_READ, isRead = false),
            op(1, OpKind.SET_READ, isRead = true),
            op(3, OpKind.SET_OWNERSHIP, ownership = TargetOwnership.RELEASED),
            op(4, OpKind.SET_READ, bookId = other, isRead = true),
        )
        assertEquals(owned.copy(ownership = "released", isRead = false), BookStatus.apply(owned, id, ops))
    }

    @Test
    fun marksDeleted() {
        assertTrue(BookStatus.apply(owned, id, listOf(op(1, OpKind.DELETE))).deleted)
        assertFalse(BookStatus.apply(owned, id, listOf(op(1, OpKind.DELETE, bookId = other))).deleted)
    }

    @Test
    fun movesAWantedBookToOwned() {
        val wanted = owned.copy(ownership = "wanted")
        assertEquals("owned", BookStatus.apply(wanted, id, listOf(op(1, OpKind.SET_OWNERSHIP, ownership = TargetOwnership.OWNED))).ownership)
    }

    @Test
    fun knowsWhetherAChangeIsWaiting() {
        assertTrue(BookStatus.hasPendingChange(id, listOf(op(1, OpKind.SET_READ, isRead = true))))
        assertFalse(BookStatus.hasPendingChange(id, listOf(op(1, OpKind.COVER))))
        assertFalse(BookStatus.hasPendingChange(id, listOf(op(1, OpKind.SET_READ, bookId = other, isRead = true))))
    }

    @Test
    fun followsTheWebPrimaryButtonRules() {
        assertEquals(
            BookActions(BookAction.READ, listOf(BookAction.CHANGE_OWNERSHIP, BookAction.DELETE)),
            BookActions.of(owned),
        )
        assertEquals(
            BookActions(null, listOf(BookAction.UNREAD, BookAction.CHANGE_OWNERSHIP, BookAction.DELETE)),
            BookActions.of(owned.copy(isRead = true)),
        )
        assertEquals(BookAction.OWN, BookActions.of(owned.copy(ownership = "wanted")).primary)
        assertEquals(BookAction.OWN, BookActions.of(owned.copy(ownership = "released")).primary)
    }
}

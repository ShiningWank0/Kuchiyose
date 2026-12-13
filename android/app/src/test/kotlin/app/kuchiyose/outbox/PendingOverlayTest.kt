package app.kuchiyose.outbox

import app.kuchiyose.library.CopyBook
import app.kuchiyose.library.Ownership
import app.kuchiyose.library.OwnershipStatus
import org.junit.Assert.assertEquals
import org.junit.Test

class PendingOverlayTest {
    private val isbn = "9784000000017"
    private var seq = 0L

    private fun copy(id: String, ownership: Ownership = Ownership.OWNED) = CopyBook(
        id = id, isbn = isbn, title = "", series = "", titleNorm = "", seriesNorm = "", volume = "", editionName = "", ownership = ownership,
        formatPaper = true, formatEbook = false, isRead = false, tags = emptyList(), version = 3,
    )

    private fun op(kind: OpKind, bookId: String, add: AddSummary? = null, ownership: TargetOwnership? = null, isRead: Boolean? = null) =
        PendingOp(
            seq = ++seq, opId = Uuid.random(), origin = "https://books.example.com", kind = kind, bookId = bookId,
            provisional = add != null, baseVersion = if (add != null) null else 3, allowDuplicate = false, bookJson = null,
            add = add, ownership = ownership, isRead = isRead, coverFile = null, bytes = 0, state = OpState.PENDING,
            review = null, createdAt = 0,
        )

    private fun add(ownership: TargetOwnership, paper: Boolean = false, ebook: Boolean = false) =
        AddSummary(isbn, "", "", ownership, paper, ebook, false)

    @Test
    fun addedBooksCountAsOwnedBeforeSending() {
        val r = PendingOverlay.apply(emptyList(), listOf(op(OpKind.ADD_ISBN, "p1", add(TargetOwnership.OWNED))))
        assertEquals(OwnershipStatus.OWNED_PAPER, OwnershipStatus.of(r))
        val e = PendingOverlay.apply(emptyList(), listOf(op(OpKind.ADD_MANUAL, "p1", add(TargetOwnership.OWNED, ebook = true))))
        assertEquals(OwnershipStatus.OWNED_EBOOK, OwnershipStatus.of(e))
        // 買う予定に入れた本は、所持には数えない。
        val w = PendingOverlay.apply(emptyList(), listOf(op(OpKind.ADD_ISBN, "p1", add(TargetOwnership.WANTED))))
        assertEquals(OwnershipStatus.NOT_OWNED, OwnershipStatus.of(w))
    }

    @Test
    fun changesAndDeletesApplyInOrder() {
        val books = listOf(copy("b1"))
        assertEquals(
            OwnershipStatus.PREVIOUSLY_OWNED,
            OwnershipStatus.of(PendingOverlay.apply(books, listOf(op(OpKind.SET_OWNERSHIP, "b1", ownership = TargetOwnership.RELEASED)))),
        )
        assertEquals(
            OwnershipStatus.NOT_OWNED,
            OwnershipStatus.of(PendingOverlay.apply(books, listOf(op(OpKind.SET_OWNERSHIP, "b1", ownership = TargetOwnership.WANTED)))),
        )
        assertEquals(OwnershipStatus.NOT_OWNED, OwnershipStatus.of(PendingOverlay.apply(books, listOf(op(OpKind.DELETE, "b1")))))
        // 追加した後に手放した本。
        val ops = listOf(
            op(OpKind.ADD_ISBN, "p1", add(TargetOwnership.OWNED)),
            op(OpKind.SET_OWNERSHIP, "p1", ownership = TargetOwnership.RELEASED),
        )
        assertEquals(OwnershipStatus.PREVIOUSLY_OWNED, OwnershipStatus.of(PendingOverlay.apply(emptyList(), ops)))
        val read = PendingOverlay.apply(books, listOf(op(OpKind.SET_READ, "b1", isRead = true)))
        assertEquals(true, read.single().isRead)
        // 知らない本への変更は無視する。表紙は所持に関わらない。
        assertEquals(books, PendingOverlay.apply(books, listOf(op(OpKind.SET_READ, "zz", isRead = true), op(OpKind.COVER, "b1"))))
    }
}

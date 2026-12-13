package app.kuchiyose.send

import app.kuchiyose.outbox.OpKind
import app.kuchiyose.outbox.OpState
import app.kuchiyose.outbox.PendingOp
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SendPlanTest {
    private var seq = 0L

    private fun op(kind: OpKind, book: String, provisional: Boolean = false, state: OpState = OpState.PENDING, bytes: Long = 100) =
        PendingOp(
            seq = ++seq, opId = "op$seq", origin = "https://books.example.com", kind = kind, bookId = book,
            provisional = provisional, baseVersion = if (provisional) null else 1, allowDuplicate = false, bookJson = null,
            add = null, ownership = null, isRead = null, coverFile = null, bytes = bytes, state = state, review = null, createdAt = 0,
        )

    private val both = DataKind.entries.toSet()

    @Test
    fun sendsTextBeforeImagesInOrder() {
        val cover = op(OpKind.COVER, "b1", bytes = 90_000)
        val read = op(OpKind.SET_READ, "b2")
        val delete = op(OpKind.DELETE, "b3")
        val ops = listOf(cover, read, delete)
        assertEquals(read, SendPlan.next(ops, both))
        assertEquals(cover, SendPlan.next(listOf(cover), both))
        // 画像だけを許すときは、文字が残っていても画像を送る。
        assertEquals(cover, SendPlan.next(ops, setOf(DataKind.IMAGE)))
        assertNull(SendPlan.next(listOf(cover), setOf(DataKind.TEXT)))
        assertNull(SendPlan.next(ops, emptySet()))
    }

    @Test
    fun waitsForAddsAndReviews() {
        val add = op(OpKind.ADD_ISBN, "p1", provisional = true)
        val laterRead = op(OpKind.SET_READ, "p1", provisional = true)
        // 追加は仮の ID でも送れる(ID はサーバーが作る)。その本への変更は、追加が反映されるまで送らない。
        assertEquals(add, SendPlan.next(listOf(add, laterRead), both))
        assertNull(SendPlan.next(listOf(laterRead), both))

        // 要確認の操作のある本は、後の操作を送らない。ほかの本は送る。
        val review = op(OpKind.SET_READ, "b1", state = OpState.REVIEW)
        val blocked = op(OpKind.SET_OWNERSHIP, "b1")
        val other = op(OpKind.DELETE, "b2")
        assertEquals(other, SendPlan.next(listOf(review, blocked, other), both))
        assertEquals(listOf(other), SendPlan.candidates(listOf(review, blocked, other)))
        // 要確認より前の操作は待たせない。
        val before = op(OpKind.SET_READ, "b9")
        val reviewAfter = op(OpKind.SET_OWNERSHIP, "b9", state = OpState.REVIEW)
        assertEquals(before, SendPlan.next(listOf(before, reviewAfter), both))
    }

    @Test
    fun summarizesWhatWillBeSent() {
        val s = SendPlan.summary(
            listOf(
                op(OpKind.ADD_ISBN, "p1", bytes = 200),
                op(OpKind.COVER, "p1", provisional = true, bytes = 90_000),
                op(OpKind.SET_READ, "b1", state = OpState.REVIEW),
                op(OpKind.SET_READ, "b1"),
            ),
        )
        assertEquals(SendPlan.Amount(1, 200), s.text)
        assertEquals(SendPlan.Amount(1, 90_000), s.image)
        assertTrue(SendPlan.summary(emptyList()).isEmpty)
    }

    @Test
    fun decidesFromSettings() {
        val mode = { n: NetworkKind, d: DataKind ->
            when {
                n == NetworkKind.MOBILE && d == DataKind.TEXT -> SendMode.CONFIRM
                else -> SendSettings.default(n, d)
            }
        }
        assertEquals(SendPlan.Decision(both, emptySet()), SendPlan.decide(NetworkKind.UNMETERED, mode))
        assertEquals(SendPlan.Decision(emptySet(), setOf(DataKind.TEXT)), SendPlan.decide(NetworkKind.MOBILE, mode))
        assertEquals(SendPlan.Decision(emptySet(), emptySet()), SendPlan.decide(NetworkKind.ROAMING, mode))
        assertEquals(SendPlan.Decision(emptySet(), emptySet()), SendPlan.decide(null, mode))
    }
}

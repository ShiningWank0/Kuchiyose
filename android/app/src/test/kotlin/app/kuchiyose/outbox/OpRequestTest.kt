package app.kuchiyose.outbox

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test

class OpRequestTest {
    private val opId = "5b0c1d2e-0000-4000-8000-000000000001"
    private val bookId = "7a6b0000-0000-4000-8000-000000000002"

    private fun op(
        kind: OpKind,
        bookJson: String? = null,
        baseVersion: Int? = null,
        provisional: Boolean = false,
        allowDuplicate: Boolean = false,
        ownership: TargetOwnership? = null,
        isRead: Boolean? = null,
    ) = PendingOp(
        seq = 1, opId = opId, origin = "https://books.example.com", kind = kind, bookId = bookId,
        provisional = provisional, baseVersion = baseVersion, allowDuplicate = allowDuplicate, bookJson = bookJson,
        add = null, ownership = ownership, isRead = isRead, coverFile = null, bytes = 0, state = OpState.PENDING,
        review = null, createdAt = 0,
    )

    @Test
    fun quotesStrings() {
        val sb = StringBuilder()
        JsonText.quote(sb, "a\"b\\c\nd\u0001e 月")
        assertEquals("\"a\\\"b\\\\c\\nd\\u0001e\\u2028月\"", sb.toString())
    }

    @Test
    fun addIsbn() {
        val book = NewBook(isbn = "9784000000017")
        assertFalse(book.hasBibliography)
        assertEquals("""{"isbn":"9784000000017","ownership":"owned"}""", book.toJson())
        // 追加は仮の ID(provisional)のままで送れる。book_id は送らない。
        assertEquals(
            """{"op_id":"$opId","kind":"add_isbn","book":{"isbn":"9784000000017","ownership":"owned"}}""",
            OpRequest.body(op(OpKind.ADD_ISBN, bookJson = book.toJson(), provisional = true)),
        )
    }

    @Test
    fun addManualWithEverything() {
        val book = NewBook(
            title = "月の船", volume = "2", authors = listOf(NewBook.Author("山田 花子"), NewBook.Author("Bob", "訳")),
            ownership = TargetOwnership.WANTED, formatEbook = true, isRead = true, copies = 2, memo = "1行目\n2行目",
            tags = listOf("漫画", "\"引用\""),
        )
        assertTrue(book.hasBibliography)
        assertEquals(
            """{"title":"月の船","volume":"2","authors":[{"name":"山田 花子"},{"name":"Bob","role":"訳"}],""" +
                """"ownership":"wanted","format_ebook":true,"is_read":true,"copies":2,"memo":"1行目\n2行目",""" +
                """"tags":["漫画","\"引用\""]}""",
            book.toJson(),
        )
        assertEquals(
            """{"op_id":"$opId","kind":"add_manual","allow_duplicate":true,"book":${book.toJson()}}""",
            OpRequest.body(op(OpKind.ADD_MANUAL, bookJson = book.toJson(), allowDuplicate = true)),
        )
    }

    @Test
    fun changes() {
        assertEquals(
            """{"op_id":"$opId","kind":"set_read","book_id":"$bookId","base_version":3,"is_read":true}""",
            OpRequest.body(op(OpKind.SET_READ, baseVersion = 3, isRead = true)),
        )
        assertEquals(
            """{"op_id":"$opId","kind":"set_ownership","book_id":"$bookId","base_version":3,"ownership":"released"}""",
            OpRequest.body(op(OpKind.SET_OWNERSHIP, baseVersion = 3, ownership = TargetOwnership.RELEASED)),
        )
        assertEquals(
            """{"op_id":"$opId","kind":"delete","book_id":"$bookId","base_version":4}""",
            OpRequest.body(op(OpKind.DELETE, baseVersion = 4)),
        )
    }

    @Test
    fun refusesWhatCannotBeSentYet() {
        // まだ追加が反映されていない本への変更、表紙(別の道)。
        assertThrows(IllegalArgumentException::class.java) { OpRequest.body(op(OpKind.SET_READ, provisional = true, isRead = true)) }
        assertThrows(IllegalArgumentException::class.java) { OpRequest.body(op(OpKind.COVER)) }
        assertEquals("/api/sync/covers?op_id=$opId&book_id=$bookId", OpRequest.coverPath(op(OpKind.COVER)))
        assertThrows(IllegalArgumentException::class.java) { OpRequest.coverPath(op(OpKind.COVER, provisional = true)) }
    }

    @Test
    fun uuids() {
        assertTrue(Uuid.isUuid(Uuid.random()))
        assertFalse(Uuid.isUuid("5B0C1D2E-0000-4000-8000-000000000001"))
        assertFalse(Uuid.isUuid("x"))
    }
}

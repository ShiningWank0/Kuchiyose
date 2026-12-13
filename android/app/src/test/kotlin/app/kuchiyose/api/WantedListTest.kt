package app.kuchiyose.api

import org.junit.Assert.assertEquals
import org.junit.Test

class WantedListTest {
    @Test
    fun asksForWantedBooksPageByPage() {
        assertEquals("/api/books?ownership=wanted&limit=50&offset=0", WantedList.listPath(0))
        assertEquals("/api/books?ownership=wanted&limit=50&offset=50", WantedList.listPath(50))
    }
}

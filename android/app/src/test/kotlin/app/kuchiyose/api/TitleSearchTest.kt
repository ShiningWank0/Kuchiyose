package app.kuchiyose.api

import app.kuchiyose.identity.Origin
import org.junit.Assert.assertEquals
import org.junit.Test

class TitleSearchTest {
    @Test
    fun encodesTheQueryIntoThePath() {
        assertEquals("/api/search?q=%E5%A4%9C%E3%81%AE+%E6%9C%AC%26x%3D1", TitleSearch.searchPath("夜の 本&x=1"))
    }

    @Test
    fun searchPathStaysOnTheOrigin() {
        val origin = Origin.parse("https://books.example.com")
        assertEquals("https://books.example.com/api/search?q=a%2F%2Fb", ApiClient.urlFor(origin, TitleSearch.searchPath("a//b")))
    }

    @Test
    fun addBodyAsksForAWantedPaperBook() {
        assertEquals(
            """{"q":"夜の\"本\"","index":3,"ownership":"wanted","format_paper":true}""",
            TitleSearch.addBody("夜の\"本\"", 3),
        )
    }

    @Test
    fun readsTheAddStatus() {
        assertEquals(TitleSearch.Added.ADDED, TitleSearch.added(201))
        assertEquals(TitleSearch.Added.SEARCH_AGAIN, TitleSearch.added(409))
        assertEquals(TitleSearch.Added.INVALID, TitleSearch.added(422))
        assertEquals(TitleSearch.Added.FAILED, TitleSearch.added(302))
        assertEquals(TitleSearch.Added.FAILED, TitleSearch.added(500))
    }
}

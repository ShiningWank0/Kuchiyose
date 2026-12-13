package app.kuchiyose.api

import app.kuchiyose.identity.Origin
import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Test

class ApiClientTest {
    private val origin = Origin.parse("https://books.example.com")

    @Test
    fun buildsUrlsOnTheRegisteredOrigin() {
        assertEquals("https://books.example.com/api/session", ApiClient.urlFor(origin, "/api/session"))
        assertEquals(
            "https://books.example.com:8443/api/sync/changes?since=0",
            ApiClient.urlFor(Origin.parse("https://books.example.com:8443"), "/api/sync/changes?since=0"),
        )
    }

    @Test
    fun rejectsPathsThatCouldLeaveTheOrigin() {
        listOf("api/session", "//evil.example.net/x", "", "/a\\b", "/a b", "/a\nb", "@evil.example.net/").forEach {
            assertThrows(it, IllegalArgumentException::class.java) { ApiClient.urlFor(origin, it) }
        }
    }
}

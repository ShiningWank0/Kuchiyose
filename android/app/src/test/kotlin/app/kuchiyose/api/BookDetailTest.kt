package app.kuchiyose.api

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class CoverPathTest {
    private val id = "0d6f3c1e-8a2b-4c5d-9e7f-1a2b3c4d5e6f"

    @Test
    fun acceptsTheServerCoverPath() {
        assertTrue(CoverPath.isServerCover("/covers/$id?v=0123456789abcdef"))
    }

    @Test
    fun rejectsOtherPathsAndHosts() {
        for (p in listOf(
            "",
            "/covers/$id",
            "/covers/$id?v=",
            "/covers/$id?v=ABC",
            "/covers/$id?v=abc&x=1",
            "/covers/$id/../../api/books?v=abc",
            "/covers/not-an-id?v=abc",
            "//example.com/covers/$id?v=abc",
            "https://example.com/covers/$id?v=abc",
            "/api/books/$id",
            "/covers/$id?v=abc\n",
        )) {
            assertFalse(p, CoverPath.isServerCover(p))
        }
    }

    @Test
    fun acceptsTheCheckCoverPathOfTheSameBook() {
        assertTrue(CoverPath.isCheckCover("/api/check/cover?isbn=9784000000002", "9784000000002"))
    }

    @Test
    fun rejectsOtherCheckCoverPaths() {
        val isbn = "9784000000002"
        for (p in listOf(
            "",
            "/api/check/cover?isbn=9784000000019",
            "/api/check/cover?isbn=978400000000",
            "/api/check/cover?isbn=97840000000021",
            "/api/check/cover?isbn=978400000000X",
            "/api/check/cover?isbn=9784000000002&x=1",
            "/api/check/cover?isbn=9784000000002\n",
            "/api/check/cover/?isbn=9784000000002",
            "/api/check?isbn=9784000000002",
            "//evil.example/api/check/cover?isbn=9784000000002",
            "https://books.example.com/api/check/cover?isbn=9784000000002",
            "/covers/$id?v=abc",
        )) {
            assertFalse(p, CoverPath.isCheckCover(p, isbn))
        }
    }
}

class AuthorsLineTest {
    @Test
    fun joinsNamesWithRolesInFullWidthParentheses() {
        val line = authorsLine(listOf(BookDetail.Author("山田太郎", "著"), BookDetail.Author("鈴木花子", "")))
        assertEquals("山田太郎（著）、鈴木花子", line)
    }

    @Test
    fun emptyWhenNoAuthors() {
        assertEquals("", authorsLine(emptyList()))
    }
}

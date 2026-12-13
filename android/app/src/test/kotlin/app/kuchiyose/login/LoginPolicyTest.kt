package app.kuchiyose.login

import app.kuchiyose.identity.Origin
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class LoginPolicyTest {
    private val origin = Origin.parse("https://books.example.com")

    @Test
    fun opensOnlyHttps() {
        assertTrue(LoginPolicy.mayOpen("https://books.example.com/"))
        assertTrue(LoginPolicy.mayOpen("https://auth.example.com/login?next=1"))
        listOf(
            "http://books.example.com/",
            "file:///sdcard/a.html",
            "content://x/y",
            "intent://scan/#Intent;scheme=zxing;end",
            "javascript:alert(1)",
            "data:text/html,hi",
            "https://alice@books.example.com/",
            "https:///nohost",
            "not a url",
        ).forEach { assertFalse(it, LoginPolicy.mayOpen(it)) }
    }

    @Test
    fun matchesTheOriginExactly() {
        assertTrue(LoginPolicy.isOrigin("https://books.example.com/", origin))
        assertTrue(LoginPolicy.isOrigin("https://books.example.com:443/x?y", origin))
        assertTrue(LoginPolicy.isOrigin("https://BOOKS.example.com/", origin))
        listOf(
            "http://books.example.com/",
            "https://books.example.com:8443/",
            "https://books.example.com.evil.example.net/",
            "https://evil.example.net/?https://books.example.com",
            "https://sub.books.example.com/",
            "https://alice@books.example.com/",
        ).forEach { assertFalse(it, LoginPolicy.isOrigin(it, origin)) }
        assertTrue(LoginPolicy.isOrigin("https://books.example.com:8443/", Origin.parse("https://books.example.com:8443")))
    }

    @Test
    fun showsTheHost() {
        assertEquals("auth.example.com", LoginPolicy.hostOf("https://auth.example.com/login"))
        assertEquals("", LoginPolicy.hostOf("not a url"))
    }
}

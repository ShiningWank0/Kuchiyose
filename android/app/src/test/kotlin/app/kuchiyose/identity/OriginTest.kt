package app.kuchiyose.identity

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

/** サーバーの internal/identity/identity_test.go の TestNormalizeOrigin と同じ例と、APK だけの国際化ドメイン名の例。 */
class OriginTest {
    @Test
    fun acceptsTheSameInputsAsTheServer() {
        val ok = mapOf(
            "https://kuchiyose.example.com" to "https://kuchiyose.example.com",
            "kuchiyose.example.com" to "https://kuchiyose.example.com",
            "HTTPS://Kuchiyose.Example.COM" to "https://kuchiyose.example.com",
            "https://kuchiyose.example.com." to "https://kuchiyose.example.com",
            "https://kuchiyose.example.com/" to "https://kuchiyose.example.com",
            "  https://kuchiyose.example.com  " to "https://kuchiyose.example.com",
            "https://kuchiyose.example.com:443" to "https://kuchiyose.example.com",
            "https://kuchiyose.example.com:8443" to "https://kuchiyose.example.com:8443",
            "kuchiyose.example.com.:8443/" to "https://kuchiyose.example.com:8443",
            "https://xn--r8jz45g.example.com" to "https://xn--r8jz45g.example.com",
            "https://192.0.2.10:8443" to "https://192.0.2.10:8443",
            "https://a-b.example.com" to "https://a-b.example.com",
        )
        for ((input, want) in ok) {
            assertEquals(input, want, Origin.parse(input).value)
        }
    }

    @Test
    fun rejectsTheSameInputsAsTheServer() {
        val bad = mapOf(
            "" to OriginException.Reason.EMPTY,
            "http://kuchiyose.example.com" to OriginException.Reason.NOT_HTTPS,
            "ftp://kuchiyose.example.com" to OriginException.Reason.NOT_HTTPS,
            "https://" to OriginException.Reason.BAD_HOST,
            "https://kuchiyose.example.com/path" to OriginException.Reason.NOT_HOST_ONLY,
            "https://kuchiyose.example.com//" to OriginException.Reason.NOT_HOST_ONLY,
            "https://kuchiyose.example.com?x=1" to OriginException.Reason.NOT_HOST_ONLY,
            "https://kuchiyose.example.com#x" to OriginException.Reason.NOT_HOST_ONLY,
            "https://user@kuchiyose.example.com" to OriginException.Reason.NOT_HOST_ONLY,
            "https://user:pass@kuchiyose.example.com" to OriginException.Reason.NOT_HOST_ONLY,
            "https://kuchiyose.example.com:" to OriginException.Reason.BAD_PORT,
            "https://kuchiyose.example.com:0" to OriginException.Reason.BAD_PORT,
            "https://kuchiyose.example.com:08443" to OriginException.Reason.BAD_PORT,
            "https://kuchiyose.example.com:65536" to OriginException.Reason.BAD_PORT,
            "https://kuchiyose.example.com:abc" to OriginException.Reason.BAD_PORT,
            "https://[2001:db8::1]" to OriginException.Reason.NOT_HOST_ONLY,
            "https://[2001:db8::1]:8443" to OriginException.Reason.NOT_HOST_ONLY,
            "https://kuchiyose..example.com" to OriginException.Reason.BAD_HOST,
            "https://-kuchiyose.example.com" to OriginException.Reason.BAD_HOST,
            "https://kuchiyose-.example.com" to OriginException.Reason.BAD_HOST,
            "https://kuchiyose_x.example.com" to OriginException.Reason.BAD_HOST,
            "https://kuchiyose.example.com\\x" to OriginException.Reason.NOT_HOST_ONLY,
            "https://kuchi yose.example.com" to OriginException.Reason.NOT_HOST_ONLY,
            "https://" + "a".repeat(64) + ".example.com" to OriginException.Reason.BAD_HOST,
            "https://" + "a.".repeat(127) + "aa" to OriginException.Reason.BAD_HOST,
        )
        for ((input, want) in bad) {
            try {
                Origin.parse(input)
                fail("accepted: $input")
            } catch (e: OriginException) {
                assertEquals(input, want, e.reason)
            }
        }
    }

    @Test
    fun convertsInternationalizedNamesToPunycode() {
        val o = Origin.parse("例え.example.com")
        assertEquals("https://xn--r8jz45g.example.com", o.value)
        assertEquals("例え.example.com", o.displayHost)
        assertTrue(o.isInternationalized)

        // Punycode で入れても、元の文字を出す。
        val p = Origin.parse("https://XN--R8JZ45G.example.com:8443")
        assertEquals("https://xn--r8jz45g.example.com:8443", p.value)
        assertEquals("例え.example.com", p.displayHost)
        assertTrue(p.isInternationalized)
    }

    @Test
    fun plainNamesAreNotInternationalized() {
        val o = Origin.parse("kuchiyose.example.com:8443")
        assertEquals("kuchiyose.example.com", o.host)
        assertEquals("kuchiyose.example.com", o.displayHost)
        assertFalse(o.isInternationalized)
    }

    @Test
    fun fullWidthLettersAreFoldedToAscii() {
        // 全角の英字は IDN の正規化で半角にそろう。Punycode のラベルにはならない。
        val o = Origin.parse("ｋｕｃｈｉｙｏｓｅ.example.com")
        assertEquals("https://kuchiyose.example.com", o.value)
        assertFalse(o.isInternationalized)
    }

    @Test
    fun rejectsBadInternationalizedNames() {
        try {
            Origin.parse("例え_x.example.com")
            fail("accepted")
        } catch (e: OriginException) {
            assertEquals(OriginException.Reason.BAD_HOST, e.reason)
        }
    }
}

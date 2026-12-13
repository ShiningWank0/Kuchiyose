package app.kuchiyose.identity

import org.junit.Assert.assertEquals
import org.junit.Assert.fail
import org.junit.Test

class PairingCodeTest {
    @Test
    fun normalizes() {
        assertEquals("0123456789ABCDEFGHJK", PairingCode.normalize("0123-4567-89AB-CDEF-GHJK"))
        assertEquals("0123456789ABCDEFGHJK", PairingCode.normalize(" 0123 4567\n89ab-cdef-ghjk "))
    }

    @Test
    fun rejects() {
        val bad = mapOf(
            "0123-4567-89AB-CDEF-GHJ" to PairingCodeException.Reason.LENGTH,
            "0123-4567-89AB-CDEF-GHJKM" to PairingCodeException.Reason.LENGTH,
            "" to PairingCodeException.Reason.LENGTH,
            // I・L・O・U は使わない文字。
            "0123-4567-89AB-CDEF-GHJI" to PairingCodeException.Reason.CHARACTERS,
            "0123-4567-89AB-CDEF-GHJO" to PairingCodeException.Reason.CHARACTERS,
            "0123-4567-89AB-CDEF-GHJ_" to PairingCodeException.Reason.CHARACTERS,
        )
        for ((input, want) in bad) {
            try {
                PairingCode.normalize(input)
                fail("accepted: $input")
            } catch (e: PairingCodeException) {
                assertEquals(input, want, e.reason)
            }
        }
    }
}

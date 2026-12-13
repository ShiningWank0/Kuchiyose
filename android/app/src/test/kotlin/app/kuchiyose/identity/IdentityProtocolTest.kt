package app.kuchiyose.identity

import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Test

/** サーバーの internal/identity/identity_test.go のテストのベクトル(identity と pair のメッセージ)で確かめる。 */
class IdentityProtocolTest {
    private val origin = "https://kuchiyose.example.com"
    private val nonce = hex("404142434445464748494a4b4c4d4e4f")
    private val publicKeyDer = "3059301306072a8648ce3d020106082a8648ce3d03010703420004" +
        "6bb5e7d1279df5a7b239673aaaddaf6837b9222ae9570a57cdd307cbce4e8b22" +
        "f84ef7820a5b490cbcb38c39f8eb5edd9483b49d89db405bfb8ce20edfb7fc9b"
    private val publicKey = hex(publicKeyDer)

    @Test
    fun identityMessage() {
        val want = "00000015" + hexOf("kuchiyose-identity-v1") +
            "0000001d" + hexOf(origin) +
            "00000010" + "404142434445464748494a4b4c4d4e4f"
        assertEquals(want, IdentityProtocol.identityMessage(origin, nonce).toHex())
    }

    @Test
    fun pairMessage() {
        val want = "00000011" + hexOf("kuchiyose-pair-v1") +
            "0000001d" + hexOf(origin) +
            "00000010" + "404142434445464748494a4b4c4d4e4f" +
            "0000005b" + publicKeyDer
        assertEquals(want, IdentityProtocol.pairMessage(origin, nonce, publicKey).toHex())
    }

    @Test
    fun rejectsNonAsciiOrigin() {
        assertThrows(IllegalArgumentException::class.java) {
            IdentityProtocol.identityMessage("https://例え.example.com", nonce)
        }
    }

    private fun hex(s: String): ByteArray = ByteArray(s.length / 2) { s.substring(it * 2, it * 2 + 2).toInt(16).toByte() }

    private fun hexOf(s: String): String = s.toByteArray(Charsets.US_ASCII).toHex()

    private fun ByteArray.toHex(): String = joinToString("") { "%02x".format(it) }
}

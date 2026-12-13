package app.kuchiyose.identity

import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Test

/**
 * バイト列の並び(長さ 4 バイト + 中身)を確かめる。公開鍵の欄は中身を問わないので、32 バイトの値で並びだけを見る。
 * サーバーの ECDSA のテストのベクトルが出たら、その値に替える。
 */
class IdentityProtocolTest {
    private val origin = "https://kuchiyose.example.com"
    private val nonce = hex("404142434445464748494a4b4c4d4e4f")
    private val publicKey = hex("03a107bff3ce10be1d70dd18e74bc09967e4d6309ba50d5f1ddc8664125531b8")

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
            "00000020" + "03a107bff3ce10be1d70dd18e74bc09967e4d6309ba50d5f1ddc8664125531b8"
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

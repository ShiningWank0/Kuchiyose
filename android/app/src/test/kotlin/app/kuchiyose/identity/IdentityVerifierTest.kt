package app.kuchiyose.identity

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.security.KeyFactory
import java.security.Signature
import java.security.spec.X509EncodedKeySpec

/** サーバーの internal/identity/identity_test.go のテストのベクトルで確かめる。 */
class IdentityVerifierTest {
    private val origin = Origin.parse("https://kuchiyose.example.com")
    private val nonce = hex("404142434445464748494a4b4c4d4e4f")
    private val code = "0123456789ABCDEFGHJK"
    private val publicKey = hex("03a107bff3ce10be1d70dd18e74bc09967e4d6309ba50d5f1ddc8664125531b8")
    private val signature = hex(
        "1ba8da1ff0a3d874bcfafeeef834272ff759ceeafcfcc82deac9f5b6a5f03617" +
            "650826691cbd1877830123e974c9fb69ed63d8ea9cbcbc390131a6e0e664a100",
    )
    private val pairProof = hex("44cc4a41c16c88c334ffcd0def38faba1962871b4b718af6b66eba866812158d")

    private val good = IdentityResponse(
        app = "kuchiyose",
        protocol = 1,
        origin = "https://kuchiyose.example.com",
        publicKey = IdentityVerifier.encode(publicKey),
        signature = IdentityVerifier.encode(signature),
        pairProof = IdentityVerifier.encode(pairProof),
    )

    @Test
    fun acceptsTheServerVector() {
        assertArrayEquals(publicKey, IdentityVerifier.verifyPairing(origin, nonce, code, good))
        assertTrue(IdentityVerifier.verifyRegistered(origin, nonce, publicKey, good.copy(pairProof = null)))
    }

    @Test
    fun rejectsAWrongCode() {
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, "0123456789ABCDEFGHJM", good))
    }

    @Test
    fun rejectsAMissingOrMalformedPairProof() {
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(pairProof = null)))
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(pairProof = good.pairProof + "=")))
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(pairProof = IdentityVerifier.encode(pairProof.copyOf(31)))))
    }

    @Test
    fun rejectsAnotherOriginOrNonce() {
        val other = Origin.parse("https://evil.example.com")
        // 応答のオリジンを書き換えても、署名が合わない。
        assertNull(IdentityVerifier.verifyPairing(other, nonce, code, good.copy(origin = other.value)))
        // 応答のオリジンが入れたものと違う。
        assertNull(IdentityVerifier.verifyPairing(other, nonce, code, good))
        val otherNonce = nonce.copyOf().also { it[0] = (it[0].toInt() xor 1).toByte() }
        assertNull(IdentityVerifier.verifyPairing(origin, otherNonce, code, good))
    }

    @Test
    fun rejectsATamperedSignature() {
        val bad = signature.copyOf().also { it[10] = (it[10].toInt() xor 1).toByte() }
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(signature = IdentityVerifier.encode(bad))))
    }

    @Test
    fun rejectsAnotherAppOrProtocol() {
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(app = "other")))
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(protocol = 2)))
    }

    @Test
    fun rejectsNonCanonicalOrWrongSizedValues() {
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(publicKey = good.publicKey + "=")))
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(publicKey = "not base64!")))
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(signature = IdentityVerifier.encode(signature.copyOf(63)))))
    }

    @Test
    fun registeredCheckRejectsAChangedKey() {
        val saved = publicKey.copyOf().also { it[0] = (it[0].toInt() xor 1).toByte() }
        assertFalse(IdentityVerifier.verifyRegistered(origin, nonce, saved, good))
    }

    @Test
    fun encodedKeyIsAValidX509Ed25519Key() {
        // KeyFactory を使わない道で渡す鍵(Android の KeyFactory に Ed25519 がないとき)。
        // JVM の Signature はこの鍵の型を受け取らないので、中身の X.509 を JVM で読み戻して確かめる。
        val key = IdentityVerifier.ed25519PublicKey(publicKey, useKeyFactory = false)
        assertEquals("Ed25519", key.algorithm)
        assertEquals("X.509", key.format)
        val parsed = KeyFactory.getInstance("Ed25519").generatePublic(X509EncodedKeySpec(key.encoded))
        val ok = Signature.getInstance("Ed25519").run {
            initVerify(parsed)
            update(IdentityProtocol.identityMessage(origin.value, nonce))
            verify(signature)
        }
        assertTrue(ok)
    }

    @Test
    fun noncesAreFreshAndLongEnough() {
        val a = IdentityVerifier.newNonce()
        val b = IdentityVerifier.newNonce()
        assertTrue(a.size in 16..64)
        assertFalse(a.contentEquals(b))
    }

    private fun hex(s: String): ByteArray = ByteArray(s.length / 2) { s.substring(it * 2, it * 2 + 2).toInt(16).toByte() }
}

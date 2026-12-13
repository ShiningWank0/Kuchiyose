package app.kuchiyose.identity

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.security.KeyPair
import java.security.KeyPairGenerator
import java.security.PrivateKey
import java.security.Signature
import java.security.spec.ECGenParameterSpec
import javax.crypto.Mac
import javax.crypto.spec.SecretKeySpec

/**
 * サーバーの役を JVM で作った P-256 の鍵で行い、応答の確かめを試す。
 * サーバーの PR のテストに固定の「確かめられる署名」が入ったら、そのベクトルでも確かめる。
 */
class IdentityVerifierTest {
    private val origin = Origin.parse("https://kuchiyose.example.com")
    private val nonce = hex("404142434445464748494a4b4c4d4e4f")
    private val code = "0123456789ABCDEFGHJK"
    private val server = keyPair("secp256r1")
    private val der = server.public.encoded

    private fun keyPair(curve: String): KeyPair =
        KeyPairGenerator.getInstance("EC").apply { initialize(ECGenParameterSpec(curve)) }.generateKeyPair()

    private fun sign(key: PrivateKey, origin: String, nonce: ByteArray): ByteArray =
        Signature.getInstance("SHA256withECDSA").run {
            initSign(key)
            update(IdentityProtocol.identityMessage(origin, nonce))
            sign()
        }

    private fun proof(code: String, publicKey: ByteArray): ByteArray =
        Mac.getInstance("HmacSHA256").run {
            init(SecretKeySpec(code.toByteArray(Charsets.US_ASCII), "HmacSHA256"))
            doFinal(IdentityProtocol.pairMessage(origin.value, nonce, publicKey))
        }

    private fun response(
        key: KeyPair = server,
        signature: ByteArray = sign(key.private, origin.value, nonce),
        pairProof: ByteArray? = proof(code, key.public.encoded),
    ) = IdentityResponse(
        app = "kuchiyose",
        protocol = 1,
        origin = origin.value,
        publicKey = IdentityVerifier.encode(key.public.encoded),
        signature = IdentityVerifier.encode(signature),
        pairProof = pairProof?.let { IdentityVerifier.encode(it) },
    )

    @Test
    fun acceptsAValidResponse() {
        val good = response()
        assertArrayEquals(der, IdentityVerifier.verifyPairing(origin, nonce, code, good))
        assertTrue(IdentityVerifier.verifyRegistered(origin, nonce, der, good.copy(pairProof = null)))
    }

    @Test
    fun rejectsAWrongCode() {
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, "0123456789ABCDEFGHJM", response()))
    }

    @Test
    fun rejectsAMissingOrMalformedPairProof() {
        val good = response()
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(pairProof = null)))
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(pairProof = good.pairProof + "=")))
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, response(pairProof = proof(code, der).copyOf(31))))
    }

    @Test
    fun rejectsAProofOverAnotherKey() {
        // 登録の証明は、応答の公開鍵(DER)にかかっている。別の鍵の DER にかけた証明は通らない。
        val other = keyPair("secp256r1")
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, response(pairProof = proof(code, other.public.encoded))))
    }

    @Test
    fun rejectsAnotherOriginOrNonce() {
        val other = Origin.parse("https://evil.example.com")
        val good = response()
        // 応答のオリジンを書き換えても、署名が合わない。
        assertNull(IdentityVerifier.verifyPairing(other, nonce, code, good.copy(origin = other.value)))
        // 応答のオリジンが入れたものと違う。
        assertNull(IdentityVerifier.verifyPairing(other, nonce, code, good))
        val otherNonce = nonce.copyOf().also { it[0] = (it[0].toInt() xor 1).toByte() }
        assertNull(IdentityVerifier.verifyPairing(origin, otherNonce, code, good))
    }

    @Test
    fun rejectsATamperedOrForeignSignature() {
        val sig = sign(server.private, origin.value, nonce)
        val bad = sig.copyOf().also { it[it.size - 1] = (it[it.size - 1].toInt() xor 1).toByte() }
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, response(signature = bad)))
        // 別の鍵の署名。
        val other = keyPair("secp256r1")
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, response(signature = sign(other.private, origin.value, nonce))))
    }

    @Test
    fun rejectsAnotherAppOrProtocol() {
        val good = response()
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(app = "other")))
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(protocol = 2)))
    }

    @Test
    fun rejectsKeysThatAreNotP256() {
        // 別の曲線の EC の鍵。
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, response(key = keyPair("secp384r1"))))
        // EC でない鍵。
        val rsa = KeyPairGenerator.getInstance("RSA").apply { initialize(2048) }.generateKeyPair()
        assertNull(IdentityVerifier.p256PublicKey(rsa.public.encoded))
        assertNotNull(IdentityVerifier.p256PublicKey(der))
    }

    @Test
    fun rejectsNonCanonicalOrOversizedValues() {
        val good = response()
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(publicKey = good.publicKey + "=")))
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(publicKey = "not base64!")))
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(publicKey = "")))
        // DER の後ろにごみを付けた公開鍵。
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(publicKey = IdentityVerifier.encode(der + 0.toByte()))))
        // 長すぎる署名。
        assertNull(IdentityVerifier.verifyPairing(origin, nonce, code, good.copy(signature = IdentityVerifier.encode(ByteArray(200)))))
    }

    @Test
    fun registeredCheckRejectsAChangedKey() {
        val other = keyPair("secp256r1")
        assertFalse(IdentityVerifier.verifyRegistered(origin, nonce, der, response(key = other)))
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

package app.kuchiyose.identity

import java.security.KeyFactory
import java.security.MessageDigest
import java.security.NoSuchAlgorithmException
import java.security.PublicKey
import java.security.SecureRandom
import java.security.Signature
import java.security.spec.X509EncodedKeySpec
import java.util.Base64
import javax.crypto.Mac
import javax.crypto.spec.SecretKeySpec

/** GET /.well-known/kuchiyose/identity の応答。バイナリの値は base64url(パディングなし)のまま持つ。 */
data class IdentityResponse(
    val app: String,
    val protocol: Int,
    val origin: String,
    val publicKey: String,
    val signature: String,
    val pairProof: String?,
)

/**
 * サーバーの応答を確かめる。
 *
 * - 登録のとき([verifyPairing]): 署名を応答の公開鍵で確かめ、登録の証明(HMAC-SHA256)を登録コードで確かめる。
 *   登録コードはサーバーへ送らない。偽のサーバーはコードを知らないので、正しい証明を作れない。
 * - 登録した後([verifyRegistered]): 署名を、保存した公開鍵で確かめる。
 */
object IdentityVerifier {
    const val APP_NAME = "kuchiyose"
    const val PROTOCOL_VERSION = 1
    const val NONCE_BYTES = 32
    private const val PUBLIC_KEY_BYTES = 32
    private const val SIGNATURE_BYTES = 64
    private const val PAIR_PROOF_BYTES = 32

    // Ed25519 の公開鍵の X.509 SubjectPublicKeyInfo の頭(RFC 8410)。この後に生の 32 バイトが続く。
    private val ED25519_SPKI_PREFIX = byteArrayOf(
        0x30, 0x2a, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x03, 0x21, 0x00,
    )

    private val random = SecureRandom()

    /** 新しいナンス。問い合わせのたびに作る。 */
    fun newNonce(): ByteArray = ByteArray(NONCE_BYTES).also { random.nextBytes(it) }

    /** base64url(パディングなし)にする。 */
    fun encode(b: ByteArray): String = Base64.getUrlEncoder().withoutPadding().encodeToString(b)

    /**
     * 登録のときの確かめ。合っていれば、保存するサーバーの公開鍵(生の 32 バイト)を返す。合わなければ null。
     * [code] は [PairingCode.normalize] でそろえたもの。
     */
    fun verifyPairing(origin: Origin, nonce: ByteArray, code: String, r: IdentityResponse): ByteArray? {
        val publicKey = checkSigned(origin, nonce, r) ?: return null
        val proof = r.pairProof?.let { decode(it, PAIR_PROOF_BYTES) } ?: return null
        val mac = Mac.getInstance("HmacSHA256")
        mac.init(SecretKeySpec(code.toByteArray(Charsets.US_ASCII), "HmacSHA256"))
        val want = mac.doFinal(IdentityProtocol.pairMessage(origin.value, nonce, publicKey))
        return if (MessageDigest.isEqual(want, proof)) publicKey else null
    }

    /** 登録した後の確かめ。応答の公開鍵が保存したものと同じで、署名がその鍵で確かめられれば true。 */
    fun verifyRegistered(origin: Origin, nonce: ByteArray, savedPublicKey: ByteArray, r: IdentityResponse): Boolean {
        val publicKey = checkSigned(origin, nonce, r) ?: return false
        return MessageDigest.isEqual(publicKey, savedPublicKey)
    }

    /** 名前・版・オリジンが合い、署名が応答の公開鍵で確かめられれば、その公開鍵を返す。 */
    private fun checkSigned(origin: Origin, nonce: ByteArray, r: IdentityResponse): ByteArray? {
        if (r.app != APP_NAME || r.protocol != PROTOCOL_VERSION || r.origin != origin.value) return null
        val publicKey = decode(r.publicKey, PUBLIC_KEY_BYTES) ?: return null
        val signature = decode(r.signature, SIGNATURE_BYTES) ?: return null
        val message = IdentityProtocol.identityMessage(origin.value, nonce)
        return if (verifyEd25519(publicKey, message, signature)) publicKey else null
    }

    internal fun verifyEd25519(
        publicKey: ByteArray,
        message: ByteArray,
        signature: ByteArray,
        useKeyFactory: Boolean = true,
    ): Boolean = try {
        Signature.getInstance("Ed25519").run {
            initVerify(ed25519PublicKey(publicKey, useKeyFactory))
            update(message)
            verify(signature)
        }
    } catch (e: java.security.GeneralSecurityException) {
        false
    }

    /**
     * 生の 32 バイトから Ed25519 の公開鍵を作る。
     * Android の Signature は API 33 から Ed25519 を持つが、KeyFactory の対応表には Ed25519 がない。
     * KeyFactory で作れないときは、X.509(SubjectPublicKeyInfo)の形をそのまま持つ鍵として渡す。
     */
    private fun ed25519PublicKey(raw: ByteArray, useKeyFactory: Boolean): PublicKey {
        val encoded = ED25519_SPKI_PREFIX + raw
        if (useKeyFactory) {
            try {
                return KeyFactory.getInstance("Ed25519").generatePublic(X509EncodedKeySpec(encoded))
            } catch (e: NoSuchAlgorithmException) {
                // 下の形で渡す。
            }
        }
        return EncodedPublicKey(encoded)
    }

    private class EncodedPublicKey(private val encoded: ByteArray) : PublicKey {
        override fun getAlgorithm(): String = "Ed25519"
        override fun getFormat(): String = "X.509"
        override fun getEncoded(): ByteArray = encoded.copyOf()
    }

    /** base64url(パディングなし)を戻す。正しい形でない・長さが違うときは null(同じバイト列を別の文字列で書けないように)。 */
    private fun decode(s: String, size: Int): ByteArray? {
        val b = try {
            Base64.getUrlDecoder().decode(s)
        } catch (e: IllegalArgumentException) {
            return null
        }
        return if (b.size == size && encode(b) == s) b else null
    }
}

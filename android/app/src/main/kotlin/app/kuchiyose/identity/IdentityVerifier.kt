package app.kuchiyose.identity

import java.math.BigInteger
import java.security.GeneralSecurityException
import java.security.KeyFactory
import java.security.MessageDigest
import java.security.SecureRandom
import java.security.Signature
import java.security.interfaces.ECPublicKey
import java.security.spec.ECFieldFp
import java.security.spec.ECParameterSpec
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
 * - サーバーの鍵は ECDSA P-256。公開鍵は X.509 SubjectPublicKeyInfo の DER、署名は SHA256withECDSA(ASN.1 DER)。
 * - 登録のとき([verifyPairing]): 署名を応答の公開鍵で確かめ、登録の証明(HMAC-SHA256)を登録コードで確かめる。
 *   登録コードはサーバーへ送らない。偽のサーバーはコードを知らないので、正しい証明を作れない。
 * - 登録した後([verifyRegistered]): 応答の公開鍵が保存したものと同じで、署名がその鍵で確かめられること。
 */
object IdentityVerifier {
    const val APP_NAME = "kuchiyose"
    const val PROTOCOL_VERSION = 1
    const val NONCE_BYTES = 32

    // P-256 の公開鍵の DER は 91 バイト。署名の DER は長さが決まっていないが、P-256 では 72 バイトまで。
    // 大きすぎるものは読まずに断る。
    private const val MAX_PUBLIC_KEY_BYTES = 128
    private const val MAX_SIGNATURE_BYTES = 80
    private const val PAIR_PROOF_BYTES = 32

    private val random = SecureRandom()

    /** 新しいナンス。問い合わせのたびに作る。 */
    fun newNonce(): ByteArray = ByteArray(NONCE_BYTES).also { random.nextBytes(it) }

    /** base64url(パディングなし)にする。 */
    fun encode(b: ByteArray): String = Base64.getUrlEncoder().withoutPadding().encodeToString(b)

    /**
     * サーバーの鍵の指紋。Web の設定画面に出るものと同じ形("SHA256:" + 公開鍵の DER の SHA-256 の base64、パディングなし)。
     * 登録し直すときに鍵が替わったかを見せるのに使う。
     */
    fun fingerprint(publicKeyDer: ByteArray): String =
        "SHA256:" + Base64.getEncoder().withoutPadding().encodeToString(MessageDigest.getInstance("SHA-256").digest(publicKeyDer))

    /**
     * 登録のときの確かめ。合っていれば、保存するサーバーの公開鍵(DER)を返す。合わなければ null。
     * [code] は [PairingCode.normalize] でそろえたもの。
     */
    fun verifyPairing(origin: Origin, nonce: ByteArray, code: String, r: IdentityResponse): ByteArray? {
        val publicKey = checkSigned(origin, nonce, r) ?: return null
        val proof = r.pairProof?.let { decode(it, PAIR_PROOF_BYTES) } ?: return null
        if (proof.size != PAIR_PROOF_BYTES) return null
        val mac = Mac.getInstance("HmacSHA256")
        mac.init(SecretKeySpec(code.toByteArray(Charsets.US_ASCII), "HmacSHA256"))
        val want = mac.doFinal(IdentityProtocol.pairMessage(origin.value, nonce, publicKey))
        return if (MessageDigest.isEqual(want, proof)) publicKey else null
    }

    /** 登録した後の確かめ。[savedPublicKey] は登録のときに保存した DER。 */
    fun verifyRegistered(origin: Origin, nonce: ByteArray, savedPublicKey: ByteArray, r: IdentityResponse): Boolean {
        val publicKey = checkSigned(origin, nonce, r) ?: return false
        return MessageDigest.isEqual(publicKey, savedPublicKey)
    }

    /** 名前・版・オリジンが合い、署名が応答の公開鍵で確かめられれば、その公開鍵(DER)を返す。 */
    private fun checkSigned(origin: Origin, nonce: ByteArray, r: IdentityResponse): ByteArray? {
        if (r.app != APP_NAME || r.protocol != PROTOCOL_VERSION || r.origin != origin.value) return null
        val der = decode(r.publicKey, MAX_PUBLIC_KEY_BYTES) ?: return null
        val key = p256PublicKey(der) ?: return null
        val signature = decode(r.signature, MAX_SIGNATURE_BYTES) ?: return null
        val message = IdentityProtocol.identityMessage(origin.value, nonce)
        val ok = try {
            Signature.getInstance("SHA256withECDSA").run {
                initVerify(key)
                update(message)
                verify(signature)
            }
        } catch (e: GeneralSecurityException) {
            false
        }
        return if (ok) der else null
    }

    /**
     * DER の公開鍵を読み、P-256(secp256r1)の鍵であることを確かめる。
     * 読み直して同じ DER になるもの(名前付きの曲線・圧縮しない点)だけを受け付ける。
     */
    internal fun p256PublicKey(der: ByteArray): ECPublicKey? {
        val key = try {
            KeyFactory.getInstance("EC").generatePublic(X509EncodedKeySpec(der))
        } catch (e: GeneralSecurityException) {
            return null
        }
        if (key !is ECPublicKey || !isP256(key.params)) return null
        return if (MessageDigest.isEqual(key.encoded, der)) key else null
    }

    // P-256 の定数(SEC 2 の secp256r1)。
    private val P256_P = BigInteger("ffffffff00000001000000000000000000000000ffffffffffffffffffffffff", 16)
    private val P256_A = BigInteger("ffffffff00000001000000000000000000000000fffffffffffffffffffffffc", 16)
    private val P256_B = BigInteger("5ac635d8aa3a93e7b3ebbd55769886bc651d06b0cc53b0f63bce3c3e27d2604b", 16)
    private val P256_GX = BigInteger("6b17d1f2e12c4247f8bce6e563a440f277037d812deb33a0f4a13945d898c296", 16)
    private val P256_GY = BigInteger("4fe342e2fe1a7f9b8ee7eb4a7c0f9e162bce33576b315ececbb6406837bf51f5", 16)
    private val P256_N = BigInteger("ffffffff00000000ffffffffffffffffbce6faada7179e84f3b9cac2fc632551", 16)

    private fun isP256(params: ECParameterSpec): Boolean {
        val field = params.curve.field as? ECFieldFp ?: return false
        return field.p == P256_P &&
            params.curve.a == P256_A &&
            params.curve.b == P256_B &&
            params.generator.affineX == P256_GX &&
            params.generator.affineY == P256_GY &&
            params.order == P256_N &&
            params.cofactor == 1
    }

    /**
     * base64url(パディングなし)を戻す。正しい形でない・[maxSize] より長いときは null
     * (同じバイト列を別の文字列で書けないように、書き直して同じ文字列になるものだけ)。
     */
    private fun decode(s: String, maxSize: Int): ByteArray? {
        if (s.length > (maxSize * 4 + 2) / 3) return null
        val b = try {
            Base64.getUrlDecoder().decode(s)
        } catch (e: IllegalArgumentException) {
            return null
        }
        return if (b.isNotEmpty() && b.size <= maxSize && encode(b) == s) b else null
    }
}

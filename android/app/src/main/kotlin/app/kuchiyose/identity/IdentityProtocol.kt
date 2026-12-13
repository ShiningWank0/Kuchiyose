package app.kuchiyose.identity

import java.nio.ByteBuffer

/**
 * サーバーを確かめる仕組みで、署名と登録の証明にかけるバイト列を作る。
 *
 * 形はサーバーの internal/identity/protocol.go と同じ。各部の前に、その部分のバイト数を
 * 4 バイトの符号なし整数(ビッグエンディアン)で置く。
 *
 *     field(x)  = uint32_be(len(x)) || x
 *     identity  = field("kuchiyose-identity-v1") || field(origin) || field(nonce)
 *     pair      = field("kuchiyose-pair-v1") || field(origin) || field(nonce) || field(public_key)
 */
object IdentityProtocol {
    const val PURPOSE_IDENTITY = "kuchiyose-identity-v1"
    const val PURPOSE_PAIR = "kuchiyose-pair-v1"

    /** サーバーの署名にかける中身。origin は正規化した ASCII の文字列、nonce は戻したバイト列。 */
    fun identityMessage(origin: String, nonce: ByteArray): ByteArray =
        fields(PURPOSE_IDENTITY.ascii(), origin.ascii(), nonce)

    /** 登録の証明にかける中身。publicKey はサーバーの公開鍵(X.509 SubjectPublicKeyInfo の DER)。 */
    fun pairMessage(origin: String, nonce: ByteArray, publicKey: ByteArray): ByteArray =
        fields(PURPOSE_PAIR.ascii(), origin.ascii(), nonce, publicKey)

    private fun fields(vararg parts: ByteArray): ByteArray {
        val buf = ByteBuffer.allocate(parts.sumOf { Int.SIZE_BYTES + it.size })
        for (part in parts) {
            buf.putInt(part.size) // ByteBuffer の既定はビッグエンディアン。
            buf.put(part)
        }
        return buf.array()
    }

    private fun String.ascii(): ByteArray {
        require(all { it.code < 0x80 }) { "not ASCII" }
        return toByteArray(Charsets.US_ASCII)
    }
}

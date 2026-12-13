package app.kuchiyose.identity

import org.json.JSONException
import org.json.JSONObject
import java.io.IOException
import java.net.URL
import javax.net.ssl.HttpsURLConnection
import javax.net.ssl.SSLException

/**
 * サーバーに確かめの応答をもらう(GET /.well-known/kuchiyose/identity?nonce=…)。
 * 画面の外の処理から呼ぶ(通信の間は戻らない)。
 *
 * - https だけ。証明書は Android の標準の確かめ方で確かめる(ユーザーが足した証明書は信じない)。
 * - 転送(3xx)には従わない。別の所へ送られても、そこを確かめの相手にしないため。
 * - Cookie などは付けない。
 */
class IdentityClient(private val timeoutMillis: Int = 15_000) {
    sealed interface Result {
        data class Ok(val response: IdentityResponse) : Result

        /** 200 以外の答え。 */
        data class Status(val code: Int) : Result

        /** 応答の形が違う(JSON でない・項目が足りない・大きすぎる)。 */
        data object Malformed : Result

        /** つながらなかった。[tls] は証明書などの TLS の失敗か。 */
        data class Failed(val tls: Boolean) : Result
    }

    fun fetch(origin: Origin, nonce: ByteArray): Result {
        val url = URL(origin.value + PATH + "?nonce=" + IdentityVerifier.encode(nonce))
        val conn = url.openConnection() as HttpsURLConnection
        return try {
            conn.instanceFollowRedirects = false
            conn.connectTimeout = timeoutMillis
            conn.readTimeout = timeoutMillis
            conn.useCaches = false
            conn.setRequestProperty("Accept", "application/json")
            val code = conn.responseCode
            if (code != HttpsURLConnection.HTTP_OK) return Result.Status(code)
            val body = conn.inputStream.use { input ->
                val out = java.io.ByteArrayOutputStream()
                val buf = ByteArray(4096)
                while (true) {
                    val n = input.read(buf)
                    if (n < 0) break
                    out.write(buf, 0, n)
                    if (out.size() > MAX_BODY_BYTES) return Result.Malformed
                }
                out.toString(Charsets.UTF_8.name())
            }
            parse(body)?.let { Result.Ok(it) } ?: Result.Malformed
        } catch (e: SSLException) {
            Result.Failed(tls = true)
        } catch (e: IOException) {
            Result.Failed(tls = false)
        } finally {
            conn.disconnect()
        }
    }

    private fun parse(body: String): IdentityResponse? = try {
        val o = JSONObject(body)
        IdentityResponse(
            app = o.getString("app"),
            protocol = o.getInt("protocol"),
            origin = o.getString("origin"),
            publicKey = o.getString("public_key"),
            signature = o.getString("signature"),
            pairProof = if (o.has("pair_proof") && !o.isNull("pair_proof")) o.getString("pair_proof") else null,
        )
    } catch (e: JSONException) {
        null
    }

    private companion object {
        const val PATH = "/.well-known/kuchiyose/identity"

        // 応答は数百バイト。これより大きいものは読まない。
        const val MAX_BODY_BYTES = 16 * 1024
    }
}

package app.kuchiyose.api

import app.kuchiyose.identity.Origin
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.net.URL
import javax.net.ssl.HttpsURLConnection
import javax.net.ssl.SSLException

/**
 * 連携したサーバーの API を呼ぶ。画面の外の処理から呼ぶ(通信の間は戻らない)。
 *
 * - 送る先は連携したオリジンだけ。URL はオリジンと「/」で始まるパスから作り、ほかの所へは送らない。
 * - 転送(3xx)には従わない。ログインが切れて認証の画面へ送られたときも、そのまま 3xx として返す。
 * - Cookie はログインの WebView のもの([cookieFor] で、連携したオリジンの URL について取る)を付ける。
 */
class ApiClient(
    private val origin: Origin,
    private val cookieFor: (String) -> String?,
    private val timeoutMillis: Int = 15_000,
) {
    sealed interface Result {
        /** 答えが来た。[body] は 2xx のときだけ読む(それ以外は空)。[etag] は答えの ETag の見出し(無ければ null)。 */
        data class Response(val code: Int, val contentType: String?, val body: String, val etag: String? = null) : Result

        /** [getBytes] の答え。[body] は 2xx のときだけ読む(それ以外は空)。 */
        class Bytes(val code: Int, val contentType: String?, val body: ByteArray, val etag: String? = null) : Result

        /** 本文が [maxBodyBytes] を超えた。 */
        data object TooLarge : Result

        /** つながらなかった。[tls] は証明書などの TLS の失敗か。 */
        data class Failed(val tls: Boolean) : Result
    }

    fun get(path: String, maxBodyBytes: Int = DEFAULT_MAX_BODY_BYTES): Result = text(request("GET", path, maxBodyBytes))

    /** 前の答えの ETag([ifNoneMatch])を If-None-Match に付ける GET。変わっていなければ 304 が返る。 */
    fun get(path: String, maxBodyBytes: Int, ifNoneMatch: String?): Result =
        text(request("GET", path, maxBodyBytes, ifNoneMatch = ifNoneMatch))

    /** 本文のない POST。 */
    fun post(path: String, maxBodyBytes: Int = DEFAULT_MAX_BODY_BYTES): Result = text(request("POST", path, maxBodyBytes))

    /** 本文のある POST([contentType] の [body])。 */
    fun post(path: String, contentType: String, body: ByteArray, maxBodyBytes: Int = DEFAULT_MAX_BODY_BYTES): Result =
        text(request("POST", path, maxBodyBytes, contentType, body))

    /** 本文をそのまま読む GET(表紙の画像など)。[accept] は Accept の見出しに送る。 */
    fun getBytes(path: String, maxBodyBytes: Int, accept: String): Result = request("GET", path, maxBodyBytes, accept = accept)

    private fun text(r: Result): Result =
        if (r is Result.Bytes) Result.Response(r.code, r.contentType, r.body.toString(Charsets.UTF_8), r.etag) else r

    private fun request(
        method: String,
        path: String,
        maxBodyBytes: Int,
        contentType: String? = null,
        body: ByteArray = ByteArray(0),
        accept: String = JSON,
        ifNoneMatch: String? = null,
    ): Result {
        val url = URL(urlFor(origin, path))
        val conn = url.openConnection() as HttpsURLConnection
        return try {
            conn.requestMethod = method
            conn.instanceFollowRedirects = false
            conn.connectTimeout = timeoutMillis
            conn.readTimeout = timeoutMillis
            conn.useCaches = false
            conn.setRequestProperty("Accept", accept)
            ifNoneMatch?.let { conn.setRequestProperty("If-None-Match", it) }
            cookieFor(origin.value + "/")?.takeIf { it.isNotEmpty() }?.let { conn.setRequestProperty("Cookie", it) }
            if (method == "POST") {
                conn.doOutput = true
                contentType?.let { conn.setRequestProperty("Content-Type", it) }
                conn.setFixedLengthStreamingMode(body.size)
                conn.outputStream.use { it.write(body) }
            }
            val code = conn.responseCode
            val etag = conn.getHeaderField("ETag")
            if (code !in 200..299) return Result.Bytes(code, conn.contentType, ByteArray(0), etag)
            val out = ByteArrayOutputStream()
            conn.inputStream.use { input ->
                val buf = ByteArray(8192)
                while (true) {
                    val n = input.read(buf)
                    if (n < 0) break
                    out.write(buf, 0, n)
                    if (out.size() > maxBodyBytes) return Result.TooLarge
                }
            }
            Result.Bytes(code, conn.contentType, out.toByteArray(), etag)
        } catch (e: SSLException) {
            Result.Failed(tls = true)
        } catch (e: IOException) {
            Result.Failed(tls = false)
        } finally {
            conn.disconnect()
        }
    }

    companion object {
        const val DEFAULT_MAX_BODY_BYTES = 64 * 1024
        private const val JSON = "application/json"

        /**
         * 連携したオリジンと、「/」で始まるパスから URL を作る。
         * 「//」で始まるもの(別のホストを指す形)、「\」や空白・制御文字を含むものは断る。
         */
        fun urlFor(origin: Origin, path: String): String {
            require(path.startsWith("/") && !path.startsWith("//")) { "path must start with a single /" }
            require(path.none { it == '\\' || it.code <= 0x20 || it.code == 0x7f }) { "path has a bad character" }
            return origin.value + path
        }
    }
}

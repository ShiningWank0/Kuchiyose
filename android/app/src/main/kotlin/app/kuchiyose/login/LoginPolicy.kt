package app.kuchiyose.login

import app.kuchiyose.identity.Origin
import java.net.URI
import java.net.URISyntaxException
import java.util.Locale

/** ログインの WebView で、どこへ進んでよいかと、どこが連携したオリジンかを決める。 */
object LoginPolicy {
    /**
     * WebView の中で開いてよいか。https だけ(認証プロキシと IdP の画面は別のホストのことがあるので、ホストは問わない)。
     * http・file・content・intent・javascript などは開かない。
     */
    fun mayOpen(url: String): Boolean {
        val uri = parse(url) ?: return false
        return uri.scheme?.lowercase(Locale.ROOT) == "https" && !uri.host.isNullOrEmpty() && uri.rawUserInfo == null
    }

    /** [url] が連携したオリジン(スキーム・ホスト・ポートが完全に一致)のページか。 */
    fun isOrigin(url: String, origin: Origin): Boolean {
        val uri = parse(url) ?: return false
        if (uri.scheme?.lowercase(Locale.ROOT) != "https" || uri.rawUserInfo != null) return false
        val host = uri.host?.lowercase(Locale.ROOT)?.removeSuffix(".") ?: return false
        val port = if (uri.port == -1 || uri.port == 443) "" else ":${uri.port}"
        return "https://$host$port" == origin.value
    }

    /** 画面に出すホスト名(ASCII の形のまま)。読めなければ空。 */
    fun hostOf(url: String): String = parse(url)?.host ?: ""

    private fun parse(url: String): URI? = try {
        URI(url)
    } catch (e: URISyntaxException) {
        null
    }
}

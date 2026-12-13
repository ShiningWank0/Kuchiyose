package app.kuchiyose.identity

import java.net.IDN

/**
 * 入れたアドレスを、確かめの署名にかける形(オリジン)にそろえる。
 *
 * 決まりはサーバーの internal/identity/origin.go の NormalizeOrigin と同じ。違いは 1 つだけで、
 * APK は国際化ドメイン名を元の文字のままでも受け付け、Punycode("xn--" の形)に直す。
 * Punycode の形と元の文字の両方を出して確かめてもらうために、[Origin.displayHost] を持つ。
 */
data class Origin(
    /** 署名にかける形。例: "https://kuchiyose.example.com"、"https://xn--r8jz45g.example.com:8443"。 */
    val value: String,
    /** ホスト名を元の文字に戻したもの。国際化ドメイン名でなければ、Punycode の形のホスト名と同じ。 */
    val displayHost: String,
) {
    /** ホスト名に Punycode のラベルがあるか。あれば、登録の前に両方の形を出して確かめてもらう。 */
    val isInternationalized: Boolean
        get() = host.split('.').any { it.startsWith("xn--") }

    /** Punycode の形のホスト名(ポートを除く)。 */
    val host: String
        get() = value.removePrefix(SCHEME).substringBefore(':')

    companion object {
        private const val SCHEME = "https://"

        /** 入れたアドレスを確かめてそろえる。決まりに合わなければ [OriginException]。 */
        fun parse(input: String): Origin {
            var s = input.trim()
            if (s.isEmpty()) throw OriginException(OriginException.Reason.EMPTY)
            if (s.length >= SCHEME.length && s.regionMatches(0, SCHEME, 0, SCHEME.length, ignoreCase = true)) {
                s = s.substring(SCHEME.length)
            } else if (s.contains("://")) {
                throw OriginException(OriginException.Reason.NOT_HTTPS)
            }
            s = s.removeSuffix("/")
            for (c in s) {
                if (c.code <= 0x20 || c in "/?#@\\[]") throw OriginException(OriginException.Reason.NOT_HOST_ONLY)
            }

            var host = s
            var port = ""
            val i = s.lastIndexOf(':')
            if (i >= 0) {
                host = s.substring(0, i)
                port = s.substring(i + 1)
                checkPort(port)
                if (port == "443") port = ""
            }
            host = host.removeSuffix(".")
            if (host.any { it.code > 0x7e }) {
                host = try {
                    IDN.toASCII(host, IDN.USE_STD3_ASCII_RULES)
                } catch (e: IllegalArgumentException) {
                    throw OriginException(OriginException.Reason.BAD_HOST)
                }
                host = host.removeSuffix(".")
            }
            host = host.lowercase()
            checkHost(host)

            val display = try {
                IDN.toUnicode(host, IDN.USE_STD3_ASCII_RULES)
            } catch (e: IllegalArgumentException) {
                throw OriginException(OriginException.Reason.BAD_HOST)
            }
            val value = if (port.isEmpty()) SCHEME + host else "$SCHEME$host:$port"
            return Origin(value, display)
        }

        private fun checkPort(port: String) {
            val ok = port.isNotEmpty() && port.length <= 5 && port[0] != '0' &&
                port.all { it in '0'..'9' } && port.toInt() in 1..65535
            if (!ok) throw OriginException(OriginException.Reason.BAD_PORT)
        }

        private fun checkHost(host: String) {
            if (host.isEmpty() || host.length > 253) throw OriginException(OriginException.Reason.BAD_HOST)
            for (label in host.split('.')) {
                val ok = label.isNotEmpty() && label.length <= 63 &&
                    label.first() != '-' && label.last() != '-' &&
                    label.all { it in 'a'..'z' || it in '0'..'9' || it == '-' }
                if (!ok) throw OriginException(OriginException.Reason.BAD_HOST)
            }
        }
    }
}

/** アドレスが決まりに合わないとき。[reason] で画面の文言を選ぶ。 */
class OriginException(val reason: Reason) : IllegalArgumentException(reason.name) {
    enum class Reason { EMPTY, NOT_HTTPS, NOT_HOST_ONLY, BAD_PORT, BAD_HOST }
}

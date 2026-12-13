package app.kuchiyose.outbox

/**
 * 送る操作の JSON を組み立てる小さな書き手(RFC 8259)。
 * 端末の org.json は端末なしの単体テストで動かないので、送る本文はこれで作り、テストで確かめる。
 */
class JsonText {
    private val out = StringBuilder("{")
    private var first = true

    fun string(key: String, value: String) = apply { name(key); quote(out, value) }

    fun number(key: String, value: Long) = apply { name(key); out.append(value) }

    fun bool(key: String, value: Boolean) = apply { name(key); out.append(value) }

    /** 組み立て済みの JSON(オブジェクトや並び)をそのまま入れる。 */
    fun raw(key: String, json: String) = apply { name(key); out.append(json) }

    fun strings(key: String, values: List<String>) = apply {
        name(key)
        out.append('[')
        values.forEachIndexed { i, v ->
            if (i > 0) out.append(',')
            quote(out, v)
        }
        out.append(']')
    }

    fun build(): String = out.toString() + "}"

    private fun name(key: String) {
        if (!first) out.append(',')
        first = false
        quote(out, key)
        out.append(':')
    }

    companion object {
        /** 文字列を JSON の文字列にする。制御文字・「"」・「\」は逃がす。 */
        fun quote(out: StringBuilder, s: String) {
            out.append('"')
            for (c in s) {
                when {
                    c == '"' -> out.append("\\\"")
                    c == '\\' -> out.append("\\\\")
                    c == '\n' -> out.append("\\n")
                    c == '\r' -> out.append("\\r")
                    c == '\t' -> out.append("\\t")
                    c.code < 0x20 || c == ' ' || c == ' ' -> out.append("\\u%04x".format(c.code))
                    else -> out.append(c)
                }
            }
            out.append('"')
        }
    }
}

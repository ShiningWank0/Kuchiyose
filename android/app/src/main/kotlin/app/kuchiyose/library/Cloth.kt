package app.kuchiyose.library

/**
 * 布装の表紙の色(DESIGN.md の「布装の表紙」)。本の ID で決まり、同じ本はいつも同じ色。
 * サーバーの clothOf(internal/server/ui.go)と同じく、ID の UTF-8 の FNV-1a(32 ビット)を 5 で割った余りで選ぶ。
 */
enum class Cloth {
    AI, SHU, CHA, MOE, KIN;

    companion object {
        fun of(id: String): Cloth {
            var h = 2166136261u
            for (b in id.toByteArray(Charsets.UTF_8)) {
                h = h xor (b.toUInt() and 0xFFu)
                h *= 16777619u
            }
            return entries[(h % entries.size.toUInt()).toInt()]
        }
    }
}

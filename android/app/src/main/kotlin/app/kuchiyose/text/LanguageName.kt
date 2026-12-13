package app.kuchiyose.text

import java.util.Locale

/** 言語の符号を言語の名前にする(サーバーの internal/server/ui.go の languageName と同じ表・同じ決まり)。 */
object LanguageName {
    private val NAMES = mapOf(
        "ja" to "日本語", "jpn" to "日本語",
        "en" to "英語", "eng" to "英語",
        "zh" to "中国語", "zho" to "中国語", "chi" to "中国語",
        "ko" to "韓国語", "kor" to "韓国語",
        "fr" to "フランス語", "fra" to "フランス語", "fre" to "フランス語",
        "de" to "ドイツ語", "deu" to "ドイツ語", "ger" to "ドイツ語",
        "es" to "スペイン語", "spa" to "スペイン語",
        "it" to "イタリア語", "ita" to "イタリア語",
        "pt" to "ポルトガル語", "por" to "ポルトガル語",
        "ru" to "ロシア語", "rus" to "ロシア語",
        "nl" to "オランダ語", "nld" to "オランダ語", "dut" to "オランダ語",
        "la" to "ラテン語", "lat" to "ラテン語",
        "ar" to "アラビア語", "ara" to "アラビア語",
        "th" to "タイ語", "tha" to "タイ語",
        "vi" to "ベトナム語", "vie" to "ベトナム語",
        "id" to "インドネシア語", "ind" to "インドネシア語",
        "mul" to "多言語", "zxx" to "言語なし",
    )

    /** 「ja」「jpn」「ja-JP」は「日本語」。表に無い符号は、前後の空白を除いてそのまま返す。 */
    fun of(code: String): String {
        val c = code.trim()
        val l = c.lowercase(Locale.ROOT)
        NAMES[l]?.let { return it }
        val i = l.indexOf('-')
        if (i > 0) NAMES[l.substring(0, i)]?.let { return it }
        return c
    }
}

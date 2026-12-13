package app.kuchiyose.text

import org.junit.Assert.assertEquals
import org.junit.Test

class LanguageNameTest {
    @Test
    fun namesLanguagesLikeTheWebBookPage() {
        // サーバーの TestLanguageNames と同じ組。
        mapOf(
            "ja" to "日本語", "jpn" to "日本語", "ja-JP" to "日本語", " EN " to "英語", "eng" to "英語",
            "zh-Hant" to "中国語", "kor" to "韓国語", "fre" to "フランス語", "xx" to "xx", "" to "",
        ).forEach { (code, name) -> assertEquals(code, name, LanguageName.of(code)) }
    }

    @Test
    fun keepsUnknownCodesWithoutTheSpaces() {
        assertEquals("tlh", LanguageName.of(" tlh "))
        assertEquals("-x", LanguageName.of("-x"))
    }
}

package app.kuchiyose.text

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Test

/** サーバーの internal/normalize/normalize_test.go と同じ例。 */
class NormalizeTest {
    @Test
    fun search() {
        for ((input, want) in listOf(
            "ＯＮＥ　ＰＩＥＣＥ" to "one piece",
            "ﾜﾝﾋﾟｰｽ" to "わんぴーす",
            "ワンピース" to "わんぴーす",
            "わんぴーす" to "わんぴーす",
            "ヴァイオリン" to "ゔぁいおりん",
            "ヶ月" to "ゖ月",
            "いすゞ ヽヾ" to "いすゞ ゝゞ",
            "  進撃の\t巨人  ２ " to "進撃の 巨人 2",
            "Ｈｅｌｌｏ， Ｗｏｒｌｄ！" to "hello, world!",
            "①" to "1",
            "" to "",
        )) {
            assertEquals(input, want, Normalize.search(input))
        }
    }

    @Test
    fun seriesKeyGroupsEditions() {
        for (group in listOf(
            listOf("ONE PIECE", "ＯＮＥ ＰＩＥＣＥ（新装版）", "one piece 愛蔵版", "One-Piece"),
            listOf("よつばと!", "ヨツバト！", "よつばと 特装版"),
            listOf("鋼の錬金術師", "鋼の錬金術師 完全版", "鋼の錬金術師【初回限定版】"),
            listOf("The Lord of the Rings", "the lord of the rings (deluxe edition)"),
            listOf("ワイド版 あずまんが大王", "あずまんが大王"),
        )) {
            val want = Normalize.seriesKey(group[0])
            assertNotEquals("", want)
            for (s in group) assertEquals(s, want, Normalize.seriesKey(s))
        }
        assertEquals("onepiece", Normalize.seriesKey("ＯＮＥ ＰＩＥＣＥ（新装版）"))
        assertEquals("", Normalize.seriesKey("新装版"))
    }

    @Test
    fun volumeNumber() {
        for ((input, want) in listOf(
            "3" to 3, "３" to 3, "１２" to 12, "第3巻" to 3, "第１２巻" to 12, "3巻" to 3,
            "Vol.3" to 3, "vol. 10" to 10, "VOLUME 2" to 2, "No.5" to 5, "#7" to 7, "(4)" to 4, "（４）" to 4,
            " 0 " to 0, "9999" to 9999,
            "上" to null, "下" to null, "外伝" to null, "上巻" to null, "三" to null, "3.5" to null, "1-2" to null,
            "" to null, "1234567" to null, "10000" to null, "100000" to null, "999999999999" to null,
        )) {
            assertEquals(input, want, Normalize.volumeNumber(input))
        }
    }
}

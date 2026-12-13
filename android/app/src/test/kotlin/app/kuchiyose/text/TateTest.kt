package app.kuchiyose.text

import org.junit.Assert.assertEquals
import org.junit.Test

/** サーバーの internal/web/tate_test.go と同じ例。 */
class TateTest {
    private fun r(s: String) = Tate.Run(s, false)
    private fun u(s: String) = Tate.Run(s, true)

    @Test
    fun runs() {
        for ((input, want) in mapOf(
            "" to emptyList<Tate.Run>(),
            "北の森" to listOf(r("北の森")),
            "なりたい! 1" to listOf(r("なりたい"), u("!"), r(" "), u("1")),
            "第12巻" to listOf(r("第"), u("12"), r("巻")),
            "第123巻" to listOf(r("第123巻")),
            "本当に?!" to listOf(r("本当に"), u("?!")),
            "えっ!!!" to listOf(r("えっ"), u("!!"), u("!")),
            "10th anniversary" to listOf(r("10th anniversary")),
            "Vol.2" to listOf(r("Vol.2")),
            "1.5 巻" to listOf(r("1.5 巻")),
            "2巻と3巻" to listOf(u("2"), r("巻と"), u("3"), r("巻")),
            "１２巻" to listOf(r("１２巻")),
        )) {
            assertEquals(input, want, Tate.runs(input))
        }
    }
}

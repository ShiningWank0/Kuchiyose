package app.kuchiyose.library

import org.junit.Assert.assertEquals
import org.junit.Test

class SeriesLatestTest {
    @Test
    fun outcomeOfTheAnswer() {
        assertEquals(SeriesLatest.Outcome.REPLACE, SeriesLatest.outcome(200, jsonOk = true))
        // 変わっていない。
        assertEquals(SeriesLatest.Outcome.KEEP, SeriesLatest.outcome(304, jsonOk = false))
        // 道の無い古いサーバー: 知っている最新の巻は 0。
        assertEquals(SeriesLatest.Outcome.CLEAR, SeriesLatest.outcome(404, jsonOk = false))
        // ログインが切れた(認証の画面の HTML・403)・サーバーの失敗: 置いたものを使い続ける。
        assertEquals(SeriesLatest.Outcome.KEEP, SeriesLatest.outcome(200, jsonOk = false))
        assertEquals(SeriesLatest.Outcome.KEEP, SeriesLatest.outcome(403, jsonOk = false))
        assertEquals(SeriesLatest.Outcome.KEEP, SeriesLatest.outcome(500, jsonOk = false))
    }

    @Test
    fun entriesDropEmptyNamesAndNonPositiveVolumes() {
        assertEquals(
            mapOf("月の船" to 8, "noraがみ" to 12),
            SeriesLatest.entries(listOf("月の船" to 7, "noraがみ" to 12, "" to 3, "x" to 0, "月の船" to 8)),
        )
    }
}

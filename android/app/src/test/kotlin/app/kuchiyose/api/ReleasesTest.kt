package app.kuchiyose.api

import org.junit.Assert.assertEquals
import org.junit.Test
import java.time.ZoneId

class ReleasesTest {
    private fun release(title: String = "", series: String = "", volume: String = "") =
        Releases.Release(1, "", title, series, volume, "", Releases.UNANSWERED, "", "")

    @Test
    fun buildsTheListPath() {
        assertEquals("/api/releases?limit=50&offset=0", Releases.listPath(false, 0))
        assertEquals("/api/releases?limit=50&offset=100&answered=1", Releases.listPath(true, 100))
    }

    @Test
    fun buildsTheAnswerPaths() {
        assertEquals("/api/releases/12/add", Releases.addPath(12))
        assertEquals("/api/releases/12/decline", Releases.declinePath(12))
    }

    @Test
    fun readsTheAnswerStatus() {
        assertEquals(Releases.Answer.DONE, Releases.answer(201, 201))
        assertEquals(Releases.Answer.DONE, Releases.answer(200, 200))
        assertEquals(Releases.Answer.FAILED, Releases.answer(200, 201))
        assertEquals(Releases.Answer.ALREADY_ANSWERED, Releases.answer(409, 201))
        assertEquals(Releases.Answer.GONE, Releases.answer(404, 200))
        assertEquals(Releases.Answer.FAILED, Releases.answer(302, 200))
    }

    @Test
    fun fallsBackToSeriesAndVolumeForTheTitle() {
        assertEquals("夜の本", Releases.title(release(title = "夜の本", series = "夜", volume = "3")))
        assertEquals("夜 3", Releases.title(release(series = "夜", volume = "3")))
        assertEquals("夜", Releases.title(release(series = "夜")))
    }

    @Test
    fun formatsTheAnsweredDateInTheLocalZone() {
        val tokyo = ZoneId.of("Asia/Tokyo")
        assertEquals("2026-12-14", Releases.answeredDate("2026-12-13T16:30:00Z", tokyo))
        assertEquals("2026-12-13", Releases.answeredDate("2026-12-13T16:30:00Z", ZoneId.of("UTC")))
        assertEquals("", Releases.answeredDate("", tokyo))
        assertEquals("", Releases.answeredDate("yesterday", tokyo))
    }

    @Test
    fun showsTheUnansweredCountOnlyWhenThereIsOne() {
        assertEquals(3, Releases.badge(3))
        assertEquals(null, Releases.badge(0))
        assertEquals(null, Releases.badge(null))
    }
}

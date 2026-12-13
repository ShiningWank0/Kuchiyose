package app.kuchiyose.api

import app.kuchiyose.cover.CoverStore
import org.json.JSONException
import org.json.JSONObject
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.format.DateTimeParseException

/**
 * 新刊(§15。GET /api/releases)と、その「購入予定に追加」「見送る」(POST /api/releases/{id}/add・decline)。
 */
object Releases {
    /** 1 回に取る件数(サーバーの決まりの値と同じ)。 */
    const val PAGE = 50

    const val UNANSWERED = "unanswered"
    const val ADDED = "added"
    const val DECLINED = "declined"

    data class Release(
        val id: Long,
        val isbn: String,
        val title: String,
        val series: String,
        val volume: String,
        val releaseDate: String,
        /** unanswered・added・declined。 */
        val answer: String,
        /** 答えた時刻(RFC 3339)。答えていなければ空。 */
        val answeredAt: String,
        /** 購入予定に入れて作った本の ID(消していなければ)。無ければ空。 */
        val bookId: String,
    )

    /** 一覧の 1 ページ。[nextOffset] は続きが無ければ null。 */
    data class Page(val total: Int, val releases: List<Release>, val nextOffset: Int?)

    /** 答えの結果。 */
    enum class Answer { DONE, ALREADY_ANSWERED, GONE, FAILED }

    fun listPath(answered: Boolean, offset: Int): String =
        "/api/releases?limit=$PAGE&offset=$offset" + if (answered) "&answered=1" else ""

    /** 答えていない新刊の数だけを知るための問い合わせ(total を読む。一覧は 1 件だけ)。 */
    const val UNANSWERED_COUNT_PATH = "/api/releases?limit=1"

    /** トップの画面の「新刊」に出す数。数えられない・0 なら null(数字を出さない)。 */
    fun badge(total: Int?): Int? = total?.takeIf { it > 0 }

    fun addPath(id: Long): String = "/api/releases/$id/add"

    fun declinePath(id: Long): String = "/api/releases/$id/decline"

    /** 「購入予定に追加」(201)・「見送る」(200)の答えの状態の番号を読む。 */
    fun answer(code: Int, ok: Int): Answer = when (code) {
        ok -> Answer.DONE
        409 -> Answer.ALREADY_ANSWERED
        404 -> Answer.GONE
        else -> Answer.FAILED
    }

    /** 出す題名。題名が無ければ「シリーズ名 巻」(Web と同じ)。 */
    fun title(r: Release): String =
        r.title.ifEmpty { if (r.volume.isEmpty()) r.series else r.series + " " + r.volume }

    /** 答えた日(その端末の時間帯の YYYY-MM-DD)。読めなければ空。 */
    fun answeredDate(raw: String, zone: ZoneId): String = try {
        if (raw.isEmpty()) "" else OffsetDateTime.parse(raw).atZoneSameInstant(zone).toLocalDate().toString()
    } catch (e: DateTimeParseException) {
        ""
    }

    /** 200 の JSON の本文を読む。形が違えば null(端末の org.json で読む)。 */
    fun parse(body: String): Page? = try {
        val root = JSONObject(body)
        val a = root.getJSONArray("releases")
        Page(
            total = root.optInt("total"),
            releases = (0 until a.length()).mapNotNull { a.optJSONObject(it)?.let(::release) },
            nextOffset = if (root.isNull("next_offset")) null else root.optInt("next_offset", -1).takeIf { it > 0 },
        )
    } catch (e: JSONException) {
        null
    }

    /** 「購入予定に追加」の 201 の本文から、作った本の ID を読む。読めなければ空。 */
    fun addedBookId(body: String): String = try {
        (JSONObject(body).getJSONObject("book").opt("id") as? String)?.takeIf(CoverStore::isId).orEmpty()
    } catch (e: JSONException) {
        ""
    }

    private fun release(o: JSONObject): Release? {
        val id = o.optLong("id", 0).takeIf { it > 0 } ?: return null
        return Release(
            id = id,
            isbn = text(o, "isbn"),
            title = text(o, "title"),
            series = text(o, "series"),
            volume = text(o, "volume"),
            releaseDate = text(o, "release_date"),
            answer = text(o, "answer"),
            answeredAt = text(o, "answered_at"),
            bookId = text(o, "book_id").takeIf(CoverStore::isId).orEmpty(),
        )
    }

    private fun text(o: JSONObject, key: String): String = (o.opt(key) as? String).orEmpty()
}

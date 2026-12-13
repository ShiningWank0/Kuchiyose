package app.kuchiyose.api

import app.kuchiyose.cover.CoverStore
import org.json.JSONException
import org.json.JSONObject

/**
 * 購入予定の本の一覧(GET /api/books?ownership=wanted)。端末内の写しは購入予定の本を持たないので、オンラインのときだけ出す。
 * 並びはサーバーの決まり(Web の一覧と同じ、題名の順)。
 */
object WantedList {
    /** 1 回に取る件数(サーバーの決まりの値と同じ)。 */
    const val PAGE = 50

    /** 一覧の 1 冊(画面に出す項目だけ)。 */
    data class Book(val id: String, val title: String, val series: String, val volume: String, val editionName: String)

    /** 一覧の 1 ページ。[nextOffset] は続きが無ければ null。 */
    data class Page(val total: Int, val books: List<Book>, val nextOffset: Int?)

    fun listPath(offset: Int): String = "/api/books?ownership=wanted&limit=$PAGE&offset=$offset"

    /** 200 の JSON の本文を読む。形が違えば null。ID の形が違う本は外す(端末の org.json で読む)。 */
    fun parse(body: String): Page? = try {
        val root = JSONObject(body)
        val a = root.getJSONArray("books")
        Page(
            total = root.optInt("total"),
            books = (0 until a.length()).mapNotNull { a.optJSONObject(it)?.let(::book) },
            nextOffset = if (root.isNull("next_offset")) null else root.optInt("next_offset", -1).takeIf { it > 0 },
        )
    } catch (e: JSONException) {
        null
    }

    private fun book(o: JSONObject): Book? {
        val id = text(o, "id").takeIf(CoverStore::isId) ?: return null
        return Book(id, text(o, "title"), text(o, "series"), text(o, "volume"), text(o, "edition_name"))
    }

    private fun text(o: JSONObject, key: String): String = (o.opt(key) as? String).orEmpty()
}

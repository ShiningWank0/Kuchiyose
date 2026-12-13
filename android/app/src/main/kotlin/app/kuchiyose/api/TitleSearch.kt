package app.kuchiyose.api

import app.kuchiyose.outbox.JsonText
import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject
import java.net.URLEncoder

/**
 * 書名で探す(§14。GET /api/search)と、結果の 1 冊を購入予定に入れる(POST /api/search/add)。
 * 外の書誌データベースへの問い合わせはサーバーが行い、結果はサーバーが少しの間持っている。入れるときは結果の番号を渡す。
 */
object TitleSearch {
    /** 書名の長さの上限(サーバーと同じ)。 */
    const val MAX_QUERY = 200

    const val ADD_PATH = "/api/search/add"

    /** 結果の 1 冊。[checkLabel] は持っているかの確認の言葉(持っていなければ空)。 */
    data class Hit(
        val index: Int,
        val isbn: String,
        val title: String,
        val subtitle: String,
        val authors: List<BookDetail.Author>,
        val publisher: String,
        val releaseDate: String,
        val checkLabel: String,
    )

    /** 結果。[note] は見つからない・問い合わせに失敗したときのサーバーの言葉。 */
    data class Result(val q: String, val hits: List<Hit>, val note: String)

    /** 入れた結果。 */
    enum class Added { ADDED, SEARCH_AGAIN, INVALID, FAILED }

    fun searchPath(q: String): String = "/api/search?q=" + URLEncoder.encode(q, Charsets.UTF_8)

    /** POST /api/search/add の本文。購入予定・紙として入れる(サーバーの決まりの値と同じ)。 */
    fun addBody(q: String, index: Int): String =
        JsonText().string("q", q).number("index", index.toLong()).string("ownership", "wanted").bool("format_paper", true).build()

    /** POST /api/search/add の答えの状態の番号を読む。 */
    fun added(code: Int): Added = when (code) {
        201 -> Added.ADDED
        409 -> Added.SEARCH_AGAIN
        422 -> Added.INVALID
        else -> Added.FAILED
    }

    /** 200 の JSON の本文を読む。形が違えば null(端末の org.json で読む)。 */
    fun parse(body: String): Result? = try {
        val root = JSONObject(body)
        val a = root.getJSONArray("results")
        Result(
            q = text(root, "q"),
            hits = (0 until a.length()).mapNotNull { a.optJSONObject(it)?.let(::hit) },
            note = text(root, "note"),
        )
    } catch (e: JSONException) {
        null
    }

    private fun hit(o: JSONObject): Hit? {
        if (!o.has("index")) return null
        val index = o.optInt("index", -1).takeIf { it >= 0 } ?: return null
        return Hit(
            index = index,
            isbn = text(o, "isbn"),
            title = text(o, "title"),
            subtitle = text(o, "subtitle"),
            authors = authors(o.optJSONArray("authors")),
            publisher = text(o, "publisher"),
            releaseDate = text(o, "release_date"),
            checkLabel = o.optJSONObject("check")?.let { text(it, "label") }.orEmpty(),
        )
    }

    private fun authors(a: JSONArray?): List<BookDetail.Author> =
        if (a == null) {
            emptyList()
        } else {
            (0 until a.length()).mapNotNull { a.optJSONObject(it) }
                .map { BookDetail.Author(text(it, "name"), text(it, "role")) }
                .filter { it.name.isNotEmpty() }
        }

    private fun text(o: JSONObject, key: String): String = (o.opt(key) as? String).orEmpty()
}

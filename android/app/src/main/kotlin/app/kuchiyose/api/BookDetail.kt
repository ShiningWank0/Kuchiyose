package app.kuchiyose.api

import app.kuchiyose.cover.CoverStore
import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject

/**
 * サーバーの本の詳しい情報(GET /api/books/{id})。本の画面で、端末内の写しに無い項目を足すのに使う。
 * 使う項目だけを読む。
 */
data class BookDetail(
    val id: String,
    val isbn: String,
    val title: String,
    val titleReading: String,
    val subtitle: String,
    val series: String,
    val volume: String,
    val editionName: String,
    val publisher: String,
    val releaseDate: String,
    val language: String,
    val authors: List<Author>,
    val tags: List<String>,
    /** 表紙のサーバーの中のパス([CoverPath.isServerCover] で確かめたもの)。無ければ空。 */
    val coverPath: String,
    /** "owned"・"wanted"・"released"。 */
    val ownership: String,
    val formatPaper: Boolean,
    val formatEbook: Boolean,
    val isRead: Boolean,
    /** サーバーの今の版(端末内の写しに無い本を変えるときの base_version)。 */
    val version: Int,
    /** 別の版の本(§13)。 */
    val editions: List<Edition>,
) {
    data class Author(val name: String, val role: String)

    data class Edition(
        val id: String,
        val title: String,
        val volume: String,
        val editionName: String,
        val ownership: String,
        val formatPaper: Boolean,
        val formatEbook: Boolean,
        val isRead: Boolean,
    )

    companion object {
        fun path(id: String): String = "/api/books/$id"

        /**
         * 200 の JSON の本文を読む。形が違う・頼んだ本と ID が違う・ID の形が違うときは null(端末の org.json で読む)。
         */
        fun parse(requestedId: String, body: String): BookDetail? = try {
            val root = JSONObject(body)
            val b = root.getJSONObject("book")
            val id = b.getString("id")
            if (id != requestedId) {
                null
            } else {
                BookDetail(
                    id = id,
                    isbn = text(b, "isbn"),
                    title = text(b, "title"),
                    titleReading = text(b, "title_reading"),
                    subtitle = text(b, "subtitle"),
                    series = text(b, "series"),
                    volume = text(b, "volume"),
                    editionName = text(b, "edition_name"),
                    publisher = text(b, "publisher"),
                    releaseDate = text(b, "release_date"),
                    language = text(b, "language"),
                    authors = objects(b.optJSONArray("authors")).map { Author(text(it, "name"), text(it, "role")) }
                        .filter { it.name.isNotEmpty() },
                    tags = strings(b.optJSONArray("tags")),
                    coverPath = text(b, "cover_url").takeIf(CoverPath::isServerCover).orEmpty(),
                    ownership = text(b, "ownership"),
                    formatPaper = b.optBoolean("format_paper"),
                    formatEbook = b.optBoolean("format_ebook"),
                    isRead = b.optBoolean("is_read"),
                    version = b.optInt("version"),
                    editions = objects(root.optJSONArray("editions")).mapNotNull(::edition),
                )
            }
        } catch (e: JSONException) {
            null
        }

        private fun edition(o: JSONObject): Edition? {
            val id = text(o, "id").takeIf(CoverStore::isId) ?: return null
            return Edition(
                id = id,
                title = text(o, "title"),
                volume = text(o, "volume"),
                editionName = text(o, "edition_name"),
                ownership = text(o, "ownership"),
                formatPaper = o.optBoolean("format_paper"),
                formatEbook = o.optBoolean("format_ebook"),
                isRead = o.optBoolean("is_read"),
            )
        }

        private fun text(o: JSONObject, key: String): String = (o.opt(key) as? String).orEmpty()

        private fun strings(a: JSONArray?): List<String> =
            if (a == null) emptyList() else (0 until a.length()).mapNotNull { (a.opt(it) as? String)?.takeIf(String::isNotEmpty) }

        private fun objects(a: JSONArray?): List<JSONObject> =
            if (a == null) emptyList() else (0 until a.length()).mapNotNull { a.optJSONObject(it) }
    }
}

/** 表紙の画像のパス。 */
object CoverPath {
    /** 表紙の画像の本文の上限。サーバーは表紙を数百 KB 以下に縮めて置くので、それより十分大きくする。 */
    const val MAX_BYTES = 2 * 1024 * 1024

    private val SERVER_COVER = Regex("^/covers/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\\?v=[0-9a-f]{1,128}$")

    /**
     * サーバーの表紙のパス(`/covers/<本の ID>?v=<ハッシュ>`)の形か。ほかのパス・別のホストを指す形は取りに行かない。
     */
    fun isServerCover(path: String): Boolean = SERVER_COVER.matches(path)

    private val CHECK_COVER = Regex("^/api/check/cover\\?isbn=([0-9]{13})$")

    /**
     * 確認の API の表紙のパス(`/api/check/cover?isbn=<ISBN-13>`)の形で、[isbn] の本を指しているか。
     * まだ登録していない本の、情報源の表紙。ほかのパス・別の本・別のホストを指す形は取りに行かない。
     */
    fun isCheckCover(path: String, isbn: String): Boolean = CHECK_COVER.matchEntire(path)?.groupValues?.get(1) == isbn
}

/** 著者の並び(「山田太郎（著）、鈴木花子（イラスト）」)。Web の本の画面と同じ書き方。 */
fun authorsLine(authors: List<BookDetail.Author>): String =
    authors.joinToString("、") { if (it.role.isEmpty()) it.name else it.name + "（" + it.role + "）" }

package app.kuchiyose.library

import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject

/** GET /api/sync/changes の 1 回分の答え(§17.6)。 */
class ChangesPage(
    /** true なら、端末内の蔵書データを空にしてから [books] を入れる。 */
    val reset: Boolean,
    val books: List<CopyBook>,
    val removed: List<String>,
    /** 続きがあれば、次に渡す位置。無ければ null。 */
    val next: String?,
    /** 続きが無いときだけ入る。次の取り直しのために覚える変更番号。 */
    val changeSeq: Long?,
) {
    companion object {
        /** 1 回に取る数。サーバーの上限(1,000)より小さく、1 冊 150 バイト程度なら 1 回 100KB ほど。 */
        const val LIMIT = 500

        /**
         * 答えの JSON を読む。形が違えば null(その回は何も書き替えない)。
         * 本の ID・持ち方・ISBN の形と、続きの印(has_more と next・change_seq の組)を確かめる。
         */
        fun parse(body: String): ChangesPage? = try {
            val o = JSONObject(body)
            val books = o.getJSONArray("books").let { a -> List(a.length()) { parseBook(a.getJSONObject(it)) ?: return null } }
            val removed = o.getJSONArray("removed").let { a -> List(a.length()) { a.getString(it).takeIf(::isId) ?: return null } }
            val hasMore = o.getBoolean("has_more")
            val next = if (hasMore) o.getString("next").takeIf(::isCursor) ?: return null else null
            val seq = if (hasMore) null else o.getLong("change_seq").takeIf { it >= 0 } ?: return null
            ChangesPage(o.getBoolean("reset"), books, removed, next, seq)
        } catch (e: JSONException) {
            null
        }

        /** 本 1 冊(写しの形)を読む。形が違う・買う予定の本なら null。 */
        fun parseBook(o: JSONObject): CopyBook? {
            val id = o.getString("id").takeIf(::isId) ?: return null
            val isbn = o.getString("isbn")
            if (isbn.isNotEmpty() && (isbn.length != 13 || !isbn.all { it in '0'..'9' })) return null
            val ownership = Ownership.fromWire(o.getString("ownership")) ?: return null
            val tags = o.getJSONArray("tags").let { a: JSONArray -> List(a.length()) { a.getString(it) } }
            return CopyBook(
                id = id,
                isbn = isbn,
                // 表示用の題名とシリーズ名。前のサーバーからは来ないので、無ければ空とする。
                title = optText(o, "title"),
                series = optText(o, "series"),
                titleNorm = o.getString("title_norm"),
                seriesNorm = o.getString("series_norm"),
                volume = o.getString("volume"),
                editionName = o.getString("edition_name"),
                ownership = ownership,
                formatPaper = o.getBoolean("format_paper"),
                formatEbook = o.getBoolean("format_ebook"),
                isRead = o.getBoolean("is_read"),
                tags = tags,
                version = o.getInt("version"),
            )
        }

        private fun optText(o: JSONObject, key: String): String = if (o.isNull(key)) "" else o.getString(key)

        /** 本の ID(サーバーは UUID を使う)。 */
        fun isId(s: String): Boolean = s.length in 1..64 && s.all { it in '0'..'9' || it in 'a'..'f' || it == '-' }

        /** 続きの位置("f.12.<ID>" の形)。URL にそのまま入る文字だけを許す。 */
        fun isCursor(s: String): Boolean = s.length in 1..128 && s.all { it in '0'..'9' || it in 'a'..'z' || it == '.' || it == '-' }

        /** 取り直しの道。[cursor] があれば続きを、無ければ変更番号 [since] より後(0 なら全部)を取る。 */
        fun path(since: Long, cursor: String?): String {
            require(since >= 0)
            return if (cursor != null) {
                require(isCursor(cursor))
                "/api/sync/changes?cursor=$cursor&limit=$LIMIT"
            } else {
                "/api/sync/changes?since=$since&limit=$LIMIT"
            }
        }
    }
}

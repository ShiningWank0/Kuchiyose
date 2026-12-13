package app.kuchiyose.library

import app.kuchiyose.api.ApiClient
import app.kuchiyose.api.Session
import org.json.JSONException
import org.json.JSONObject

/**
 * オンラインのときの確認(`GET /api/check?isbn=`)。サーバーは情報源に問い合わせ、引いた書誌で別の版も探すので、
 * 端末の判定では分からない「別の版を所持しています」もここで分かる。
 */
object OnlineCheck {
    /** サーバーの情報源への問い合わせは 30 秒まで。それより少し長く待つ。 */
    const val TIMEOUT_MILLIS = 35_000

    // 応答は本 20 冊まで(サーバーの上限)。余裕を見て 256KB で打ち切る。
    private const val MAX_BODY_BYTES = 256 * 1024

    // 別の版の名前は、出す数と長さを抑える。
    private const val MAX_EDITION_NAMES = 20
    private const val MAX_EDITION_NAME_CHARS = 100

    // 書誌の項目と著者は、出す長さと数を抑える。
    private const val MAX_FIELD_CHARS = 300
    private const val MAX_AUTHORS = 20

    /** 確認の結果。[record] はサーバーが情報源から引いた書誌(見つからなければ null)。 */
    data class Result(val status: OwnershipStatus, val editionNames: List<String>, val record: Record? = null)

    /** サーバーが情報源から引いた書誌(読み取りの画面の結果に出す)。 */
    data class Record(
        val title: String,
        val subtitle: String,
        val series: String,
        val volume: String,
        val editionName: String,
        val authors: List<Author>,
        val publisher: String,
        val releaseDate: String,
        /** 情報源の表紙のパス(`cover_url`)。取りに行く前に、本と形を CoverPath.isCheckCover で確かめる。 */
        val coverPath: String = "",
    ) {
        /** 著者を「山田花子（著）、佐藤一郎（絵）」の形にする(Web のスキャンの札と同じ並び。括弧は全角)。 */
        fun authorsText(): String = authors.joinToString("、") { a -> if (a.role.isEmpty()) a.name else "${a.name}（${a.role}）" }

        /** 著者・出版社・発売日を「／」でつなぐ。空のものは飛ばす。 */
        fun meta(): String = listOf(authorsText(), publisher, releaseDate).filter { it.isNotEmpty() }.joinToString("／")
    }

    data class Author(val name: String, val role: String)

    /** 問い合わせの道筋。ISBN-13(数字 13 桁)でなければ null。 */
    fun path(isbn: String): String? =
        if (isbn.length == 13 && isbn.all { it in '0'..'9' }) "/api/check?isbn=$isbn" else null

    /** 問い合わせる。答えが無い・JSON でない・読めないときは null(端末の判定を使う)。画面の外で呼ぶ。 */
    fun fetch(api: ApiClient, isbn: String): Result? {
        val path = path(isbn) ?: return null
        val r = api.get(path, MAX_BODY_BYTES) as? ApiClient.Result.Response ?: return null
        if (!Session.isJsonOk(r.code, r.contentType)) return null
        return parse(r.body)
    }

    /** 応答の `check` と `record` を読む(端末の org.json で読む)。 */
    private fun parse(body: String): Result? = try {
        val root = JSONObject(body)
        val check = root.getJSONObject("check")
        val status = OwnershipStatus.fromWire(check.getString("status"))
        val names = check.optJSONArray("edition_names")?.let { a ->
            (0 until minOf(a.length(), MAX_EDITION_NAMES))
                .mapNotNull { a.opt(it) as? String }
                .map { it.trim().take(MAX_EDITION_NAME_CHARS) }
                .filter { it.isNotEmpty() }
        }.orEmpty()
        val record = root.optJSONObject("record")?.let(::record)
        status?.let { Result(it, if (it == OwnershipStatus.OTHER_EDITION) names else emptyList(), record) }
    } catch (e: JSONException) {
        null
    }

    private fun record(o: JSONObject): Record? {
        fun text(key: String) = (o.opt(key) as? String).orEmpty().trim().take(MAX_FIELD_CHARS)
        val authors = o.optJSONArray("authors")?.let { a ->
            (0 until minOf(a.length(), MAX_AUTHORS)).mapNotNull { i ->
                val x = a.optJSONObject(i) ?: return@mapNotNull null
                val name = (x.opt("name") as? String).orEmpty().trim().take(MAX_FIELD_CHARS)
                if (name.isEmpty()) null else Author(name, (x.opt("role") as? String).orEmpty().trim().take(MAX_FIELD_CHARS))
            }
        }.orEmpty()
        val r = Record(
            text("title"), text("subtitle"), text("series"), text("volume"), text("edition_name"),
            authors, text("publisher"), text("release_date"), text("cover_url"),
        )
        return r.takeIf { it.title.isNotEmpty() }
    }

    /**
     * 出す結果を選ぶ。[plain] は端末内の蔵書データだけの判定、[withPending] はそれにまだ送っていない操作を重ねた判定。
     * 送っていない操作がこの本の判定を変えているなら、サーバーはまだそれを知らないので、端末の判定を使う。
     * そうでなければ、サーバーの判定([online]。無ければ端末の判定)を使う。
     */
    fun choose(plain: OwnershipStatus?, withPending: OwnershipStatus?, online: Result?): Result? = when {
        online == null || plain != withPending -> withPending?.let { Result(it, emptyList(), online?.record) }
        else -> online
    }
}

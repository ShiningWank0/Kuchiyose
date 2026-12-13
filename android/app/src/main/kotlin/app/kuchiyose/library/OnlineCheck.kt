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

    data class Result(val status: OwnershipStatus, val editionNames: List<String>)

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

    /** 応答の `check` を読む(端末の org.json で読む)。 */
    private fun parse(body: String): Result? = try {
        val check = JSONObject(body).getJSONObject("check")
        val status = OwnershipStatus.fromWire(check.getString("status"))
        val names = check.optJSONArray("edition_names")?.let { a ->
            (0 until minOf(a.length(), MAX_EDITION_NAMES))
                .mapNotNull { a.opt(it) as? String }
                .map { it.trim().take(MAX_EDITION_NAME_CHARS) }
                .filter { it.isNotEmpty() }
        }.orEmpty()
        status?.let { Result(it, if (it == OwnershipStatus.OTHER_EDITION) names else emptyList()) }
    } catch (e: JSONException) {
        null
    }

    /**
     * 出す結果を選ぶ。[plain] は端末内の蔵書データだけの判定、[withPending] はそれにまだ送っていない操作を重ねた判定。
     * 送っていない操作がこの本の判定を変えているなら、サーバーはまだそれを知らないので、端末の判定を使う。
     * そうでなければ、サーバーの判定([online]。無ければ端末の判定)を使う。
     */
    fun choose(plain: OwnershipStatus?, withPending: OwnershipStatus?, online: Result?): Result? = when {
        online == null || plain != withPending -> withPending?.let { Result(it, emptyList()) }
        else -> online
    }
}

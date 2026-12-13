package app.kuchiyose.api

import org.json.JSONException
import org.json.JSONObject

/**
 * ログインしているかの問い合わせ(GET /api/session)の答えを読む。
 *
 * 通ったと見なすのは、200 で JSON の `user` が空でない文字列のときだけ。
 * ログインが切れていると、認証プロキシは 3xx で認証の画面へ送るか、ログインの画面の HTML を返すので、
 * それらはすべて「通らない」とする。
 */
object Session {
    const val PATH = "/api/session"
    const val PAIR_COMPLETE_PATH = "/api/pair/complete"

    fun isLoggedIn(code: Int, contentType: String?, body: String): Boolean =
        isJsonOk(code, contentType) && !userOf(body).isNullOrEmpty()

    /** 200 で、中身が JSON か。 */
    fun isJsonOk(code: Int, contentType: String?): Boolean =
        code == 200 && contentType?.substringBefore(';')?.trim()?.lowercase() == "application/json"

    /** JSON の `user` が文字列ならそれを、そうでなければ null を返す(端末の org.json で読む)。 */
    private fun userOf(body: String): String? = try {
        JSONObject(body).opt("user") as? String
    } catch (e: JSONException) {
        null
    }
}

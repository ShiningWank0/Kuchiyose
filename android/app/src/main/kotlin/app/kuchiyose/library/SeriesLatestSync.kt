package app.kuchiyose.library

import app.kuchiyose.api.ApiClient
import app.kuchiyose.api.Session
import org.json.JSONException
import org.json.JSONObject

/**
 * シリーズごとの知っている最新の巻(§12。GET /api/sync/series)を取り、端末に置く。写しの取り直しの後に、画面の外の処理で呼ぶ。
 * 前の答えの ETag を If-None-Match に付け、変わっていなければ(304)置いたものをそのまま使う。
 * 失敗しても写しの取り直しは失敗にしない(置いたものを使い続け、次の取り直しでまた取る)。
 */
class SeriesLatestSync(private val db: LibraryDb, private val api: ApiClient, private val origin: String) {
    fun run() {
        val r = api.get(PATH, MAX_BODY_BYTES, db.seriesEtag(origin)) as? ApiClient.Result.Response ?: return
        when (SeriesLatest.outcome(r.code, Session.isJsonOk(r.code, r.contentType))) {
            SeriesLatest.Outcome.REPLACE -> parse(r.body)?.let { db.replaceSeriesLatest(origin, it, r.etag) }
            SeriesLatest.Outcome.CLEAR -> db.replaceSeriesLatest(origin, emptyMap(), null)
            SeriesLatest.Outcome.KEEP -> Unit
        }
    }

    /** `{"series":[{"series_norm":"…","known_latest":7},…]}` を読む。形が違えば null。 */
    private fun parse(body: String): Map<String, Int>? = try {
        val a = JSONObject(body).getJSONArray("series")
        SeriesLatest.entries(
            List(a.length()) { i ->
                val o = a.getJSONObject(i)
                o.optString("series_norm") to o.optInt("known_latest")
            },
        )
    } catch (e: JSONException) {
        null
    }

    private companion object {
        const val PATH = "/api/sync/series"

        // 1 シリーズ 40〜60 バイト。持っている本のあるシリーズの数までなので、1MB には届かない。
        const val MAX_BODY_BYTES = 1024 * 1024
    }
}

/** 知っている最新の巻の答えの扱い(単体テストで確かめる部分)。 */
object SeriesLatest {
    enum class Outcome {
        /** 新しい答え。置いたものを全部置き換え、ETag を覚える。 */
        REPLACE,

        /** 道の無い古いサーバー(404)。知っている最新の巻は無い(0)として、置いたものを消す。 */
        CLEAR,

        /** 変わっていない(304)・ログインが切れた・失敗。置いたものをそのまま使う。 */
        KEEP,
    }

    fun outcome(code: Int, jsonOk: Boolean): Outcome = when {
        jsonOk -> Outcome.REPLACE
        code == 404 -> Outcome.CLEAR
        else -> Outcome.KEEP
    }

    /** 整えたシリーズ名が空のもの、巻が 1 未満のものを除く。同じシリーズが重なれば大きいほう。 */
    fun entries(pairs: List<Pair<String, Int>>): Map<String, Int> {
        val m = HashMap<String, Int>()
        for ((key, n) in pairs) {
            if (key.isEmpty() || n < 1) continue
            m[key] = maxOf(m[key] ?: 0, n)
        }
        return m
    }
}

package app.kuchiyose.library

import app.kuchiyose.api.ApiClient
import app.kuchiyose.api.Session

/**
 * 端末内の蔵書データを取り直す(§17.6)。画面の外の処理で呼ぶ。
 * 呼ぶ側は、先にサーバーを確かめ(§19.6)、ログインしていることを確かめておく。
 */
class LibrarySync(private val db: LibraryDb, private val api: ApiClient, private val origin: String) {
    enum class Result { DONE, LOGGED_OUT, FAILED }

    /** 取り直しは、アプリの中で 1 つずつ行う(画面を作り直したときなどに重ならないように)。 */
    fun run(): Result = synchronized(LOCK) { runLocked() }

    private fun runLocked(): Result {
        val pos = db.position(origin)
        var cursor = pos.cursor?.takeIf(ChangesPage::isCursor)
        repeat(MAX_PAGES) {
            val r = api.get(ChangesPage.path(pos.since, cursor), MAX_BODY_BYTES)
            if (r !is ApiClient.Result.Response) return Result.FAILED
            if (r.code in 300..399 || r.code == 401 || r.code == 403) return Result.LOGGED_OUT
            // ログインの画面の HTML が 200 で返る認証プロキシもあるので、JSON でなければログインが切れたとみなす。
            if (!Session.isJsonOk(r.code, r.contentType)) return if (r.code == 200) Result.LOGGED_OUT else Result.FAILED
            val page = ChangesPage.parse(r.body) ?: return Result.FAILED
            // 同じ位置をくり返す答えは、先へ進まないので止める。
            if (page.next != null && page.next == cursor) return Result.FAILED
            db.apply(origin, page)
            if (page.next == null) {
                // 取り直しの後に、知っている最新の巻(§12)も取る。失敗しても取り直しは終えたものとする。
                SeriesLatestSync(db, api, origin).run()
                return Result.DONE
            }
            cursor = page.next
        }
        return Result.FAILED
    }

    private companion object {
        val LOCK = Any()

        // 1 回 500 件で 2 万回 = 1,000 万件。これを超えるのは答えがおかしいときだけ。
        const val MAX_PAGES = 20_000

        // 1 回 500 件。1 冊 150 バイト程度、長いタグがあっても 2MB には届かない。
        const val MAX_BODY_BYTES = 2 * 1024 * 1024
    }
}

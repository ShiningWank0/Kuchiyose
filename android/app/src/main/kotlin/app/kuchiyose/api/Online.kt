package app.kuchiyose.api

import android.content.Context
import android.webkit.CookieManager
import app.kuchiyose.identity.IdentityClient
import app.kuchiyose.identity.Registration
import app.kuchiyose.identity.ServerCheck
import app.kuchiyose.identity.ServerStore

/**
 * オンラインの画面から、連携したサーバーの API を呼ぶ入口。呼ぶ前に毎回、新しいナンスへの署名でサーバーを確かめる
 * ([ServerCheck])。通らなければ API を呼ばない(Cookie を送らない)。
 */
object Online {
    /** ログインの WebView の Cookie を付けて、連携したオリジンの API を呼ぶもの。 */
    fun apiClient(registration: Registration) =
        ApiClient(registration.origin, { CookieManager.getInstance().getCookie(it) })

    /**
     * 連携したサーバーを確かめ、通れば API を呼ぶものを返す。連携していない・確かめが通らなければ null。
     * 画面の外の処理で呼ぶ。
     */
    fun verifiedClient(context: Context): ApiClient? {
        val registration = ServerStore(context).load() ?: return null
        if (ServerCheck.check(IdentityClient(), registration) != ServerCheck.Result.OK) return null
        return apiClient(registration)
    }
}

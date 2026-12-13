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

    /** オンラインの画面に入るときの確かめの結果。 */
    sealed interface Opened {
        /** 確かめが通った。[api] で連携したサーバーを呼べる。 */
        class Ready(val api: ApiClient) : Opened

        /** 連携したサーバーとは別のサーバーが答えた。通信しない。 */
        data object Changed : Opened

        /** 連携していない・つながらない。 */
        data object Offline : Opened
    }

    /** 連携したサーバーを確かめる。画面の外の処理で呼ぶ。 */
    fun open(context: Context): Opened {
        val registration = ServerStore(context).load() ?: return Opened.Offline
        return when (ServerCheck.check(IdentityClient(), registration)) {
            ServerCheck.Result.OK -> Opened.Ready(apiClient(registration))
            ServerCheck.Result.CHANGED -> Opened.Changed
            ServerCheck.Result.UNREACHABLE -> Opened.Offline
        }
    }

    /**
     * 連携したサーバーを確かめ、通れば API を呼ぶものを返す。連携していない・確かめが通らなければ null。
     * 画面の外の処理で呼ぶ。
     */
    fun verifiedClient(context: Context): ApiClient? = (open(context) as? Opened.Ready)?.api
}

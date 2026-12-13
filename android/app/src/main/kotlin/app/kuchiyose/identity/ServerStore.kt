package app.kuchiyose.identity

import android.content.Context
import java.util.Base64

/** 登録したサーバー(アドレスと、公開鍵の X.509 SubjectPublicKeyInfo の DER)。 */
class Registration(val origin: Origin, val publicKey: ByteArray)

/**
 * 登録したサーバーを、アプリ専用の設定のファイルに置く。公開鍵は秘密ではないので、そのまま置く。
 * 置くのは確かめが通ったときだけ。登録し直すときも、新しい確かめが通ってから書き替える。
 */
class ServerStore(context: Context) {
    private val prefs = context.getSharedPreferences(FILE, Context.MODE_PRIVATE)

    fun load(): Registration? {
        val origin = prefs.getString(KEY_ORIGIN, null) ?: return null
        val key = prefs.getString(KEY_PUBLIC_KEY, null) ?: return null
        return try {
            Registration(Origin.parse(origin), Base64.getUrlDecoder().decode(key))
        } catch (e: IllegalArgumentException) {
            null
        }
    }

    /**
     * 書き終えてから戻る。新しく連携したときは [pairPending] を立て、ログインの後に
     * POST /api/pair/complete で連携コードを使用済みにしてから下ろす。
     */
    fun save(registration: Registration, pairPending: Boolean) {
        prefs.edit()
            .putString(KEY_ORIGIN, registration.origin.value)
            .putString(KEY_PUBLIC_KEY, IdentityVerifier.encode(registration.publicKey))
            .putBoolean(KEY_PAIR_PENDING, pairPending)
            .commit()
    }

    fun isPairPending(): Boolean = prefs.getBoolean(KEY_PAIR_PENDING, false)

    fun clearPairPending() {
        prefs.edit().putBoolean(KEY_PAIR_PENDING, false).commit()
    }

    private companion object {
        const val FILE = "server"
        const val KEY_ORIGIN = "origin"
        const val KEY_PUBLIC_KEY = "public_key"
        const val KEY_PAIR_PENDING = "pair_pending"
    }
}

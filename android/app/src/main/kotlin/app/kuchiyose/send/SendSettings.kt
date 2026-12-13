package app.kuchiyose.send

import android.content.Context

/** 送るかどうか(§17.3)。[key] は保存に使う名前。 */
enum class SendMode(val key: String) {
    AUTO("auto"),
    CONFIRM("confirm"),
    NEVER("never"),
    ;

    companion object {
        fun fromKey(s: String?): SendMode? = entries.firstOrNull { it.key == s }
    }
}

/** 送るデータの種類。文字のデータは画像より先に送る(§17.3)。 */
enum class DataKind(val key: String) {
    TEXT("text"),
    IMAGE("image"),
}

/** 回線の種類ごと・データの種類ごとの、送るかどうかの設定(§17.3)。 */
class SendSettings(context: Context) {
    private val prefs = context.getSharedPreferences(FILE, Context.MODE_PRIVATE)

    fun get(network: NetworkKind, data: DataKind): SendMode =
        SendMode.fromKey(prefs.getString(key(network, data), null)) ?: default(network, data)

    fun set(network: NetworkKind, data: DataKind, mode: SendMode) {
        prefs.edit().putString(key(network, data), mode.key).apply()
    }

    /** 「既定に戻す」。 */
    fun reset() {
        prefs.edit().clear().apply()
    }

    companion object {
        private const val FILE = "send"

        private fun key(network: NetworkKind, data: DataKind) = "${network.key}_${data.key}"

        /** 既定は、従量制でない回線(Wi-Fi・有線)だけで自動で送る。テザリングの Wi-Fi も既定では送らない。 */
        fun default(network: NetworkKind, data: DataKind): SendMode =
            if (network == NetworkKind.UNMETERED) SendMode.AUTO else SendMode.NEVER
    }
}

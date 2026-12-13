package app.kuchiyose.send

import android.content.Context
import android.net.ConnectivityManager
import android.net.NetworkCapabilities

/** 回線の種類(§17.2)。[key] は設定の保存に使う名前。 */
enum class NetworkKind(val key: String) {
    /** 従量制でない回線(Wi-Fi・有線)。 */
    UNMETERED("unmetered"),

    /** 従量制の Wi-Fi・有線(テザリングなど)。 */
    METERED_WIFI("metered_wifi"),

    /** モバイルデータ。 */
    MOBILE("mobile"),

    /** ローミング中。 */
    ROAMING("roaming"),
    ;

    /** 回線の印(ConnectivityManager の NetworkCapabilities から取ったもの)。 */
    data class Signals(
        val internet: Boolean,
        val wifi: Boolean,
        val ethernet: Boolean,
        val cellular: Boolean,
        val notMetered: Boolean,
        val notRoaming: Boolean,
        /** Android のデータセーバーがこのアプリに効いているか。 */
        val dataSaver: Boolean,
    )

    companion object {
        /**
         * 回線の印から種類を決める。つながっていなければ null。
         *
         * - ローミングの印があれば、ほかの印にかかわらずローミング中。
         * - 従量制でない印があれば、従量制でない回線。データセーバーは従量制の回線にだけ効くので、ここでは見ない。
         * - 従量制の回線でデータセーバーがオンなら、モバイルデータとして扱う(§17.2)。
         * - 従量制の Wi-Fi・有線は「従量制の Wi-Fi」。それ以外(セルラー回線など)はモバイルデータ。
         */
        fun classify(s: Signals): NetworkKind? = when {
            !s.internet -> null
            !s.notRoaming -> ROAMING
            s.notMetered -> UNMETERED
            s.dataSaver -> MOBILE
            s.wifi || s.ethernet -> METERED_WIFI
            else -> MOBILE
        }

        /** 今の既定の回線の種類。つながっていなければ null。 */
        fun current(context: Context): NetworkKind? {
            val cm = context.getSystemService(ConnectivityManager::class.java) ?: return null
            val caps = cm.activeNetwork?.let { cm.getNetworkCapabilities(it) } ?: return null
            return classify(signalsOf(cm, caps))
        }

        fun signalsOf(cm: ConnectivityManager, caps: NetworkCapabilities) = Signals(
            internet = caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET),
            wifi = caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI),
            ethernet = caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET),
            cellular = caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR),
            // 一時的に従量制でない印(5G の無制限など)も、従量制でないとして扱う。
            notMetered = caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED) ||
                caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_TEMPORARILY_NOT_METERED),
            notRoaming = caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_ROAMING),
            dataSaver = cm.restrictBackgroundStatus == ConnectivityManager.RESTRICT_BACKGROUND_STATUS_ENABLED,
        )
    }
}

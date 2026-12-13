package app.kuchiyose

import android.app.Activity
import android.app.Application
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.os.Bundle
import app.kuchiyose.send.NetworkKind
import app.kuchiyose.send.SyncEngine

/**
 * アプリ全体。画面が 1 つでも前に出ている間だけ、送る手順(§17.4)を動かし、回線の変化を見る。
 * 後ろに下がったら回線を見るのをやめる(バックグラウンドでは送らない)。
 */
class KuchiyoseApp : Application() {
    private var started = 0
    private var lastKind: NetworkKind? = null
    private var watching = false

    private val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onCapabilitiesChanged(network: Network, caps: NetworkCapabilities) {
            val cm = getSystemService(ConnectivityManager::class.java) ?: return
            changed(NetworkKind.classify(NetworkKind.signalsOf(cm, caps)))
        }

        override fun onLost(network: Network) {
            changed(null)
        }
    }

    override fun onCreate() {
        super.onCreate()
        registerActivityLifecycleCallbacks(object : ActivityLifecycleCallbacks {
            override fun onActivityStarted(activity: Activity) {
                if (started++ == 0) foreground(true)
            }

            override fun onActivityStopped(activity: Activity) {
                if (--started == 0) foreground(false)
            }

            override fun onActivityCreated(activity: Activity, savedInstanceState: Bundle?) = Unit
            override fun onActivityResumed(activity: Activity) = Unit
            override fun onActivityPaused(activity: Activity) = Unit
            override fun onActivitySaveInstanceState(activity: Activity, outState: Bundle) = Unit
            override fun onActivityDestroyed(activity: Activity) = Unit
        })
    }

    private fun foreground(value: Boolean) {
        val cm = getSystemService(ConnectivityManager::class.java)
        if (value && !watching && cm != null) {
            lastKind = NetworkKind.current(this)
            // 回線の変化は、画面の処理の上で受け取る。
            cm.registerDefaultNetworkCallback(callback, android.os.Handler(mainLooper))
            watching = true
        } else if (!value && watching && cm != null) {
            cm.unregisterNetworkCallback(callback)
            watching = false
        }
        SyncEngine.get(this).setForeground(value)
    }

    private fun changed(kind: NetworkKind?) {
        if (kind == lastKind) return
        lastKind = kind
        if (kind != null) SyncEngine.get(this).networkChanged()
    }
}

package app.kuchiyose

import android.app.AlertDialog
import android.os.Bundle
import android.view.LayoutInflater
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.widget.Button
import android.widget.LinearLayout
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import app.kuchiyose.send.DataKind
import app.kuchiyose.send.NetworkKind
import app.kuchiyose.send.SendMode
import app.kuchiyose.send.SendSettings
import java.util.Locale

/**
 * 送るかどうかの設定の画面(§17.3)。回線の種類ごとに、文字のデータと画像のデータそれぞれで
 * 「自動で送信・確認してから送信・送信しない」を選ぶ。「既定に戻す」で既定(Wi-Fi・有線だけ自動)に戻す。
 */
class SendSettingsActivity : ComponentActivity() {
    private lateinit var settings: SendSettings

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        settings = SendSettings(this)
        setContentView(R.layout.activity_send_settings)
        findViewById<View>(R.id.root).setOnApplyWindowInsetsListener { view, insets ->
            val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
            view.setPadding(bars.left, bars.top, bars.right, bars.bottom)
            insets
        }
        findViewById<Button>(R.id.reset).setOnClickListener {
            settings.reset()
            render()
        }
        findViewById<Button>(R.id.close).setOnClickListener { finish() }
        render()
    }

    private fun render() {
        val list = findViewById<LinearLayout>(R.id.rows)
        list.removeAllViews()
        val inflater = LayoutInflater.from(this)
        for (network in NetworkKind.entries) {
            val section = inflater.inflate(R.layout.item_send_network, list, false)
            section.findViewById<TextView>(R.id.network).setText(networkLabel(network))
            val rows = section.findViewById<LinearLayout>(R.id.network_rows)
            for (data in DataKind.entries) {
                val row = inflater.inflate(R.layout.item_send_setting, rows, false)
                val mode = settings.get(network, data)
                row.findViewById<TextView>(R.id.label).setText(dataLabel(data))
                row.findViewById<TextView>(R.id.value).setText(modeLabel(mode))
                row.contentDescription = getString(networkLabel(network)) + "、" + getString(dataLabel(data)) + "、" + getString(modeLabel(mode))
                row.setOnClickListener { choose(network, data) }
                rows.addView(row)
            }
            list.addView(section)
        }
        setJapanese(findViewById(R.id.root))
    }

    private fun choose(network: NetworkKind, data: DataKind) {
        val modes = SendMode.entries
        AlertDialog.Builder(this)
            .setTitle(getString(networkLabel(network)) + "・" + getString(dataLabel(data)))
            .setSingleChoiceItems(modes.map { getString(modeLabel(it)) }.toTypedArray(), modes.indexOf(settings.get(network, data))) { d, i ->
                settings.set(network, data, modes[i])
                d.dismiss()
                render()
            }
            .setNegativeButton(R.string.send_settings_cancel, null)
            .show()
    }

    private fun setJapanese(view: View) {
        if (view is TextView) view.textLocale = Locale.JAPANESE
        if (view is ViewGroup) for (i in 0 until view.childCount) setJapanese(view.getChildAt(i))
    }

    companion object {
        fun networkLabel(n: NetworkKind) = when (n) {
            NetworkKind.UNMETERED -> R.string.network_unmetered
            NetworkKind.METERED_WIFI -> R.string.network_metered_wifi
            NetworkKind.MOBILE -> R.string.network_mobile
            NetworkKind.ROAMING -> R.string.network_roaming
        }

        fun dataLabel(d: DataKind) = when (d) {
            DataKind.TEXT -> R.string.data_text
            DataKind.IMAGE -> R.string.data_image
        }

        fun modeLabel(m: SendMode) = when (m) {
            SendMode.AUTO -> R.string.send_mode_auto
            SendMode.CONFIRM -> R.string.send_mode_confirm
            SendMode.NEVER -> R.string.send_mode_never
        }
    }
}

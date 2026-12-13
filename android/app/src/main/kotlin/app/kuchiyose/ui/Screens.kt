package app.kuchiyose.ui

import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.widget.TextView
import java.util.Locale

/** 画面どうしで使う小さな処理。 */
object Screens {
    /** システムバー・切り欠き・キーボードの分の余白を [root] に付ける(画面を端まで描くため)。 */
    fun applyInsets(root: View) {
        root.setOnApplyWindowInsetsListener { view, insets ->
            val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
            val ime = insets.getInsets(WindowInsets.Type.ime())
            view.setPadding(bars.left, bars.top, bars.right, maxOf(bars.bottom, ime.bottom))
            insets
        }
    }

    /** 漢字が中国語の字形にならないよう、文字の言語を日本語にする(DESIGN.md の 3.1)。 */
    fun setJapanese(view: View) {
        if (view is TextView) view.textLocale = Locale.JAPANESE
        if (view is ViewGroup) for (i in 0 until view.childCount) setJapanese(view.getChildAt(i))
    }
}

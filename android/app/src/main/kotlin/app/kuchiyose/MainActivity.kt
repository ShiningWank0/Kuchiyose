package app.kuchiyose

import android.os.Bundle
import android.view.View
import android.view.WindowInsets
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import java.util.Locale

/** 最初の画面。今は中身がなく、端まで描くこととシステムバーの分の余白だけを持つ。 */
class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        // 画面を端まで描く。システムバーの分の余白は下で自分で取る。
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)
        // 漢字が中国語の字形にならないよう、文字の言語を日本語にする(DESIGN.md の 3.1)。
        findViewById<TextView>(R.id.message).textLocale = Locale.JAPANESE

        val root = findViewById<View>(R.id.root)
        root.setOnApplyWindowInsetsListener { view, insets ->
            val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
            view.setPadding(bars.left, bars.top, bars.right, bars.bottom)
            insets
        }
    }
}

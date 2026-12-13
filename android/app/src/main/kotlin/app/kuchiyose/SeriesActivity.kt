package app.kuchiyose

import android.content.Intent
import android.os.Bundle
import android.view.View
import android.widget.LinearLayout
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import app.kuchiyose.library.LibraryDb
import app.kuchiyose.library.SeriesShelf
import app.kuchiyose.library.SeriesSummary
import app.kuchiyose.ui.BookCard
import app.kuchiyose.ui.Loaded
import app.kuchiyose.ui.Screens
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 1 つのシリーズの所持している巻と未所持の巻(§12 の APK)。オフラインでも使える。
 * 新刊の一覧は端末に無いので、未所持の巻は 1 巻から所持している最大の巻までで数える。
 */
class SeriesActivity : ComponentActivity() {
    private val worker: ExecutorService = Executors.newSingleThreadExecutor()
    private lateinit var key: String

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        key = intent.getStringExtra(EXTRA_KEY) ?: run {
            finish()
            return
        }
        setContentView(R.layout.activity_series)
        val root = findViewById<View>(R.id.root)
        Screens.applyInsets(root)
        Screens.setJapanese(root)
    }

    override fun onResume() {
        super.onResume()
        worker.execute {
            val s = (Loaded.load(this) as? Loaded.Ready)?.let {
                SeriesShelf.byKey(it.books, key, LibraryDb.get(this).seriesLatest(it.origin))
            }
            mainExecutor.execute { if (!isDestroyed) render(s) }
        }
    }

    override fun onDestroy() {
        worker.shutdown()
        super.onDestroy()
    }

    private fun render(s: SeriesSummary?) {
        val owned = findViewById<TextView>(R.id.owned)
        val box = findViewById<View>(R.id.missing_box)
        val none = findViewById<View>(R.id.no_missing)
        val grid = findViewById<LinearLayout>(R.id.books)
        grid.removeAllViews()
        findViewById<TextView>(R.id.name).text = s?.name ?: key
        if (s == null) {
            owned.setText(R.string.series_not_found)
            box.visibility = View.GONE
            none.visibility = View.GONE
            return
        }
        owned.text = if (s.ownedMax > 0) getString(R.string.series_owned_max, s.books.size, s.ownedMax)
        else getString(R.string.series_owned, s.books.size)
        box.visibility = if (s.missing.isEmpty()) View.GONE else View.VISIBLE
        none.visibility = if (s.missing.isEmpty()) View.VISIBLE else View.GONE
        findViewById<TextView>(R.id.missing).text = SeriesListActivity.missingText(this, s)

        // 表紙を 3 列に並べる(巻の数はふつう数十までなので、行を作って並べる)。
        val gap = (14 * resources.displayMetrics.density).toInt()
        val rowGap = (18 * resources.displayMetrics.density).toInt()
        for (rowBooks in s.books.chunked(COLUMNS)) {
            val row = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
            for (i in 0 until COLUMNS) {
                val lp = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
                if (i > 0) lp.marginStart = gap
                val b = rowBooks.getOrNull(i)
                if (b == null) {
                    row.addView(View(this), lp)
                    continue
                }
                val card = BookCard.inflate(row)
                BookCard.bind(card, b)
                card.setOnClickListener {
                    startActivity(Intent(this, BookActivity::class.java).putExtra(BookActivity.EXTRA_BOOK_ID, b.id))
                }
                row.addView(card, lp)
            }
            val rowLp = LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT)
            if (grid.childCount > 0) rowLp.topMargin = rowGap
            grid.addView(row, rowLp)
        }
    }

    companion object {
        /** 整えたシリーズ名(端末内の蔵書データの series_norm)。 */
        const val EXTRA_KEY = "series_key"

        private const val COLUMNS = 3
    }
}

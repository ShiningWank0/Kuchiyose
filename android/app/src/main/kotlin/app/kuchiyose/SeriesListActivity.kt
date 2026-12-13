package app.kuchiyose

import android.content.Context
import android.content.Intent
import android.os.Bundle
import android.view.LayoutInflater
import android.view.View
import android.view.ViewGroup
import android.widget.BaseAdapter
import android.widget.ListView
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import app.kuchiyose.library.LibraryDb
import app.kuchiyose.library.SeriesShelf
import app.kuchiyose.library.SeriesSummary
import app.kuchiyose.ui.BookText
import app.kuchiyose.ui.Loaded
import app.kuchiyose.ui.Screens
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/** シリーズの一覧(§12 の APK)。端末内の蔵書データから出すので、オフラインでも使える。 */
class SeriesListActivity : ComponentActivity() {
    private val worker: ExecutorService = Executors.newSingleThreadExecutor()
    private val adapter = Adapter()

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_series_list)
        val root = findViewById<View>(R.id.root)
        Screens.applyInsets(root)
        Screens.setJapanese(root)
        findViewById<ListView>(R.id.list).apply {
            adapter = this@SeriesListActivity.adapter
            setOnItemClickListener { _, _, position, _ ->
                val key = this@SeriesListActivity.adapter.getItem(position).key
                startActivity(Intent(this@SeriesListActivity, SeriesActivity::class.java).putExtra(SeriesActivity.EXTRA_KEY, key))
            }
        }
    }

    override fun onResume() {
        super.onResume()
        worker.execute {
            val l = Loaded.load(this)
            val series = (l as? Loaded.Ready)?.let {
                SeriesShelf.all(it.books, LibraryDb.get(this).seriesLatest(it.origin))
            }.orEmpty()
            mainExecutor.execute {
                if (isDestroyed) return@execute
                adapter.series = series
                val empty = findViewById<TextView>(R.id.empty)
                val message = when {
                    l is Loaded.NoServer -> R.string.shelf_no_server
                    l is Loaded.NotReady -> R.string.shelf_not_ready
                    series.isEmpty() -> R.string.series_empty
                    else -> null
                }
                empty.visibility = if (message != null) View.VISIBLE else View.GONE
                if (message != null) empty.setText(message)
            }
        }
    }

    override fun onDestroy() {
        worker.shutdown()
        super.onDestroy()
    }

    private class Adapter : BaseAdapter() {
        var series: List<SeriesSummary> = emptyList()
            set(value) {
                field = value
                notifyDataSetChanged()
            }

        override fun getCount() = series.size
        override fun getItem(position: Int) = series[position]
        override fun getItemId(position: Int) = position.toLong()

        override fun getView(position: Int, convertView: View?, parent: ViewGroup): View {
            val view = convertView
                ?: LayoutInflater.from(parent.context).inflate(R.layout.item_series, parent, false).also(Screens::setJapanese)
            val s = series[position]
            val c = parent.context
            view.findViewById<TextView>(R.id.name).apply {
                text = s.name
                BookText.applyTitleFace(this, s.name)
            }
            view.findViewById<TextView>(R.id.meta).text =
                if (s.ownedMax > 0) c.getString(R.string.series_meta_max, s.books.size, s.ownedMax)
                else c.getString(R.string.series_meta, s.books.size)
            view.findViewById<TextView>(R.id.missing).apply {
                visibility = if (s.missing.isEmpty()) View.GONE else View.VISIBLE
                text = c.getString(R.string.series_missing_short, missingText(c, s))
            }
            return view
        }
    }

    companion object {
        /** 未所持の巻(「2・4・7」、入れきれなければ「…ほか12巻」)。 */
        fun missingText(c: Context, s: SeriesSummary): String {
            val list = s.missing.joinToString("・")
            return if (s.missingMore > 0) c.getString(R.string.series_missing_more, list, s.missingMore) else list
        }
    }
}

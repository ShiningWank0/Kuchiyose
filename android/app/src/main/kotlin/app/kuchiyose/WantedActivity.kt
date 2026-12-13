package app.kuchiyose

import android.content.Intent
import android.os.Bundle
import android.view.View
import android.view.ViewGroup
import android.widget.BaseAdapter
import android.widget.Button
import android.widget.GridView
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import app.kuchiyose.api.ApiClient
import app.kuchiyose.api.Online
import app.kuchiyose.api.Session
import app.kuchiyose.api.WantedList
import app.kuchiyose.ui.BookCard
import app.kuchiyose.ui.BookText
import app.kuchiyose.ui.Screens
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 購入予定の本の一覧。端末内の写しは購入予定の本を持たないので、オンラインのときだけ使える。
 * 画面に入るとき・読み込みのたびに、連携したサーバーを新しいナンスで確かめてから呼ぶ。
 * 表紙は布装で出す(画像は本の画面で取る)。押すと本の画面を開く。
 */
class WantedActivity : ComponentActivity() {
    private val worker: ExecutorService = Executors.newSingleThreadExecutor()
    private lateinit var message: TextView
    private val adapter = WantedAdapter()

    private var total = 0
    private var nextOffset: Int? = null
    private var busy = false
    private var ready = false
    private var started = false

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_wanted)
        val root = findViewById<View>(R.id.root)
        Screens.applyInsets(root)
        Screens.setJapanese(root)
        message = findViewById(R.id.message)
        findViewById<GridView>(R.id.grid).apply {
            adapter = this@WantedActivity.adapter
            setOnItemClickListener { _, _, position, _ ->
                val b = this@WantedActivity.adapter.getItem(position)
                startActivity(Intent(this@WantedActivity, BookActivity::class.java).putExtra(BookActivity.EXTRA_BOOK_ID, b.id))
            }
        }
        findViewById<Button>(R.id.more).setOnClickListener { nextOffset?.let { load(it) } }
        findViewById<Button>(R.id.search).setOnClickListener { startActivity(Intent(this, SearchActivity::class.java)) }
        showList()
    }

    override fun onResume() {
        super.onResume()
        // 戻ってきたとき(書名から検索で足した・本の画面で変えた)にも読み直す。
        if (started) load(0, quiet = true) else load(0)
        started = true
    }

    override fun onDestroy() {
        worker.shutdown()
        super.onDestroy()
    }

    private fun show(text: String) {
        message.text = text
        message.visibility = if (text.isEmpty()) View.GONE else View.VISIBLE
    }

    private fun showList() {
        findViewById<TextView>(R.id.count).text = if (ready) getString(R.string.wanted_count, total) else ""
        findViewById<View>(R.id.more).visibility = if (nextOffset != null) View.VISIBLE else View.GONE
        findViewById<View>(R.id.search).visibility = if (ready) View.VISIBLE else View.GONE
    }

    private sealed interface Loaded {
        class Ok(val page: WantedList.Page) : Loaded
        class Message(val text: Int) : Loaded
    }

    /** [offset] から 1 ページ読む。0 なら並びを読み直す。[quiet] なら「読み込んでいます…」を出さない。 */
    private fun load(offset: Int, quiet: Boolean = false) {
        if (busy) return
        busy = true
        if (offset == 0 && !quiet) show(getString(R.string.releases_loading))
        worker.execute {
            val loaded = fetch(offset)
            mainExecutor.execute {
                if (isDestroyed) return@execute
                busy = false
                when (loaded) {
                    is Loaded.Ok -> {
                        ready = true
                        total = loaded.page.total
                        nextOffset = loaded.page.nextOffset
                        adapter.set(if (offset == 0) loaded.page.books else adapter.items + loaded.page.books)
                        show(if (adapter.count == 0) getString(R.string.wanted_empty) else "")
                    }
                    is Loaded.Message -> show(getString(loaded.text))
                }
                showList()
            }
        }
    }

    /** 確かめてから 1 ページ読む。画面の外の処理で呼ぶ。 */
    private fun fetch(offset: Int): Loaded {
        val api = when (val opened = Online.open(this)) {
            is Online.Opened.Ready -> opened.api
            Online.Opened.Changed -> return Loaded.Message(R.string.server_changed)
            Online.Opened.Offline -> return Loaded.Message(R.string.online_only)
        }
        val r = api.get(WantedList.listPath(offset), MAX_PAGE_BYTES)
        if (r !is ApiClient.Result.Response || !Session.isJsonOk(r.code, r.contentType)) return Loaded.Message(R.string.online_failed)
        return WantedList.parse(r.body)?.let { Loaded.Ok(it) } ?: Loaded.Message(R.string.online_failed)
    }

    private inner class WantedAdapter : BaseAdapter() {
        var items: List<WantedList.Book> = emptyList()
            private set

        fun set(list: List<WantedList.Book>) {
            items = list
            notifyDataSetChanged()
        }

        override fun getCount() = items.size
        override fun getItem(position: Int) = items[position]
        override fun getItemId(position: Int) = position.toLong()

        override fun getView(position: Int, convertView: View?, parent: ViewGroup): View {
            val view = convertView ?: BookCard.inflate(parent)
            val b = items[position]
            BookCard.bind(view, b.id, b.title.ifEmpty { getString(R.string.book_untitled) }, BookText.volume(b.volume, b.editionName))
            return view
        }
    }

    companion object {
        /** 1 ページの本文の上限(50 冊)。 */
        private const val MAX_PAGE_BYTES = 256 * 1024
    }
}

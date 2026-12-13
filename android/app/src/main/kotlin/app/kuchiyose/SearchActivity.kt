package app.kuchiyose

import android.os.Bundle
import android.view.View
import android.view.ViewGroup
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputMethodManager
import android.widget.BaseAdapter
import android.widget.Button
import android.widget.EditText
import android.widget.ListView
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import app.kuchiyose.api.ApiClient
import app.kuchiyose.api.Online
import app.kuchiyose.api.Session
import app.kuchiyose.api.TitleSearch
import app.kuchiyose.api.authorsLine
import app.kuchiyose.ui.BookText
import app.kuchiyose.ui.Screens
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 書名から検索(§14)。結果の 1 冊を「購入予定に追加」で入れる。オンラインのときだけ使える。
 * 画面に入るとき・検索と追加のたびに、連携したサーバーを新しいナンスで確かめてから呼ぶ。
 */
class SearchActivity : ComponentActivity() {
    private val worker: ExecutorService = Executors.newSingleThreadExecutor()
    private lateinit var query: EditText
    private lateinit var submit: Button
    private lateinit var message: TextView
    private val adapter = HitAdapter()

    /** 結果を出している書名(サーバーが答えた形)。追加のときに渡す。 */
    private var resultQuery = ""
    private var busy = false

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_search)
        val root = findViewById<View>(R.id.root)
        Screens.applyInsets(root)
        Screens.setJapanese(root)
        query = findViewById(R.id.query)
        submit = findViewById(R.id.submit)
        message = findViewById(R.id.message)
        findViewById<ListView>(R.id.list).adapter = adapter
        submit.setOnClickListener { search() }
        query.setOnEditorActionListener { _, action, _ ->
            if (action == EditorInfo.IME_ACTION_SEARCH) {
                search()
                true
            } else {
                false
            }
        }
        setEnabled(false)
        worker.execute {
            val opened = Online.open(this)
            mainExecutor.execute {
                if (isDestroyed) return@execute
                when (opened) {
                    is Online.Opened.Ready -> setEnabled(true)
                    Online.Opened.Changed -> show(getString(R.string.server_changed))
                    Online.Opened.Offline -> show(getString(R.string.online_only))
                }
            }
        }
    }

    override fun onDestroy() {
        worker.shutdown()
        super.onDestroy()
    }

    private fun setEnabled(on: Boolean) {
        query.isEnabled = on
        submit.isEnabled = on
    }

    private fun show(text: String) {
        message.text = text
        message.visibility = if (text.isEmpty()) View.GONE else View.VISIBLE
    }

    private fun search() {
        val q = query.text.toString().trim()
        if (q.isEmpty() || busy) return
        busy = true
        getSystemService(InputMethodManager::class.java)?.hideSoftInputFromWindow(query.windowToken, 0)
        show(getString(R.string.search_searching))
        worker.execute {
            val outcome = runSearch(q)
            mainExecutor.execute {
                if (isDestroyed) return@execute
                busy = false
                when (outcome) {
                    is Outcome.Found -> {
                        resultQuery = outcome.result.q.ifEmpty { q }
                        adapter.set(outcome.result.hits)
                        show(outcome.result.note.ifEmpty { getString(R.string.search_count, outcome.result.hits.size) })
                    }
                    is Outcome.Message -> show(getString(outcome.text))
                }
            }
        }
    }

    private sealed interface Outcome {
        class Found(val result: TitleSearch.Result) : Outcome
        class Message(val text: Int) : Outcome
    }

    /** 確かめてから検索する。画面の外の処理で呼ぶ。 */
    private fun runSearch(q: String): Outcome {
        val api = when (val opened = Online.open(this)) {
            is Online.Opened.Ready -> opened.api
            Online.Opened.Changed -> return Outcome.Message(R.string.server_changed)
            Online.Opened.Offline -> return Outcome.Message(R.string.online_only)
        }
        val r = api.get(TitleSearch.searchPath(q), MAX_RESULT_BYTES)
        if (r !is ApiClient.Result.Response) return Outcome.Message(R.string.online_failed)
        if (r.code == 503) return Outcome.Message(R.string.search_no_sources)
        if (!Session.isJsonOk(r.code, r.contentType)) return Outcome.Message(R.string.online_failed)
        return TitleSearch.parse(r.body)?.let { Outcome.Found(it) } ?: Outcome.Message(R.string.online_failed)
    }

    private fun add(hit: TitleSearch.Hit) {
        if (busy) return
        busy = true
        val q = resultQuery
        worker.execute {
            val added: Int = when (val opened = Online.open(this)) {
                is Online.Opened.Ready -> {
                    val r = opened.api.post(TitleSearch.ADD_PATH, "application/json", TitleSearch.addBody(q, hit.index).toByteArray(Charsets.UTF_8))
                    when (if (r is ApiClient.Result.Response) TitleSearch.added(r.code) else TitleSearch.Added.FAILED) {
                        TitleSearch.Added.ADDED -> R.string.search_added
                        TitleSearch.Added.SEARCH_AGAIN -> R.string.search_again
                        TitleSearch.Added.INVALID -> R.string.search_invalid
                        TitleSearch.Added.FAILED -> R.string.online_failed
                    }
                }
                Online.Opened.Changed -> R.string.server_changed
                Online.Opened.Offline -> R.string.online_only
            }
            mainExecutor.execute {
                if (isDestroyed) return@execute
                busy = false
                if (added == R.string.search_added) adapter.markAdded(hit.index)
                show(getString(added))
            }
        }
    }

    private inner class HitAdapter : BaseAdapter() {
        private var hits: List<TitleSearch.Hit> = emptyList()
        private val added = mutableSetOf<Int>()

        fun set(list: List<TitleSearch.Hit>) {
            hits = list
            added.clear()
            notifyDataSetChanged()
        }

        fun markAdded(index: Int) {
            added += index
            notifyDataSetChanged()
        }

        override fun getCount() = hits.size
        override fun getItem(position: Int) = hits[position]
        override fun getItemId(position: Int) = hits[position].index.toLong()

        override fun getView(position: Int, convertView: View?, parent: ViewGroup): View {
            val view = convertView ?: layoutInflater.inflate(R.layout.item_search_hit, parent, false).also(Screens::setJapanese)
            val h = hits[position]
            val title = h.title.ifEmpty { getString(R.string.book_untitled) }
            view.findViewById<TextView>(R.id.title).apply {
                text = title
                BookText.applyTitleFace(this, title)
            }
            setText(view.findViewById(R.id.subtitle), h.subtitle)
            setText(view.findViewById(R.id.line), listOf(
                authorsLine(h.authors),
                h.publisher,
                h.releaseDate,
                if (h.isbn.isEmpty()) "" else "ISBN " + h.isbn,
            ).filter(String::isNotEmpty).joinToString(" ・ "))
            setText(view.findViewById(R.id.check), h.checkLabel)
            view.findViewById<Button>(R.id.add).apply {
                val done = h.index in added
                isEnabled = !done
                setText(if (done) R.string.search_added_button else R.string.search_add)
                setOnClickListener { add(h) }
            }
            return view
        }

        private fun setText(v: TextView, s: String) {
            v.text = s
            v.visibility = if (s.isEmpty()) View.GONE else View.VISIBLE
        }
    }

    companion object {
        /** 結果の本文の上限(最大 20 冊)。 */
        private const val MAX_RESULT_BYTES = 256 * 1024
    }
}

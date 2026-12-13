package app.kuchiyose

import android.content.Intent
import android.graphics.Typeface
import android.os.Bundle
import android.view.View
import android.view.ViewGroup
import android.widget.BaseAdapter
import android.widget.Button
import android.widget.ListView
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import app.kuchiyose.api.ApiClient
import app.kuchiyose.api.Online
import app.kuchiyose.api.Releases
import app.kuchiyose.api.Session
import app.kuchiyose.ui.BookText
import app.kuchiyose.ui.Screens
import java.time.OffsetDateTime
import java.time.ZoneId
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 新刊(§15)。未確認と確認済みのタブで並べ、「購入予定に追加」「見送る」で答える。オンラインのときだけ使える。
 * 画面に入るとき・読み込みと答えのたびに、連携したサーバーを新しいナンスで確かめてから呼ぶ。
 */
class ReleasesActivity : ComponentActivity() {
    private val worker: ExecutorService = Executors.newSingleThreadExecutor()
    private lateinit var message: TextView
    private lateinit var list: ListView
    private lateinit var more: Button
    private val adapter = ReleaseAdapter()

    private var answered = false
    private var total = 0
    private var nextOffset: Int? = null
    private var busy = false
    private var ready = false

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_releases)
        val root = findViewById<View>(R.id.root)
        Screens.applyInsets(root)
        Screens.setJapanese(root)
        message = findViewById(R.id.message)
        list = findViewById(R.id.list)
        more = layoutInflater.inflate(R.layout.item_more, list, false) as Button
        more.setOnClickListener { nextOffset?.let { load(it) } }
        list.addFooterView(more, null, false)
        list.adapter = adapter
        list.setOnItemClickListener { _, _, position, _ ->
            val r = adapter.getItem(position)
            if (r.bookId.isNotEmpty()) {
                startActivity(Intent(this, BookActivity::class.java).putExtra(BookActivity.EXTRA_BOOK_ID, r.bookId))
            }
        }
        findViewById<TextView>(R.id.tab_unanswered).setOnClickListener { setTab(false) }
        findViewById<TextView>(R.id.tab_answered).setOnClickListener { setTab(true) }
        renderTabs()
        showList()
        load(0)
    }

    override fun onDestroy() {
        worker.shutdown()
        super.onDestroy()
    }

    private fun setTab(toAnswered: Boolean) {
        if (busy || toAnswered == answered) return
        answered = toAnswered
        renderTabs()
        adapter.set(emptyList())
        total = 0
        nextOffset = null
        show("")
        load(0)
    }

    private fun renderTabs() {
        for ((id, selected) in listOf(R.id.tab_unanswered to !answered, R.id.tab_answered to answered)) {
            findViewById<TextView>(id).apply {
                isSelected = selected
                typeface = Typeface.create(Typeface.DEFAULT, if (selected) 700 else 400, false)
            }
        }
    }

    private fun show(text: String) {
        message.text = text
        message.visibility = if (text.isEmpty()) View.GONE else View.VISIBLE
    }

    /** 並び・件数・空のときの説明・「続きを表示」を今の状態に合わせる。 */
    private fun showList() {
        findViewById<TextView>(R.id.count).text = if (ready) getString(R.string.releases_count, total) else ""
        val empty = ready && adapter.count == 0
        findViewById<View>(R.id.empty).visibility = if (empty) View.VISIBLE else View.GONE
        findViewById<TextView>(R.id.empty_title).setText(
            if (answered) R.string.releases_empty_answered_title else R.string.releases_empty_unanswered_title,
        )
        findViewById<TextView>(R.id.empty_text).setText(
            if (answered) R.string.releases_empty_answered_text else R.string.releases_empty_unanswered_text,
        )
        more.visibility = if (nextOffset != null) View.VISIBLE else View.GONE
    }

    private sealed interface Loaded {
        class Ok(val page: Releases.Page) : Loaded
        class Message(val text: Int) : Loaded
    }

    /** [offset] から 1 ページ読む。0 なら並びを読み直し、読めたら知らせに [notice] を出す。 */
    private fun load(offset: Int, notice: String = "") {
        if (busy) return
        busy = true
        val tab = answered
        if (offset == 0) show(getString(R.string.releases_loading))
        worker.execute {
            val loaded = fetch(tab, offset)
            mainExecutor.execute {
                if (isDestroyed) return@execute
                busy = false
                if (tab != answered) return@execute
                when (loaded) {
                    is Loaded.Ok -> {
                        ready = true
                        total = loaded.page.total
                        nextOffset = loaded.page.nextOffset
                        adapter.set(if (offset == 0) loaded.page.releases else adapter.items + loaded.page.releases)
                        if (offset == 0) show(notice)
                    }
                    is Loaded.Message -> show(getString(loaded.text))
                }
                showList()
            }
        }
    }

    /** 確かめてから 1 ページ読む。画面の外の処理で呼ぶ。 */
    private fun fetch(tab: Boolean, offset: Int): Loaded {
        val api = when (val opened = Online.open(this)) {
            is Online.Opened.Ready -> opened.api
            Online.Opened.Changed -> return Loaded.Message(R.string.server_changed)
            Online.Opened.Offline -> return Loaded.Message(R.string.online_only)
        }
        val r = api.get(Releases.listPath(tab, offset), MAX_PAGE_BYTES)
        if (r !is ApiClient.Result.Response || !Session.isJsonOk(r.code, r.contentType)) return Loaded.Message(R.string.online_failed)
        return Releases.parse(r.body)?.let { Loaded.Ok(it) } ?: Loaded.Message(R.string.online_failed)
    }

    /** 「購入予定に追加」([add] が true)か「見送る」。 */
    private fun answer(release: Releases.Release, add: Boolean) {
        if (busy) return
        busy = true
        val tab = answered
        worker.execute {
            var bookId = ""
            val text: Int = when (val opened = Online.open(this)) {
                is Online.Opened.Ready -> {
                    val r = opened.api.post(if (add) Releases.addPath(release.id) else Releases.declinePath(release.id))
                    val result = if (r is ApiClient.Result.Response) Releases.answer(r.code, if (add) 201 else 200) else Releases.Answer.FAILED
                    if (add && result == Releases.Answer.DONE) bookId = Releases.addedBookId((r as ApiClient.Result.Response).body)
                    when (result) {
                        Releases.Answer.DONE -> if (add) R.string.releases_added else R.string.releases_declined
                        Releases.Answer.ALREADY_ANSWERED -> R.string.releases_answered
                        Releases.Answer.GONE -> R.string.releases_gone
                        Releases.Answer.FAILED -> R.string.online_failed
                    }
                }
                Online.Opened.Changed -> R.string.server_changed
                Online.Opened.Offline -> R.string.online_only
            }
            mainExecutor.execute {
                if (isDestroyed) return@execute
                busy = false
                if (tab != answered) return@execute
                when (text) {
                    R.string.releases_added, R.string.releases_declined -> {
                        if (!tab) {
                            // 未確認のタブからは、答えた新刊を並びから外す。
                            adapter.set(adapter.items.filter { it.id != release.id })
                            total = (total - 1).coerceAtLeast(0)
                        } else {
                            adapter.set(adapter.items.map {
                                if (it.id != release.id) it else it.copy(
                                    answer = if (add) Releases.ADDED else Releases.DECLINED,
                                    answeredAt = OffsetDateTime.now().toString(),
                                    bookId = bookId,
                                )
                            })
                        }
                        show(getString(text))
                        showList()
                    }
                    R.string.releases_answered, R.string.releases_gone -> {
                        // 別の所で答えた・消えた新刊。並びを読み直す。
                        load(0, getString(text))
                    }
                    else -> show(getString(text))
                }
            }
        }
    }

    private inner class ReleaseAdapter : BaseAdapter() {
        var items: List<Releases.Release> = emptyList()
            private set

        fun set(list: List<Releases.Release>) {
            items = list
            notifyDataSetChanged()
        }

        override fun getCount() = items.size
        override fun getItem(position: Int) = items[position]
        override fun getItemId(position: Int) = items[position].id

        override fun getView(position: Int, convertView: View?, parent: ViewGroup): View {
            val view = convertView ?: layoutInflater.inflate(R.layout.item_release, parent, false).also(Screens::setJapanese)
            val r = items[position]
            val title = Releases.title(r).ifEmpty { getString(R.string.book_untitled) }
            view.findViewById<TextView>(R.id.title).apply {
                text = title
                BookText.applyTitleFace(this, title)
            }
            val answerLabel = when (r.answer) {
                Releases.ADDED -> getString(R.string.releases_answer_added)
                Releases.DECLINED -> getString(R.string.releases_answer_declined)
                else -> ""
            }
            val date = Releases.answeredDate(r.answeredAt, ZoneId.systemDefault())
            view.findViewById<TextView>(R.id.line).text = listOf(
                if (r.releaseDate.isEmpty()) getString(R.string.releases_no_date) else getString(R.string.releases_date, r.releaseDate),
                if (r.isbn.isEmpty()) "" else "ISBN " + r.isbn,
                if (answerLabel.isEmpty()) "" else answerLabel + if (date.isEmpty()) "" else "（$date）",
            ).filter(String::isNotEmpty).joinToString(" ・ ")
            // 答えていない新刊は両方、見送った新刊は「購入予定に追加」だけ。追加済みは出さない(Web と同じ)。
            val canAdd = r.answer != Releases.ADDED
            view.findViewById<View>(R.id.actions).visibility = if (canAdd) View.VISIBLE else View.GONE
            view.findViewById<Button>(R.id.add).setOnClickListener { answer(r, add = true) }
            view.findViewById<Button>(R.id.decline).apply {
                visibility = if (r.answer == Releases.UNANSWERED || r.answer.isEmpty()) View.VISIBLE else View.GONE
                setOnClickListener { answer(r, add = false) }
            }
            return view
        }
    }

    companion object {
        /** 1 ページの本文の上限(50 件)。 */
        private const val MAX_PAGE_BYTES = 256 * 1024
    }
}

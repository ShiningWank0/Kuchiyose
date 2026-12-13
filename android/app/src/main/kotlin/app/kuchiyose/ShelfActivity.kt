package app.kuchiyose

import android.app.AlertDialog
import android.content.Intent
import android.content.res.ColorStateList
import android.graphics.Typeface
import android.os.Bundle
import android.text.Editable
import android.text.SpannableStringBuilder
import android.text.Spanned
import android.text.TextWatcher
import android.text.style.ForegroundColorSpan
import android.text.style.RelativeSizeSpan
import android.view.LayoutInflater
import android.view.View
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputMethodManager
import android.widget.Button
import android.widget.CheckBox
import android.widget.EditText
import android.widget.GridView
import android.widget.ImageButton
import android.widget.LinearLayout
import android.widget.RadioGroup
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import app.kuchiyose.library.CopyBook
import app.kuchiyose.library.Ownership
import app.kuchiyose.library.Shelf
import app.kuchiyose.library.ShelfQuery
import app.kuchiyose.ui.BookCardAdapter
import app.kuchiyose.ui.Loaded
import app.kuchiyose.ui.Screens
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 本棚(§11 の APK)。端末内の蔵書データから出すので、オフラインでも使える。
 * 状態のタブ(所持・手放した)、タイトル・シリーズ・ISBN・タグでの検索、形式・読書状況・タグでの絞り込み。
 */
class ShelfActivity : ComponentActivity() {
    private val worker: ExecutorService = Executors.newSingleThreadExecutor()
    private val adapter = BookCardAdapter()
    private var loaded: Loaded? = null
    private var query = ShelfQuery()

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_shelf)
        val root = findViewById<View>(R.id.root)
        Screens.applyInsets(root)
        Screens.setJapanese(root)
        savedInstanceState?.let { query = restore(it) }

        findViewById<TextView>(R.id.tab_owned).setOnClickListener { setOwnership(Ownership.OWNED) }
        findViewById<TextView>(R.id.tab_released).setOnClickListener { setOwnership(Ownership.RELEASED) }
        findViewById<Button>(R.id.series).setOnClickListener { startActivity(Intent(this, SeriesListActivity::class.java)) }
        findViewById<ImageButton>(R.id.filter).setOnClickListener { showFilter() }

        val search = findViewById<EditText>(R.id.search)
        search.addTextChangedListener(object : TextWatcher {
            override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) = Unit
            override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) = Unit
            override fun afterTextChanged(s: Editable?) {
                query = query.copy(text = s?.toString().orEmpty())
                render()
            }
        })
        // 押すボタンは置かず、打つたびに絞り込む。Enter ではキーボードを閉じるだけ。
        search.setOnEditorActionListener { v, actionId, _ ->
            if (actionId == EditorInfo.IME_ACTION_SEARCH) {
                getSystemService(InputMethodManager::class.java).hideSoftInputFromWindow(v.windowToken, 0)
                v.clearFocus()
                true
            } else {
                false
            }
        }

        findViewById<GridView>(R.id.grid).apply {
            adapter = this@ShelfActivity.adapter
            setOnItemClickListener { _, _, position, _ -> openBook(this@ShelfActivity.adapter.getItem(position)) }
        }
    }

    override fun onResume() {
        super.onResume()
        // 戻ってきたときにも読み直す(同期で写しが変わっていることがある)。
        worker.execute {
            val l = Loaded.load(this)
            mainExecutor.execute {
                if (isDestroyed) return@execute
                loaded = l
                render()
            }
        }
    }

    override fun onDestroy() {
        worker.shutdown()
        super.onDestroy()
    }

    override fun onSaveInstanceState(outState: Bundle) {
        super.onSaveInstanceState(outState)
        outState.putString(STATE_OWNERSHIP, query.ownership.name)
        outState.putString(STATE_FORMAT, query.format.name)
        outState.putString(STATE_READ, query.read.name)
        outState.putStringArrayList(STATE_TAGS, ArrayList(query.tags))
    }

    private fun restore(b: Bundle) = ShelfQuery(
        ownership = b.getString(STATE_OWNERSHIP)?.let { runCatching { Ownership.valueOf(it) }.getOrNull() } ?: Ownership.OWNED,
        format = b.getString(STATE_FORMAT)?.let { runCatching { ShelfQuery.Format.valueOf(it) }.getOrNull() }
            ?: ShelfQuery.Format.ANY,
        read = b.getString(STATE_READ)?.let { runCatching { ShelfQuery.ReadFilter.valueOf(it) }.getOrNull() }
            ?: ShelfQuery.ReadFilter.ANY,
        tags = b.getStringArrayList(STATE_TAGS)?.toSet().orEmpty(),
    )

    private fun setOwnership(o: Ownership) {
        query = query.copy(ownership = o)
        render()
    }

    private fun openBook(b: CopyBook) {
        startActivity(Intent(this, BookActivity::class.java).putExtra(BookActivity.EXTRA_BOOK_ID, b.id))
    }

    private fun render() {
        val l = loaded ?: return
        val empty = findViewById<TextView>(R.id.empty)
        val grid = findViewById<GridView>(R.id.grid)
        val books = (l as? Loaded.Ready)?.books.orEmpty()
        setTab(findViewById(R.id.tab_owned), R.string.shelf_tab_owned, books.count { it.ownership == Ownership.OWNED },
            query.ownership == Ownership.OWNED)
        setTab(findViewById(R.id.tab_released), R.string.shelf_tab_released,
            books.count { it.ownership == Ownership.RELEASED }, query.ownership == Ownership.RELEASED)
        findViewById<ImageButton>(R.id.filter).imageTintList =
            if (query.filtered) ColorStateList.valueOf(getColor(R.color.primary)) else null

        val shown = if (l is Loaded.Ready) Shelf.filter(books, query) else emptyList()
        adapter.books = shown
        findViewById<TextView>(R.id.count).text = if (l is Loaded.Ready) getString(R.string.shelf_count, shown.size) else ""
        val message = when {
            l is Loaded.NoServer -> R.string.shelf_no_server
            l is Loaded.NotReady -> R.string.shelf_not_ready
            shown.isNotEmpty() -> null
            books.none { it.ownership == query.ownership } ->
                if (query.ownership == Ownership.OWNED) R.string.shelf_empty_owned else R.string.shelf_empty_released
            else -> R.string.shelf_no_match
        }
        empty.visibility = if (message != null) View.VISIBLE else View.GONE
        if (message != null) empty.setText(message)
        grid.visibility = if (shown.isEmpty()) View.GONE else View.VISIBLE
    }

    /** 下線のタブ。名前の横に件数を小さく補足の色で出す(和文と数字の間に空白は入れない)。 */
    private fun setTab(tab: TextView, label: Int, count: Int, selected: Boolean) {
        val s = SpannableStringBuilder(getString(label))
        if (loaded is Loaded.Ready) {
            val start = s.length
            s.append(count.toString())
            s.setSpan(RelativeSizeSpan(0.85f), start, s.length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
            s.setSpan(ForegroundColorSpan(getColor(R.color.text_muted)), start, s.length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        }
        tab.text = s
        tab.isSelected = selected
        tab.typeface = Typeface.create(Typeface.DEFAULT, if (selected) 700 else 400, false)
    }

    private fun showFilter() {
        val books = (loaded as? Loaded.Ready)?.books.orEmpty()
        val view = LayoutInflater.from(this).inflate(R.layout.dialog_filter, null)
        val format = view.findViewById<RadioGroup>(R.id.format)
        val read = view.findViewById<RadioGroup>(R.id.read)
        format.check(
            when (query.format) {
                ShelfQuery.Format.ANY -> R.id.format_any
                ShelfQuery.Format.PAPER -> R.id.format_paper
                ShelfQuery.Format.EBOOK -> R.id.format_ebook
            },
        )
        read.check(
            when (query.read) {
                ShelfQuery.ReadFilter.ANY -> R.id.read_any
                ShelfQuery.ReadFilter.UNREAD -> R.id.read_unread
                ShelfQuery.ReadFilter.READ -> R.id.read_read
            },
        )
        val tagsBox = view.findViewById<LinearLayout>(R.id.tags)
        val tags = Shelf.tagCounts(books, query.ownership).map { it.first }
        val boxes = tags.map { name ->
            CheckBox(this).apply {
                text = name
                minHeight = resources.getDimensionPixelSize(R.dimen.size_touch)
                isChecked = name in query.tags
                tagsBox.addView(this)
            }
        }
        if (tags.isEmpty()) view.findViewById<View>(R.id.tags_label).visibility = View.GONE
        Screens.setJapanese(view)

        AlertDialog.Builder(this)
            .setTitle(R.string.filter_title)
            .setView(view)
            .setPositiveButton(R.string.filter_apply) { _, _ ->
                query = query.copy(
                    format = when (format.checkedRadioButtonId) {
                        R.id.format_paper -> ShelfQuery.Format.PAPER
                        R.id.format_ebook -> ShelfQuery.Format.EBOOK
                        else -> ShelfQuery.Format.ANY
                    },
                    read = when (read.checkedRadioButtonId) {
                        R.id.read_unread -> ShelfQuery.ReadFilter.UNREAD
                        R.id.read_read -> ShelfQuery.ReadFilter.READ
                        else -> ShelfQuery.ReadFilter.ANY
                    },
                    tags = tags.filterIndexed { i, _ -> boxes[i].isChecked }.toSet(),
                )
                render()
            }
            .setNeutralButton(R.string.filter_clear) { _, _ ->
                query = query.copy(format = ShelfQuery.Format.ANY, read = ShelfQuery.ReadFilter.ANY, tags = emptySet())
                render()
            }
            .setNegativeButton(R.string.filter_cancel, null)
            .show()
    }

    private companion object {
        const val STATE_OWNERSHIP = "ownership"
        const val STATE_FORMAT = "format"
        const val STATE_READ = "read"
        const val STATE_TAGS = "tags"
    }
}

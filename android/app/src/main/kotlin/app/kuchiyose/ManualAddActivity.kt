package app.kuchiyose

import android.content.Intent
import android.os.Bundle
import android.view.View
import android.widget.Button
import android.widget.CheckBox
import android.widget.EditText
import android.widget.RadioGroup
import android.widget.ScrollView
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import app.kuchiyose.identity.ServerStore
import app.kuchiyose.isbn.IsbnInput
import app.kuchiyose.library.CopyBook
import app.kuchiyose.library.LibraryDb
import app.kuchiyose.library.SameBook
import app.kuchiyose.outbox.NewBook
import app.kuchiyose.outbox.OutboxDb
import app.kuchiyose.outbox.PendingOverlay
import app.kuchiyose.outbox.TargetOwnership
import app.kuchiyose.send.SyncEngine
import app.kuchiyose.ui.BookText
import app.kuchiyose.ui.Screens
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 手動で登録(§8・§4)。入れた本は送信待ちに貯め(OutboxDb.addManual)、送信の仕組みに送るよう頼む。オフラインでも使える。
 * 登録の前に、端末内の写しと送信待ちを見て、同じ本(同じ ISBN、ISBN が無ければ同じタイトルと巻)を持っていれば知らせ、
 * 「このまま登録する」を押したときだけ登録する(サーバーにも、分かったうえで登録したと伝える)。
 * 登録した後は「表紙を撮影」で、まだ仮の ID の本にも送信待ちの表紙を置ける。
 */
class ManualAddActivity : ComponentActivity() {
    private val worker: ExecutorService = Executors.newSingleThreadExecutor()
    private lateinit var submit: Button

    /** 「このまま登録する」を出したときの入力(ISBN・タイトル・巻)。変えたら確かめ直す。 */
    private var confirmedFor: Triple<String, String, String>? = null
    private var busy = false
    private var addedId: String? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_manual_add)
        val root = findViewById<View>(R.id.root)
        Screens.applyInsets(root)
        Screens.setJapanese(root)
        submit = findViewById(R.id.submit)
        submit.setOnClickListener { submit() }
        findViewById<Button>(R.id.cover).setOnClickListener {
            val id = addedId ?: return@setOnClickListener
            startActivity(Intent(this, CoverCaptureActivity::class.java).putExtra(CoverCaptureActivity.EXTRA_BOOK_ID, id))
        }
        findViewById<Button>(R.id.again).setOnClickListener { reset() }
    }

    override fun onDestroy() {
        worker.shutdown()
        super.onDestroy()
    }

    private fun text(id: Int): String = findViewById<EditText>(id).text.toString().trim()

    private fun checked(id: Int): Boolean = findViewById<CheckBox>(id).isChecked

    private fun showError(message: Int?) {
        findViewById<TextView>(R.id.error).apply {
            visibility = if (message == null) View.GONE else View.VISIBLE
            if (message != null) setText(message)
        }
        if (message != null) findViewById<ScrollView>(R.id.root).smoothScrollTo(0, 0)
    }

    private fun submit() {
        if (busy) return
        val title = text(R.id.title)
        val isbnText = text(R.id.isbn)
        val isbn = if (isbnText.isEmpty()) "" else IsbnInput.parse(isbnText)
        val paper = checked(R.id.paper)
        val ebook = checked(R.id.ebook)
        when {
            title.isEmpty() -> return showError(R.string.manual_error_title)
            isbn == null -> return showError(R.string.manual_error_isbn)
            !paper && !ebook -> return showError(R.string.manual_error_format)
        }
        showError(null)
        val volume = text(R.id.volume)
        val book = NewBook(
            isbn = isbn!!,
            title = title,
            series = text(R.id.series),
            volume = volume,
            editionName = text(R.id.edition),
            ownership = if (findViewById<RadioGroup>(R.id.ownership).checkedRadioButtonId == R.id.wanted) {
                TargetOwnership.WANTED
            } else {
                TargetOwnership.OWNED
            },
            formatPaper = paper,
            formatEbook = ebook,
            isRead = checked(R.id.read),
        )
        val key = Triple(isbn, title, volume)
        val allowDuplicate = confirmedFor == key
        busy = true
        worker.execute {
            val origin = ServerStore(this).load()?.origin?.value
            val result: Result = when {
                origin == null -> Result.NoServer
                !allowDuplicate -> {
                    val outbox = OutboxDb.get(this)
                    val known = PendingOverlay.apply(LibraryDb.get(this).all(origin), outbox.all(origin))
                    val same = SameBook.find(known, isbn, title, volume)
                    if (same.isNotEmpty()) Result.Same(same) else Result.Added(add(origin, book, false))
                }
                else -> Result.Added(add(origin, book, true))
            }
            mainExecutor.execute {
                if (isDestroyed) return@execute
                busy = false
                when (result) {
                    Result.NoServer -> showError(R.string.manual_no_server)
                    is Result.Same -> showSame(result.books, key)
                    is Result.Added -> showDone(result.id, title)
                }
            }
        }
    }

    private sealed interface Result {
        data object NoServer : Result
        class Same(val books: List<CopyBook>) : Result
        class Added(val id: String) : Result
    }

    /** 送信待ちに貯めて、送るよう頼む。仮の本の ID を返す。画面の外の処理で呼ぶ。 */
    private fun add(origin: String, book: NewBook, allowDuplicate: Boolean): String {
        val id = OutboxDb.get(this).addManual(origin, book, allowDuplicate)
        SyncEngine.get(this).request()
        return id
    }

    /** 登録前の確認: 同じ本を並べ、ボタンを「このまま登録する」にする。 */
    private fun showSame(books: List<CopyBook>, key: Triple<String, String, String>) {
        confirmedFor = key
        findViewById<TextView>(R.id.check_list).text = books.joinToString("\n") { b ->
            val head = listOf(BookText.title(this, b), BookText.volume(b)).filter(String::isNotEmpty).joinToString(" ")
            "・" + head + "（" + BookText.state(this, b) + "）"
        }
        findViewById<View>(R.id.check).visibility = View.VISIBLE
        submit.setText(R.string.manual_submit_anyway)
        findViewById<ScrollView>(R.id.root).smoothScrollTo(0, 0)
    }

    private fun showDone(id: String, title: String) {
        addedId = id
        findViewById<TextView>(R.id.done_text).text = getString(R.string.manual_done, title)
        findViewById<View>(R.id.done).visibility = View.VISIBLE
        findViewById<View>(R.id.form).visibility = View.GONE
        findViewById<View>(R.id.check).visibility = View.GONE
        findViewById<ScrollView>(R.id.root).smoothScrollTo(0, 0)
    }

    /** 「続けて登録」: 入力を初めの値に戻す(状態・紙は Web の手動登録と同じく所持・紙)。 */
    private fun reset() {
        addedId = null
        confirmedFor = null
        for (id in listOf(R.id.title, R.id.series, R.id.volume, R.id.edition, R.id.isbn)) findViewById<EditText>(id).setText("")
        findViewById<RadioGroup>(R.id.ownership).check(R.id.owned)
        findViewById<CheckBox>(R.id.paper).isChecked = true
        findViewById<CheckBox>(R.id.ebook).isChecked = false
        findViewById<CheckBox>(R.id.read).isChecked = false
        submit.setText(R.string.manual_submit)
        showError(null)
        findViewById<View>(R.id.done).visibility = View.GONE
        findViewById<View>(R.id.check).visibility = View.GONE
        findViewById<View>(R.id.form).visibility = View.VISIBLE
        findViewById<EditText>(R.id.title).requestFocus()
    }
}

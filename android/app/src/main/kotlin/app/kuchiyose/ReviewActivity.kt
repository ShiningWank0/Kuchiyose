package app.kuchiyose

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
import app.kuchiyose.identity.ServerStore
import app.kuchiyose.library.ChangesPage
import app.kuchiyose.library.CopyBook
import app.kuchiyose.library.LibraryDb
import app.kuchiyose.library.Ownership
import app.kuchiyose.outbox.NewBook
import app.kuchiyose.outbox.OpKind
import app.kuchiyose.outbox.OpState
import app.kuchiyose.outbox.OutboxDb
import app.kuchiyose.outbox.PendingOp
import app.kuchiyose.outbox.TargetOwnership
import app.kuchiyose.send.SyncEngine
import org.json.JSONException
import org.json.JSONObject
import java.util.Locale
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * 要確認の画面(§17.5)。送った結果がサーバーと食い違った操作を並べ、どうするかを選ぶ。
 *
 * | 結果 | 選べること |
 * |---|---|
 * | 既に登録されていた | このまま登録する(2 冊目として)/ 取り消す |
 * | Web で先に変わっていた | 両方の値を出し、端末側を採用 / サーバー側を採用 |
 * | Web で削除されていた | 登録し直す / 取り消す |
 * | 受け付けられなかった | 破棄する |
 */
class ReviewActivity : ComponentActivity() {
    private val worker: ExecutorService = Executors.newSingleThreadExecutor()

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_review)
        findViewById<View>(R.id.root).setOnApplyWindowInsetsListener { view, insets ->
            val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
            view.setPadding(bars.left, bars.top, bars.right, bars.bottom)
            insets
        }
        findViewById<Button>(R.id.close).setOnClickListener { finish() }
        load()
    }

    override fun onDestroy() {
        worker.shutdownNow()
        super.onDestroy()
    }

    /** 要確認の 1 件と、画面に出す材料。 */
    private class Item(val op: PendingOp, val status: String, val response: JSONObject?, val snapshot: CopyBook?, val target: CopyBook?)

    private fun load() {
        val origin = ServerStore(this).load()?.origin?.value ?: return finish()
        val outbox = OutboxDb.get(this)
        val library = LibraryDb.get(this)
        worker.execute {
            val items = outbox.all(origin).filter { it.state == OpState.REVIEW }.map { op ->
                val review = try {
                    JSONObject(op.review ?: "{}")
                } catch (e: JSONException) {
                    JSONObject()
                }
                val snapshot = review.optJSONObject("snapshot")?.let { parseCopy(it) }
                Item(op, review.optString("status"), review.optJSONObject("response"), snapshot, library.findById(origin, op.bookId))
            }
            mainExecutor.execute { if (!isDestroyed) render(origin, items) }
        }
    }

    private fun parseCopy(o: JSONObject): CopyBook? = try {
        ChangesPage.parseBook(o)
    } catch (e: JSONException) {
        null
    }

    private fun render(origin: String, items: List<Item>) {
        val list = findViewById<LinearLayout>(R.id.items)
        list.removeAllViews()
        findViewById<TextView>(R.id.empty).visibility = if (items.isEmpty()) View.VISIBLE else View.GONE
        val inflater = LayoutInflater.from(this)
        for (item in items) {
            val v = inflater.inflate(R.layout.item_review, list, false)
            v.findViewById<TextView>(R.id.what).text = describe(item)
            val detail = v.findViewById<TextView>(R.id.detail)
            val primary = v.findViewById<Button>(R.id.primary)
            val secondary = v.findViewById<Button>(R.id.secondary)
            val message = v.findViewById<TextView>(R.id.message)
            when (item.status) {
                "duplicate" -> {
                    message.setText(R.string.review_duplicate)
                    val n = item.response?.optJSONArray("existing")?.length() ?: 0
                    detail.text = getString(R.string.review_existing, n)
                    primary.setText(R.string.review_add_anyway)
                    primary.setOnClickListener { act { OutboxDb.get(this).resend(item.op, allowDuplicate = true) } }
                    secondary.setText(R.string.review_cancel)
                    secondary.setOnClickListener { cancel(item) }
                }
                "changed" -> {
                    message.setText(R.string.review_changed)
                    val server = item.response?.optJSONObject("book")
                    val version = server?.optInt("version", 0) ?: 0
                    detail.text = getString(R.string.review_device_value, deviceValue(item.op)) + "\n" +
                        getString(R.string.review_server_value, serverValue(item.op, server))
                    primary.setText(R.string.review_keep_device)
                    primary.isEnabled = version >= 1
                    primary.setOnClickListener { act { OutboxDb.get(this).resend(item.op, baseVersion = version) } }
                    secondary.setText(R.string.review_keep_server)
                    secondary.setOnClickListener {
                        val copy = server?.let { parseCopy(it) }
                        act {
                            copy?.let { LibraryDb.get(this).put(origin, it) }
                            OutboxDb.get(this).cancel(item.op).forEach { it.delete() }
                        }
                    }
                }
                "deleted" -> {
                    message.setText(R.string.review_deleted)
                    val again = reRegistration(item)
                    primary.setText(R.string.review_register_again)
                    primary.visibility = if (again != null) View.VISIBLE else View.GONE
                    primary.setOnClickListener {
                        again ?: return@setOnClickListener
                        act { OutboxDb.get(this).reRegister(item.op, again.first, again.second) }
                    }
                    secondary.setText(R.string.review_cancel)
                    secondary.setOnClickListener { cancel(item) }
                }
                else -> {
                    message.setText(R.string.review_rejected)
                    primary.visibility = View.GONE
                    secondary.setText(R.string.review_discard)
                    secondary.setOnClickListener { cancel(item) }
                }
            }
            detail.visibility = if (detail.text.isNullOrEmpty()) View.GONE else View.VISIBLE
            setJapanese(v)
            list.addView(v)
        }
        setJapanese(findViewById(R.id.root))
    }

    private fun cancel(item: Item) = act { OutboxDb.get(this).cancel(item.op).forEach { it.delete() } }

    /** 選んだことを画面の外で行い、数え直して送り直し、並べ直す。 */
    private fun act(block: () -> Unit) {
        worker.execute {
            block()
            mainExecutor.execute {
                if (isDestroyed) return@execute
                SyncEngine.get(this).refreshCounts()
                SyncEngine.get(this).request()
                load()
            }
        }
    }

    /** 何の操作か(1 行目)。 */
    private fun describe(item: Item): String {
        val op = item.op
        val book = item.target ?: item.snapshot
        val name = op.add?.let { a -> a.title.ifEmpty { "ISBN " + a.isbn } }
            ?: book?.let { b -> b.title.ifEmpty { b.titleNorm }.ifEmpty { if (b.isbn.isNotEmpty()) "ISBN " + b.isbn else "" } }
            ?: ""
        val kind = getString(
            when (op.kind) {
                OpKind.ADD_ISBN, OpKind.ADD_MANUAL -> R.string.review_kind_add
                OpKind.SET_OWNERSHIP -> R.string.review_kind_ownership
                OpKind.SET_READ -> R.string.review_kind_read
                OpKind.DELETE -> R.string.review_kind_delete
                OpKind.COVER -> R.string.review_kind_cover
            },
        )
        return if (name.isEmpty()) kind else getString(R.string.review_what, kind, name)
    }

    private fun deviceValue(op: PendingOp): String = when (op.kind) {
        OpKind.SET_OWNERSHIP -> ownershipLabel(op.ownership?.wire)
        OpKind.SET_READ -> getString(if (op.isRead == true) R.string.review_read else R.string.review_unread)
        OpKind.DELETE -> getString(R.string.review_kind_delete)
        else -> ""
    }

    private fun serverValue(op: PendingOp, server: JSONObject?): String {
        server ?: return ""
        return when (op.kind) {
            OpKind.SET_READ -> getString(if (server.optBoolean("is_read")) R.string.review_read else R.string.review_unread)
            else -> ownershipLabel(server.optString("ownership"))
        }
    }

    private fun ownershipLabel(wire: String?): String = getString(
        when (wire) {
            "owned" -> R.string.ownership_owned
            "wanted" -> R.string.ownership_wanted
            "released" -> R.string.ownership_released
            else -> R.string.ownership_unknown
        },
    )

    /**
     * 「登録し直す」の追加。削除されていた本の写しに、端末で行った変更を重ねて作る。
     * ISBN があれば ISBN だけの追加、無ければ写しにある項目での手入力の追加。写しが無い・表紙なら null。
     */
    private fun reRegistration(item: Item): Pair<OpKind, NewBook>? {
        val b = item.snapshot ?: return null
        val op = item.op
        if (op.kind == OpKind.COVER || op.kind.isAdd) return null
        val ownership = op.ownership ?: when (b.ownership) {
            Ownership.OWNED -> TargetOwnership.OWNED
            Ownership.RELEASED -> TargetOwnership.RELEASED
        }
        val isRead = op.isRead ?: b.isRead
        return if (b.isbn.isNotEmpty()) {
            OpKind.ADD_ISBN to NewBook(
                isbn = b.isbn, ownership = ownership, formatPaper = b.formatPaper, formatEbook = b.formatEbook,
                isRead = isRead, tags = b.tags,
            )
        } else {
            OpKind.ADD_MANUAL to NewBook(
                title = b.title.ifEmpty { b.titleNorm }, volume = b.volume, editionName = b.editionName, ownership = ownership,
                formatPaper = b.formatPaper, formatEbook = b.formatEbook, isRead = isRead, tags = b.tags,
            )
        }
    }

    private fun setJapanese(view: View) {
        if (view is TextView) view.textLocale = Locale.JAPANESE
        if (view is ViewGroup) for (i in 0 until view.childCount) setJapanese(view.getChildAt(i))
    }
}

package app.kuchiyose.ui

import android.content.Context
import android.graphics.Typeface
import android.view.LayoutInflater
import android.view.View
import android.view.ViewGroup
import android.widget.BaseAdapter
import android.widget.TextView
import app.kuchiyose.R
import app.kuchiyose.identity.ServerStore
import app.kuchiyose.library.CopyBook
import app.kuchiyose.library.LibraryDb
import app.kuchiyose.library.Ownership

/** 端末内の蔵書データを読んだ結果。 */
sealed interface Loaded {
    /** サーバーと連携していない。 */
    object NoServer : Loaded

    /** 連携したサーバーの写しを、まだ一度も取り終えていない。 */
    object NotReady : Loaded

    class Ready(val origin: String, val books: List<CopyBook>) : Loaded

    companion object {
        /** 連携したサーバーの写しを読む。画面の外の処理で呼ぶ。 */
        fun load(context: Context): Loaded {
            val origin = ServerStore(context).load()?.origin?.value ?: return NoServer
            val db = LibraryDb.get(context)
            if (!db.isReady(origin)) return NotReady
            return Ready(origin, db.all(origin))
        }
    }
}

/** 本の表し方(題名・巻・状態の 1 行)。 */
object BookText {
    /** 表示用の題名。無ければ(前のサーバーの写し・送る前の追加)探す用の形、それも無ければ「（タイトルなし）」。 */
    fun title(context: Context, b: CopyBook): String =
        b.title.ifEmpty { b.titleNorm }.ifEmpty { context.getString(R.string.book_untitled) }

    /** 巻と版の名前(「10（特装版）」)。どちらも無ければ空。 */
    fun volume(b: CopyBook): String = volume(b.volume, b.editionName)

    /** 「所持 · 紙 · 未読」。読書状況は所持している本だけ(Web の本の画面と同じ)。 */
    fun state(context: Context, b: CopyBook): String =
        state(context, b.ownership.wire, b.formatPaper, b.formatEbook, b.isRead)

    /** [ownership] はサーバーの持ち方("owned"・"wanted"・"released")。知らない値は持ち方を出さない。 */
    fun state(context: Context, ownership: String, paper: Boolean, ebook: Boolean, read: Boolean): String {
        val parts = mutableListOf<String>()
        when (ownership) {
            Ownership.OWNED.wire -> parts += context.getString(R.string.state_owned)
            Ownership.RELEASED.wire -> parts += context.getString(R.string.state_released)
            WANTED -> parts += context.getString(R.string.state_wanted)
        }
        val formats = listOfNotNull(
            context.getString(R.string.state_paper).takeIf { paper },
            context.getString(R.string.state_ebook).takeIf { ebook },
        )
        if (formats.isNotEmpty()) parts += formats.joinToString("・")
        if (ownership == Ownership.OWNED.wire) parts += context.getString(if (read) R.string.state_read else R.string.state_unread)
        return parts.joinToString(context.getString(R.string.state_separator))
    }

    /** 買う予定の本の持ち方(端末内の写しには無く、サーバーの答えにだけ出る)。 */
    const val WANTED = "wanted"

    /** 巻と版の名前(「10（特装版）」)。どちらも無ければ空。 */
    fun volume(volume: String, editionName: String): String = buildString {
        append(volume)
        if (editionName.isNotEmpty()) append('（').append(editionName).append('）')
    }

    /** 日本語の題名は明朝、そうでなければゴシック(DESIGN.md の 3.1・3.2)。 */
    fun applyTitleFace(view: TextView, title: String) {
        view.typeface = if (ClothCoverView.isJapanese(title)) Typeface.SERIF else Typeface.DEFAULT
    }
}

/** 本のカード(item_book_card)。 */
object BookCard {
    fun inflate(parent: ViewGroup): View =
        LayoutInflater.from(parent.context).inflate(R.layout.item_book_card, parent, false).also(Screens::setJapanese)

    fun bind(view: View, b: CopyBook) = bind(view, b.id, BookText.title(view.context, b), BookText.volume(b))

    /** [volume] は「10（特装版）」の形。空なら出さない。 */
    fun bind(view: View, id: String, title: String, volume: String) {
        view.findViewById<ClothCoverView>(R.id.cover).set(id, title)
        view.findViewById<TextView>(R.id.title).apply {
            text = title
            BookText.applyTitleFace(this, title)
        }
        view.findViewById<TextView>(R.id.volume).apply {
            text = volume
            visibility = if (volume.isEmpty()) View.GONE else View.VISIBLE
        }
    }
}

/** 本棚の表紙の並び。 */
class BookCardAdapter : BaseAdapter() {
    var books: List<CopyBook> = emptyList()
        set(value) {
            field = value
            notifyDataSetChanged()
        }

    override fun getCount() = books.size
    override fun getItem(position: Int) = books[position]
    override fun getItemId(position: Int) = position.toLong()

    override fun getView(position: Int, convertView: View?, parent: ViewGroup): View {
        val view = convertView ?: BookCard.inflate(parent)
        BookCard.bind(view, books[position])
        return view
    }
}

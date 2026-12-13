package app.kuchiyose.outbox

/**
 * 本の画面の状態(持ち方・形・読書状況)に、まだ送っていないその本の操作を重ねたもの。
 * 端末内の写しに無い本(購入予定の本)にも使えるよう、持ち方はサーバーの値("owned"・"wanted"・"released")で持つ。
 */
data class BookStatus(
    val ownership: String,
    val formatPaper: Boolean,
    val formatEbook: Boolean,
    val isRead: Boolean,
    /** 削除を送信待ちにした。 */
    val deleted: Boolean = false,
) {
    companion object {
        /** [base] に、[ops] のうち [bookId] の持ち方・読書状況・削除の操作を古い順に重ねる。要確認の操作も、取り消すまでは重ねる。 */
        fun apply(base: BookStatus, bookId: String, ops: List<PendingOp>): BookStatus {
            var s = base
            for (op in ops.filter { it.bookId == bookId }.sortedBy { it.seq }) {
                s = when (op.kind) {
                    OpKind.SET_OWNERSHIP -> op.ownership?.let { s.copy(ownership = it.wire) } ?: s
                    OpKind.SET_READ -> op.isRead?.let { s.copy(isRead = it) } ?: s
                    OpKind.DELETE -> s.copy(deleted = true)
                    OpKind.ADD_ISBN, OpKind.ADD_MANUAL, OpKind.COVER -> s
                }
            }
            return s
        }

        /** [bookId] の、まだ送っていない変更(持ち方・読書状況・削除)があるか。 */
        fun hasPendingChange(bookId: String, ops: List<PendingOp>): Boolean =
            ops.any { it.bookId == bookId && (it.kind == OpKind.SET_OWNERSHIP || it.kind == OpKind.SET_READ || it.kind == OpKind.DELETE) }
    }
}

/** 本の画面の操作(Web の本の画面の「主 1 つ + その他」)。 */
enum class BookAction { READ, UNREAD, OWN, CHANGE_OWNERSHIP, DELETE }

/** 主のボタン([primary]。無ければ出さない)と、「その他の操作」に並べるもの。 */
data class BookActions(val primary: BookAction?, val more: List<BookAction>) {
    companion object {
        /**
         * Web と同じ決まり: 未読の所持 → 「既読にする」、既読の所持 → 主なし(「未読に戻す」はその他)、
         * 購入予定・手放した → 「所持へ移す」。その他には、いつも「持ち方を変える」「削除」を置く。
         */
        fun of(s: BookStatus): BookActions = when {
            s.ownership == TargetOwnership.OWNED.wire && s.isRead ->
                BookActions(null, listOf(BookAction.UNREAD, BookAction.CHANGE_OWNERSHIP, BookAction.DELETE))
            s.ownership == TargetOwnership.OWNED.wire ->
                BookActions(BookAction.READ, listOf(BookAction.CHANGE_OWNERSHIP, BookAction.DELETE))
            else -> BookActions(BookAction.OWN, listOf(BookAction.CHANGE_OWNERSHIP, BookAction.DELETE))
        }
    }
}

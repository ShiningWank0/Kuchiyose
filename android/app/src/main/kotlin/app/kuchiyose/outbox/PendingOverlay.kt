package app.kuchiyose.outbox

import app.kuchiyose.library.CopyBook
import app.kuchiyose.library.Ownership

/**
 * 端末内の蔵書データ(サーバーの今の状態)に、まだ送っていない操作を重ねた見え方を作る。
 * 送る前でも、登録した本を所持として扱い、手放した・消した本はそのように扱うため。
 * 端末内の蔵書データ自体は書き替えない(取り直しで上書きされても、操作が残っている間は重ねて見せる)。
 */
object PendingOverlay {
    /** [books] に [ops] を古い順に重ねる。要確認の操作も、取り消すまでは重ねる。 */
    fun apply(books: List<CopyBook>, ops: List<PendingOp>): List<CopyBook> {
        val byId = LinkedHashMap<String, CopyBook>()
        books.forEach { byId[it.id] = it }
        for (op in ops.sortedBy { it.seq }) {
            when (op.kind) {
                OpKind.ADD_ISBN, OpKind.ADD_MANUAL -> {
                    val a = op.add ?: continue
                    val ownership = copyOwnership(a.ownership) ?: continue
                    // 形の印が両方無ければ、サーバーは紙として登録する。
                    val paper = a.formatPaper || !a.formatEbook
                    byId[op.bookId] = CopyBook(
                        id = op.bookId, isbn = a.isbn, title = a.title, series = "", titleNorm = "", seriesNorm = "",
                        volume = a.volume, editionName = "",
                        ownership = ownership, formatPaper = paper, formatEbook = a.formatEbook, isRead = a.isRead,
                        tags = emptyList(), version = 0,
                    )
                }
                OpKind.SET_OWNERSHIP -> {
                    val b = byId[op.bookId] ?: continue
                    val ownership = copyOwnership(op.ownership ?: continue)
                    if (ownership == null) byId.remove(op.bookId) else byId[op.bookId] = b.copy(ownership = ownership)
                }
                OpKind.SET_READ -> {
                    val b = byId[op.bookId] ?: continue
                    byId[op.bookId] = b.copy(isRead = op.isRead ?: continue)
                }
                OpKind.DELETE -> byId.remove(op.bookId)
                OpKind.COVER -> Unit
            }
        }
        return byId.values.toList()
    }

    /** 端末内の蔵書データに持つ持ち方。買う予定は持たないので null。 */
    private fun copyOwnership(o: TargetOwnership): Ownership? = when (o) {
        TargetOwnership.OWNED -> Ownership.OWNED
        TargetOwnership.RELEASED -> Ownership.RELEASED
        TargetOwnership.WANTED -> null
    }
}

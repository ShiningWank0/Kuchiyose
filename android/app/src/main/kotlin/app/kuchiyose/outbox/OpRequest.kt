package app.kuchiyose.outbox

/** 貯めた操作から、POST /api/sync/operations の本文を作る(§17.4)。表紙は別の道で送る。 */
object OpRequest {
    /** サーバーが受け取る本文の上限(64KB)より少し小さく。これを超える操作は貯めない。 */
    const val MAX_BODY_CHARS = 60 * 1024

    fun body(op: PendingOp): String {
        require(op.kind != OpKind.COVER) { "covers are sent to /api/sync/covers" }
        // 追加は仮の ID のまま送れる(本の ID はサーバーが作る)。仮の ID の本への変更は、追加が反映されるまで送れない。
        require(op.kind.isAdd || !op.provisional) { "the book has not been added yet" }
        val j = JsonText().string("op_id", op.opId).string("kind", op.kind.wire)
        if (op.kind.isAdd) {
            if (op.allowDuplicate) j.bool("allow_duplicate", true)
            j.raw("book", requireNotNull(op.bookJson))
        } else {
            j.string("book_id", op.bookId).number("base_version", requireNotNull(op.baseVersion).toLong())
        }
        op.ownership?.let { j.string("ownership", it.wire) }
        op.isRead?.let { j.bool("is_read", it) }
        return j.build()
    }

    /** 表紙を送る道。op_id と book_id は UUID(小文字の英数字と「-」)なので、そのまま URL に入る。 */
    fun coverPath(op: PendingOp): String {
        require(op.kind == OpKind.COVER && !op.provisional)
        require(Uuid.isUuid(op.opId) && Uuid.isUuid(op.bookId))
        return "/api/sync/covers?op_id=${op.opId}&book_id=${op.bookId}"
    }
}

object Uuid {
    private val RE = Regex("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

    fun isUuid(s: String): Boolean = RE.matches(s)

    /** 端末で操作と仮の本の ID を作る(UUID の 4 版、小文字)。 */
    fun random(): String = java.util.UUID.randomUUID().toString()
}

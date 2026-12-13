package app.kuchiyose.outbox

/** 貯める操作の種類(§17.1)。[wire] はサーバーの `kind`。表紙は別の道(POST /api/sync/covers)で送る。 */
enum class OpKind(val wire: String) {
    ADD_ISBN("add_isbn"),
    ADD_MANUAL("add_manual"),
    SET_OWNERSHIP("set_ownership"),
    SET_READ("set_read"),
    DELETE("delete"),
    COVER("cover"),
    ;

    val isAdd: Boolean get() = this == ADD_ISBN || this == ADD_MANUAL

    companion object {
        fun fromWire(s: String): OpKind? = entries.firstOrNull { it.wire == s }
    }
}

/** 操作で決める持ち方。端末内の蔵書データと違い、買う予定も選べる。 */
enum class TargetOwnership(val wire: String) {
    OWNED("owned"),
    WANTED("wanted"),
    RELEASED("released"),
    ;

    companion object {
        fun fromWire(s: String): TargetOwnership? = entries.firstOrNull { it.wire == s }
    }
}

/** 貯めた操作の状態。REVIEW は、送った結果が食い違い「要確認」に入ったもの(§17.5)。 */
enum class OpState { PENDING, REVIEW }

/** 追加の本のうち、端末で使う分の写し(画面の上で、送る前の本を所持として扱うため)。 */
data class AddSummary(
    val isbn: String,
    val title: String,
    val volume: String,
    val ownership: TargetOwnership,
    val formatPaper: Boolean,
    val formatEbook: Boolean,
    val isRead: Boolean,
)

/** 貯めた操作 1 件。 */
data class PendingOp(
    /** 貯めた順。小さいほど古い。 */
    val seq: Long,
    /** 端末で作った UUID。送り直すときは同じ値を使う。 */
    val opId: String,
    /** どのサーバーへの操作か(連携したオリジン)。 */
    val origin: String,
    val kind: OpKind,
    /** 対象の本。追加では、端末で作った仮の ID。 */
    val bookId: String,
    /** [bookId] が、まだ反映されていない追加の仮の ID か。追加そのものは送れるが、その本への変更・表紙は追加が先。 */
    val provisional: Boolean,
    /** 変更・削除で、端末が知っていた版。仮の ID の間は null。 */
    val baseVersion: Int?,
    val allowDuplicate: Boolean,
    /** 追加の本の JSON(`book` の中身)。追加のときだけ。 */
    val bookJson: String?,
    val add: AddSummary?,
    val ownership: TargetOwnership?,
    val isRead: Boolean?,
    /** 表紙の画像のファイル名(表紙を置くフォルダーの中)。表紙のときだけ。 */
    val coverFile: String?,
    /** 送る量の目安(文字の本文か、画像の大きさ)。 */
    val bytes: Long,
    val state: OpState,
    /** 要確認のときの、サーバーの答え(JSON)。 */
    val review: String?,
    val createdAt: Long,
)

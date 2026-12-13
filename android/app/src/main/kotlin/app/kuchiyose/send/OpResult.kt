package app.kuchiyose.send

import app.kuchiyose.library.ChangesPage
import app.kuchiyose.library.CopyBook
import org.json.JSONException
import org.json.JSONObject

/** 操作 1 件を送った結果(PR #38 の表の `status`)。 */
class OpResult(
    val status: Status,
    val bookId: String?,
    /** 結果の本の版(買う予定の本でも入る)。 */
    val bookVersion: Int?,
    /** 結果の本(写しの形)。買う予定の本・本の無い結果なら null。 */
    val copy: CopyBook?,
    /** 結果の本の持ち方(`owned`・`wanted`・`released`)。 */
    val bookOwnership: String?,
    /** 追加で、同じ ISBN の買う予定の本を持っている本へ移した(新しい本は作っていない)。 */
    val movedFromWanted: Boolean = false,
) {
    enum class Status(val wire: String) {
        APPLIED("applied"),
        DUPLICATE("duplicate"),
        CHANGED("changed"),
        DELETED("deleted"),
        REJECTED("rejected"),
    }

    companion object {
        /** 答えを読む。形が違う・送った操作の ID と違えば null。 */
        fun parse(body: String, opId: String): OpResult? = try {
            val o = JSONObject(body)
            if (o.getString("op_id") != opId) return null
            val status = Status.entries.firstOrNull { it.wire == o.getString("status") } ?: return null
            val book = o.optJSONObject("book")
            OpResult(
                status = status,
                bookId = o.optString("book_id", "").takeIf { ChangesPage.isId(it) },
                bookVersion = book?.optInt("version", 0)?.takeIf { it >= 1 },
                copy = book?.let { ChangesPage.parseBook(it) },
                bookOwnership = book?.optString("ownership", "")?.takeIf { it.isNotEmpty() },
                movedFromWanted = o.optBoolean("moved_from_wanted", false),
            )
        } catch (e: JSONException) {
            null
        }
    }
}

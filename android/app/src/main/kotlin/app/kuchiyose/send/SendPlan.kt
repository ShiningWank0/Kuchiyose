package app.kuchiyose.send

import app.kuchiyose.outbox.OpKind
import app.kuchiyose.outbox.OpState
import app.kuchiyose.outbox.PendingOp

/** 貯めた操作のうち、何をどの順で送るかを決める(§17.3・§17.4)。 */
object SendPlan {
    /** 送る量(件数とおおよその大きさ)。 */
    data class Amount(val count: Int = 0, val bytes: Long = 0) {
        operator fun plus(op: PendingOp) = Amount(count + 1, bytes + op.bytes)
    }

    data class Summary(val text: Amount, val image: Amount) {
        val isEmpty: Boolean get() = text.count == 0 && image.count == 0
        fun of(data: DataKind) = if (data == DataKind.TEXT) text else image
    }

    fun dataOf(op: PendingOp): DataKind = if (op.kind == OpKind.COVER) DataKind.IMAGE else DataKind.TEXT

    /**
     * 送る候補(要確認ではない操作のうち、同じ本の要確認の操作より後でないもの)を古い順に返す。
     * 要確認の操作のある本は、その後の操作を送らずに待たせる(答えを決めるまで、版や ID が決まらないため)。
     */
    fun candidates(ops: List<PendingOp>): List<PendingOp> {
        val blocked = HashSet<String>()
        val out = ArrayList<PendingOp>()
        for (op in ops.sortedBy { it.seq }) {
            when {
                op.state == OpState.REVIEW -> blocked.add(op.bookId)
                op.bookId in blocked -> Unit
                else -> out.add(op)
            }
        }
        return out
    }

    /**
     * 次に送る 1 件。[allowed] のデータの種類だけを選ぶ。文字のデータを画像より先に送る。
     * 追加そのものは仮の ID のまま送る。まだ追加が反映されていない本(仮の ID)への変更・表紙は飛ばす。
     */
    fun next(ops: List<PendingOp>, allowed: Set<DataKind>): PendingOp? {
        val ready = candidates(ops).filter { it.kind.isAdd || !it.provisional }
        if (DataKind.TEXT in allowed) ready.firstOrNull { dataOf(it) == DataKind.TEXT }?.let { return it }
        if (DataKind.IMAGE in allowed) ready.firstOrNull { dataOf(it) == DataKind.IMAGE }?.let { return it }
        return null
    }

    /** 送る候補の量(仮の ID の操作も、追加の後に同じ回で送るので含める)。 */
    fun summary(ops: List<PendingOp>): Summary {
        var text = Amount()
        var image = Amount()
        for (op in candidates(ops)) {
            if (dataOf(op) == DataKind.TEXT) text += op else image += op
        }
        return Summary(text, image)
    }

    /** 回線の種類と設定から、自動で送るデータと、確かめてから送るデータを決める(§17.3)。 */
    data class Decision(val auto: Set<DataKind>, val confirm: Set<DataKind>)

    fun decide(network: NetworkKind?, mode: (NetworkKind, DataKind) -> SendMode): Decision {
        if (network == null) return Decision(emptySet(), emptySet())
        val auto = DataKind.entries.filter { mode(network, it) == SendMode.AUTO }.toSet()
        val confirm = DataKind.entries.filter { mode(network, it) == SendMode.CONFIRM }.toSet()
        return Decision(auto, confirm)
    }
}

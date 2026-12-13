package app.kuchiyose.outbox

/** 本の画面で操作を貯めるときに、元にする版(base_version)をどこから取るか。 */
sealed interface BaseVersion {
    /** この版で貯める。 */
    data class Use(val version: Int) : BaseVersion

    /** サーバーの本(GET /api/books/{id})を取り直して、その版で貯める。 */
    data object Refetch : BaseVersion

    /** 版が分からないので貯めない。 */
    data object Unknown : BaseVersion

    companion object {
        /**
         * - 写しにある本は、貯める直前に引き直した写しの版([copyVersion])。送った操作の結果は送信の仕組みが写しに入れるので、
         *   画面を開いたまま 2 回目を押しても古い版にならない。送る前の追加の本の 0 もそのまま(仮の ID の間は使われない)。
         * - 写しに無い本(購入予定の本)は、画面が持つサーバーの版([serverVersion])。ただし、送っていないその本の操作が無く
         *   ([hasPendingOps] が false)、この画面で前に操作を貯めた([sentBefore])ときは、送ったことで版が進んでいるので取り直す。
         *   送っていない操作があれば、送ったときに後の操作の版が付け替わるので、今の版のままでよい。
         */
        fun choose(copyVersion: Int?, serverVersion: Int?, hasPendingOps: Boolean, sentBefore: Boolean): BaseVersion = when {
            copyVersion != null -> Use(copyVersion)
            serverVersion == null || serverVersion < 1 -> Unknown
            !hasPendingOps && sentBefore -> Refetch
            else -> Use(serverVersion)
        }
    }
}

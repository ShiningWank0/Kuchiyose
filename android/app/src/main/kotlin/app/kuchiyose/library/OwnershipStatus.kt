package app.kuchiyose.library

/**
 * 確認モードの結果(§10)。上ほど優先。
 *
 * 「別の版を所持しています」(§13)は、ここでは出さない。別の版かどうかは、読んだ本のシリーズと巻
 * (または読みと最初の著者)で比べるが、端末内の蔵書データにない ISBN の本は、その情報を端末で持たないため。
 */
enum class OwnershipStatus {
    OWNED_PAPER,
    OWNED_EBOOK,
    PREVIOUSLY_OWNED,
    NOT_OWNED,
    ;

    companion object {
        /** 同じ ISBN の本(端末内の蔵書データから引いたもの)から、結果を決める。サーバーの判定と同じ順。 */
        fun of(sameIsbn: List<CopyBook>): OwnershipStatus = when {
            sameIsbn.any { it.ownership == Ownership.OWNED && it.formatPaper } -> OWNED_PAPER
            sameIsbn.any { it.ownership == Ownership.OWNED && it.formatEbook } -> OWNED_EBOOK
            sameIsbn.any { it.ownership == Ownership.RELEASED } -> PREVIOUSLY_OWNED
            else -> NOT_OWNED
        }
    }
}

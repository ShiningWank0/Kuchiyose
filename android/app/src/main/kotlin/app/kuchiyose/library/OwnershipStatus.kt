package app.kuchiyose.library

/**
 * 確認モードの結果(§10)。上ほど優先。[wire] はサーバーの確認の API(`GET /api/check`)の `status`。
 *
 * 「別の版を所持しています」(§13)は、サーバーの確認の API だけが出す。別の版かどうかは、読んだ本のシリーズと巻
 * (または読みと最初の著者)で比べるが、端末内の蔵書データにない ISBN の本は、その情報を端末で持たないため。
 * 端末の判定([of])は、オフラインのときに使う。
 */
enum class OwnershipStatus(val wire: String) {
    OWNED_PAPER("owned_paper"),
    OWNED_EBOOK("owned_ebook"),
    OTHER_EDITION("other_edition"),
    PREVIOUSLY_OWNED("previously_owned"),
    NOT_OWNED("not_owned"),
    ;

    companion object {
        fun fromWire(s: String): OwnershipStatus? = entries.firstOrNull { it.wire == s }

        /** 同じ ISBN の本(端末内の蔵書データから引いたもの)から、結果を決める。サーバーの判定と同じ順。 */
        fun of(sameIsbn: List<CopyBook>): OwnershipStatus = when {
            sameIsbn.any { it.ownership == Ownership.OWNED && it.formatPaper } -> OWNED_PAPER
            sameIsbn.any { it.ownership == Ownership.OWNED && it.formatEbook } -> OWNED_EBOOK
            sameIsbn.any { it.ownership == Ownership.RELEASED } -> PREVIOUSLY_OWNED
            else -> NOT_OWNED
        }
    }
}

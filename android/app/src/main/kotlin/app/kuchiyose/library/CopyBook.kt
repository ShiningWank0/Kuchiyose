package app.kuchiyose.library

/**
 * 端末内の蔵書データの 1 冊(§17.6)。持ち方が「持っている」「手放した」の本だけを持つ。
 * 項目はサーバーの GET /api/sync/changes の `books` の 1 件と同じ。
 */
data class CopyBook(
    val id: String,
    /** ISBN-13。無ければ空。 */
    val isbn: String,
    /** 表示用の題名(整える前の形)。前のサーバーからは来ないので空のことがある。 */
    val title: String,
    /** 表示用のシリーズ名(整える前の形)。無ければ空。 */
    val series: String,
    /** 探す用に整えた題名。 */
    val titleNorm: String,
    /** 比べる用に整えたシリーズ名(シリーズをまとめる鍵)。 */
    val seriesNorm: String,
    val volume: String,
    val editionName: String,
    val ownership: Ownership,
    val formatPaper: Boolean,
    val formatEbook: Boolean,
    val isRead: Boolean,
    val tags: List<String>,
    val version: Int,
)

/** 持ち方。買う予定の本は端末内に持たないので、ここには無い。 */
enum class Ownership(val wire: String) {
    OWNED("owned"),
    RELEASED("released"),
    ;

    companion object {
        fun fromWire(s: String): Ownership? = entries.firstOrNull { it.wire == s }
    }
}

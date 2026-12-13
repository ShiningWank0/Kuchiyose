package app.kuchiyose.library

import app.kuchiyose.text.Normalize

/** 1 つのシリーズの所持している巻と未所持の巻(§12)。 */
class SeriesSummary(
    /** 整えたシリーズ名(端末内の蔵書データの series_norm)。シリーズをまとめ、指すのに使う。 */
    val key: String,
    /** 表に出すシリーズ名(整える前の形)。どの本にも無ければ [key]。 */
    val name: String,
    /** 所持している本。数字の巻は番号の順、数字でない巻はその後に表記の順。 */
    val books: List<CopyBook>,
    /** 所持している最大の巻。数字の巻が無ければ 0。 */
    val ownedMax: Int,
    /** 1 巻から [ownedMax] と知っている最新の巻の大きいほうまでの、所持していない巻。小さい順に [SeriesShelf.MAX_MISSING] 個まで。 */
    val missing: List<Int>,
    /** [missing] に入れきれなかった、所持していない巻の数。 */
    val missingMore: Int,
)

/**
 * 端末内の蔵書データから、シリーズと未所持の巻を作る(§12 の APK。オフラインでも見られる)。
 * サーバーの internal/books/series.go と同じ数え方。未所持の巻は、1 巻から「所持している最大の巻」と
 * 「知っている最新の巻」(新刊の一覧で見つけた巻。端末に置いたもの。LibraryDb.seriesLatest)の大きいほうまでで数える。
 * 所持している最大の巻は、所持している(owned)本だけで数える。
 */
object SeriesShelf {
    /** サーバーの MaxMissing と同じ。 */
    const val MAX_MISSING = 300

    /**
     * 所持している本のあるシリーズを、表に出す名前(探す用の形)の順に返す(サーバーの AllSeries と同じ)。
     * [latest] は知っている最新の巻(整えたシリーズ名 → 巻)。無いシリーズは 0。
     */
    fun all(books: List<CopyBook>, latest: Map<String, Int> = emptyMap()): List<SeriesSummary> =
        books.filter { it.ownership == Ownership.OWNED && it.seriesNorm.isNotEmpty() }
            .groupBy { it.seriesNorm }
            .map { (key, bs) -> summary(key, bs, latest[key] ?: 0) }
            .sortedWith(compareBy<SeriesSummary> { Normalize.search(it.name) }.thenBy { it.key })

    /** シリーズ [key] を返す。所持している本が無ければ null。 */
    fun byKey(books: List<CopyBook>, key: String, latest: Map<String, Int> = emptyMap()): SeriesSummary? {
        if (key.isEmpty()) return null
        val bs = books.filter { it.ownership == Ownership.OWNED && it.seriesNorm == key }
        return if (bs.isEmpty()) null else summary(key, bs, latest[key] ?: 0)
    }

    private fun summary(key: String, bs: List<CopyBook>, knownLatest: Int): SeriesSummary {
        val numbers = bs.mapNotNull { Normalize.volumeNumber(it.volume) }.toSet()
        val ownedMax = numbers.maxOrNull() ?: 0
        val (missing, more) = missingVolumes(numbers, maxOf(ownedMax, knownLatest))
        val sorted = sortVolumes(bs)
        return SeriesSummary(key, nameOf(key, sorted), sorted, ownedMax, missing, more)
    }

    /**
     * 表に出す名前。巻の順で最初の、シリーズ名のある本のもの。
     * (サーバーは最後に変えた本の名前を使うが、写しは変えた日時を持たないので、巻の順で決める。)
     */
    internal fun nameOf(key: String, sorted: List<CopyBook>): String =
        sorted.firstOrNull { it.series.isNotEmpty() }?.series ?: key

    /** 1 巻から [upTo] までのうち [owned] に無い巻を、小さい順に [MAX_MISSING] 個までと、入れきれなかった数。 */
    internal fun missingVolumes(owned: Set<Int>, upTo: Int): Pair<List<Int>, Int> {
        val m = mutableListOf<Int>()
        var more = 0
        for (i in 1..upTo) {
            if (i in owned) continue
            if (m.size < MAX_MISSING) m += i else more++
        }
        return m to more
    }

    /** 数字の巻を番号の順に、数字でない巻をその後に表記の順に。同じなら ID の順。 */
    internal fun sortVolumes(bs: List<CopyBook>): List<CopyBook> =
        bs.sortedWith(
            compareBy<CopyBook> { Normalize.volumeNumber(it.volume) ?: Int.MAX_VALUE }
                .thenBy { Normalize.search(it.volume) }
                .thenBy { it.id },
        )
}

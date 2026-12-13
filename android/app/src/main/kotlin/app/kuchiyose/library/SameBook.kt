package app.kuchiyose.library

import app.kuchiyose.text.Normalize

/**
 * 手入力で登録する前に、同じ本を既に持っていないかを見る(サーバーの送信の duplicate と同じ考え。§8・§17.5)。
 * 比べる相手は、端末内の写しに送信待ちの操作を重ねたもの(持っている・手放した本。購入予定の本は写しに無いので比べない)。
 */
object SameBook {
    /** 返す冊数の上限(サーバーと同じ)。 */
    const val MAX = 20

    /**
     * ISBN([isbn13]。空でなければ)が同じ本。ISBN が無ければ、整えたタイトルが同じで巻も同じ本。
     * 送信待ちの追加の本は整えたタイトルを持たないので、表示用のタイトルを整えて比べる。
     */
    fun find(books: List<CopyBook>, isbn13: String, title: String, volume: String): List<CopyBook> {
        if (isbn13.isNotEmpty()) return books.filter { it.isbn == isbn13 }.take(MAX)
        val t = Normalize.search(title)
        if (t.isEmpty()) return emptyList()
        return books.filter { it.titleNorm.ifEmpty { Normalize.search(it.title) } == t && Normalize.sameVolume(it.volume, volume) }
            .take(MAX)
    }
}

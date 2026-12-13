package app.kuchiyose.isbn

/**
 * バーコードで読んだ EAN-13 を、本の ISBN として受け付けるかを決める。
 *
 * - 受け付けるのは、978・979 で始まり、チェックディジットの合う 13 桁だけ。
 * - 日本の本の 2 段目のバーコード(191・192 で始まる書籍 JAN)は、ISBN ではないので捨て、
 *   1 段目を読むよう促すために見分ける。
 */
object Isbn {
    /** 読んだ値の見分け。 */
    sealed interface Read {
        /** 本の ISBN(13 桁)。 */
        data class Book(val isbn13: String) : Read

        /** 2 段目の書籍 JAN。 */
        data object SecondRow : Read

        /** それ以外(本でないもの・チェックディジットの合わないもの)。 */
        data object Other : Read
    }

    fun classify(value: String): Read {
        if (value.length != 13 || !value.all { it in '0'..'9' }) return Read.Other
        return when {
            value.startsWith("191") || value.startsWith("192") -> Read.SecondRow
            (value.startsWith("978") || value.startsWith("979")) && checkDigitOk(value) -> Read.Book(value)
            else -> Read.Other
        }
    }

    /** EAN-13 のチェックディジット(奇数桁に 1、偶数桁に 3 を掛けた和が 10 の倍数になる)。 */
    internal fun checkDigitOk(digits: String): Boolean =
        digits.foldIndexed(0) { i, sum, c -> sum + (c - '0') * (if (i % 2 == 0) 1 else 3) } % 10 == 0
}

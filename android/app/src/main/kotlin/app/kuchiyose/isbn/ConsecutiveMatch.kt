package app.kuchiyose.isbn

/**
 * 読み違いを防ぐため、続けて 2 回同じ ISBN が読めたときだけ採る。
 *
 * - 数えるのは ISBN が読めたときだけ。何も読めなかった 1 枚は数えない(手ぶれで途切れても続けて数える)。
 * - 別の ISBN が読めたら、そこから数え直す。
 * - 採った ISBN は、別の ISBN を採るまで、写り続けていても 2 度は返さない(同じ本を何度も出さないため)。
 */
class ConsecutiveMatch(private val required: Int = 2) {
    private var candidate: String? = null
    private var count = 0
    private var accepted: String? = null

    /** 読めた ISBN を渡す。採ったときだけ、その ISBN を返す。 */
    fun offer(isbn13: String): String? {
        if (isbn13 == candidate) count++ else {
            candidate = isbn13
            count = 1
        }
        if (count < required || isbn13 == accepted) return null
        accepted = isbn13
        return isbn13
    }
}

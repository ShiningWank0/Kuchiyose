package app.kuchiyose.identity

/**
 * 登録コード。Web の設定画面に 4 文字ずつ "-" で区切って出る 20 文字。
 * 区切りと空白を除き、英字を大文字にそろえてから使う(サーバーの internal/identity/pairing.go と同じ文字)。
 */
object PairingCode {
    const val ALPHABET = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
    const val LENGTH = 20

    /** 入れた値をそろえる。決まりに合わなければ [PairingCodeException]。 */
    fun normalize(input: String): String {
        val s = input.filterNot { it == '-' || it.isWhitespace() }.uppercase()
        if (s.length != LENGTH) throw PairingCodeException(PairingCodeException.Reason.LENGTH)
        if (!s.all { it in ALPHABET }) throw PairingCodeException(PairingCodeException.Reason.CHARACTERS)
        return s
    }
}

/** 登録コードが決まりに合わないとき。 */
class PairingCodeException(val reason: Reason) : IllegalArgumentException(reason.name) {
    enum class Reason { LENGTH, CHARACTERS }
}

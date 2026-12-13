package app.kuchiyose.identity

/**
 * Web版の「Androidアプリ連携」に出る QR コードの中身を分ける。
 *
 * 中身は `kuchiyose-pair-v1 <オリジン> <区切りなしの登録コード>`(半角の空白 1 つで区切る)。
 * ここでは形だけを見る。アドレスとコードは、手で入れたときと同じ [Origin.parse] と
 * [PairingCode.normalize] で確かめ、そのあと今の登録の流れ(署名と登録の証明の確かめ)を通す。
 * 読んだ値はそれだけでは信じない。
 */
object PairingQr {
    const val PREFIX = "kuchiyose-pair-v1"

    /** QR から取り出したアドレスと登録コード(まだ確かめていない文字列)。 */
    data class Pieces(val address: String, val code: String)

    /** 形が合えば [Pieces] を、合わなければ null を返す。 */
    fun parse(text: String): Pieces? {
        val parts = text.split(' ')
        if (parts.size != 3 || parts[0] != PREFIX) return null
        val (_, address, code) = parts
        if (address.isEmpty() || code.isEmpty()) return null
        return Pieces(address, code)
    }
}

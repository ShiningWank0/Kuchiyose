package app.kuchiyose.identity

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class PairingQrTest {
    @Test
    fun splitsTheServerText() {
        // サーバーの internal/server/pairqr_test.go の TestPairQRText と同じ値。
        val pieces = PairingQr.parse("kuchiyose-pair-v1 https://books.example.com ABCDEFGHJKMNPQRSTVWX")
        assertEquals(PairingQr.Pieces("https://books.example.com", "ABCDEFGHJKMNPQRSTVWX"), pieces)
    }

    @Test
    fun piecesGoThroughTheManualInputRules() {
        val pieces = PairingQr.parse("kuchiyose-pair-v1 https://books.example.com ABCDEFGHJKMNPQRSTVWX")!!
        assertEquals("https://books.example.com", Origin.parse(pieces.address).value)
        assertEquals("ABCDEFGHJKMNPQRSTVWX", PairingCode.normalize(pieces.code))
    }

    @Test
    fun rejectsOtherShapes() {
        listOf(
            "",
            "kuchiyose-pair-v1",
            "kuchiyose-pair-v1 https://books.example.com",
            "kuchiyose-pair-v1 https://books.example.com ABCDEFGHJKMNPQRSTVWX extra",
            "kuchiyose-pair-v2 https://books.example.com ABCDEFGHJKMNPQRSTVWX",
            "KUCHIYOSE-PAIR-V1 https://books.example.com ABCDEFGHJKMNPQRSTVWX",
            "kuchiyose-identity-v1 https://books.example.com ABCDEFGHJKMNPQRSTVWX",
            "kuchiyose-pair-v1  https://books.example.com ABCDEFGHJKMNPQRSTVWX",
            " kuchiyose-pair-v1 https://books.example.com ABCDEFGHJKMNPQRSTVWX",
            "kuchiyose-pair-v1 https://books.example.com ABCDEFGHJKMNPQRSTVWX ",
            "kuchiyose-pair-v1\thttps://books.example.com\tABCDEFGHJKMNPQRSTVWX",
            "kuchiyose-pair-v1 https://books.example.com\nABCDEFGHJKMNPQRSTVWX",
            "https://books.example.com/?code=ABCDEFGHJKMNPQRSTVWX",
        ).forEach { assertNull(it, PairingQr.parse(it)) }
    }

    @Test
    fun badAddressOrCodeIsLeftToTheManualInputRules() {
        // 形は合うが、アドレスやコードが正しくないものは、手入力と同じ確かめで断る。
        val http = PairingQr.parse("kuchiyose-pair-v1 http://books.example.com ABCDEFGHJKMNPQRSTVWX")!!
        assertEquals(
            OriginException.Reason.NOT_HTTPS,
            runCatching { Origin.parse(http.address) }.exceptionOrNull().let { (it as OriginException).reason },
        )
        val path = PairingQr.parse("kuchiyose-pair-v1 https://books.example.com/x ABCDEFGHJKMNPQRSTVWX")!!
        assertEquals(
            OriginException.Reason.NOT_HOST_ONLY,
            runCatching { Origin.parse(path.address) }.exceptionOrNull().let { (it as OriginException).reason },
        )
        val shortCode = PairingQr.parse("kuchiyose-pair-v1 https://books.example.com ABCDEFGHJK")!!
        assertEquals(
            PairingCodeException.Reason.LENGTH,
            runCatching { PairingCode.normalize(shortCode.code) }.exceptionOrNull().let { (it as PairingCodeException).reason },
        )
        val badChar = PairingQr.parse("kuchiyose-pair-v1 https://books.example.com ABCDEFGHJKMNPQRSTVWU")!!
        assertEquals(
            PairingCodeException.Reason.CHARACTERS,
            runCatching { PairingCode.normalize(badChar.code) }.exceptionOrNull().let { (it as PairingCodeException).reason },
        )
    }
}

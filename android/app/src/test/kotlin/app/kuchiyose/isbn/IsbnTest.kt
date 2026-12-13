package app.kuchiyose.isbn

import org.junit.Assert.assertEquals
import org.junit.Test

class IsbnTest {
    @Test
    fun acceptsIsbn978And979() {
        assertEquals(Isbn.Read.Book("9784088820798"), Isbn.classify("9784088820798"))
        assertEquals(Isbn.Read.Book("9791090636071"), Isbn.classify("9791090636071"))
        assertEquals(Isbn.Read.Book("9780000000002"), Isbn.classify("9780000000002"))
    }

    @Test
    fun rejectsAWrongCheckDigit() {
        assertEquals(Isbn.Read.Other, Isbn.classify("9784088820797"))
        assertEquals(Isbn.Read.Other, Isbn.classify("9791090636070"))
    }

    @Test
    fun recognizesTheSecondRow() {
        // 書籍 JAN は ISBN ではないので、チェックディジットに関わらず 2 段目として扱う。
        assertEquals(Isbn.Read.SecondRow, Isbn.classify("1920979006003"))
        assertEquals(Isbn.Read.SecondRow, Isbn.classify("1910979006004"))
    }

    @Test
    fun rejectsOtherCodes() {
        listOf(
            "4912345678904", // 本でない JAN
            "978408882079", // 12 桁
            "97840888207980", // 14 桁
            "978408882079X",
            "978-4088820798",
            "",
        ).forEach { assertEquals(it, Isbn.Read.Other, Isbn.classify(it)) }
    }
}

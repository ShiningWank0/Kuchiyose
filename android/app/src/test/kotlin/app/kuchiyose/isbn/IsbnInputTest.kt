package app.kuchiyose.isbn

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class IsbnInputTest {
    @Test
    fun acceptsIsbn13WithSeparatorsAndFullWidthDigits() {
        assertEquals("9784088725093", IsbnInput.parse("978-4-08-872509-3"))
        assertEquals("9784088725093", IsbnInput.parse("９７８ー４ー０８ー８７２５０９ー３"))
        assertEquals("9784088725093", IsbnInput.parse(" 978 4088725093 "))
    }

    @Test
    fun convertsIsbn10() {
        assertEquals("9784088725093", IsbnInput.parse("4-08-872509-3"))
        assertEquals("9780306406157", IsbnInput.parse("0-306-40615-2"))
        assertEquals("9784062748698", IsbnInput.parse("406274869x"))
        assertEquals("9784062748698", IsbnInput.parse("406274869Ｘ"))
    }

    @Test
    fun rejectsWrongCheckDigitsAndOtherCodes() {
        assertNull(IsbnInput.parse("9784088725094"))
        assertNull(IsbnInput.parse("0306406153"))
        assertNull(IsbnInput.parse("4910123456789"))
        assertNull(IsbnInput.parse("1920123456789"))
        assertNull(IsbnInput.parse("978408872509"))
        assertNull(IsbnInput.parse("97840887250a3"))
        assertNull(IsbnInput.parse(""))
    }
}

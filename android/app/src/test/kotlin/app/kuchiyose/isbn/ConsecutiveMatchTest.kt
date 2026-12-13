package app.kuchiyose.isbn

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class ConsecutiveMatchTest {
    private val a = "9784088820798"
    private val b = "9791090636071"

    @Test
    fun acceptsOnTheSecondSameRead() {
        val m = ConsecutiveMatch()
        assertNull(m.offer(a))
        assertEquals(a, m.offer(a))
    }

    @Test
    fun anotherValueStartsOver() {
        val m = ConsecutiveMatch()
        assertNull(m.offer(a))
        assertNull(m.offer(b))
        assertNull(m.offer(a))
        assertEquals(a, m.offer(a))
    }

    @Test
    fun doesNotReturnTheSameBookTwiceInARow() {
        val m = ConsecutiveMatch()
        m.offer(a)
        assertEquals(a, m.offer(a))
        assertNull(m.offer(a))
        assertNull(m.offer(a))
    }

    @Test
    fun acceptsTheFirstBookAgainAfterAnother() {
        val m = ConsecutiveMatch()
        m.offer(a)
        m.offer(a)
        m.offer(b)
        assertEquals(b, m.offer(b))
        assertNull(m.offer(a))
        assertEquals(a, m.offer(a))
    }
}

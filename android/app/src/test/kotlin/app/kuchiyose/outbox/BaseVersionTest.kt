package app.kuchiyose.outbox

import org.junit.Assert.assertEquals
import org.junit.Test

class BaseVersionTest {
    @Test
    fun usesTheFreshCopyVersionWhenTheBookIsInTheCopy() {
        assertEquals(BaseVersion.Use(7), BaseVersion.choose(copyVersion = 7, serverVersion = 3, hasPendingOps = false, sentBefore = true))
        assertEquals(BaseVersion.Use(7), BaseVersion.choose(copyVersion = 7, serverVersion = null, hasPendingOps = true, sentBefore = false))
    }

    @Test
    fun keepsZeroForABookThatIsNotAddedYet() {
        assertEquals(BaseVersion.Use(0), BaseVersion.choose(copyVersion = 0, serverVersion = null, hasPendingOps = true, sentBefore = false))
    }

    @Test
    fun usesTheServerVersionForAWantedBookTheFirstTime() {
        assertEquals(BaseVersion.Use(4), BaseVersion.choose(copyVersion = null, serverVersion = 4, hasPendingOps = false, sentBefore = false))
    }

    @Test
    fun keepsTheServerVersionWhileAnOperationIsWaiting() {
        assertEquals(BaseVersion.Use(4), BaseVersion.choose(copyVersion = null, serverVersion = 4, hasPendingOps = true, sentBefore = true))
    }

    @Test
    fun refetchesAfterAnEarlierOperationWasSent() {
        assertEquals(BaseVersion.Refetch, BaseVersion.choose(copyVersion = null, serverVersion = 4, hasPendingOps = false, sentBefore = true))
    }

    @Test
    fun givesUpWithoutAVersion() {
        assertEquals(BaseVersion.Unknown, BaseVersion.choose(copyVersion = null, serverVersion = null, hasPendingOps = false, sentBefore = false))
        assertEquals(BaseVersion.Unknown, BaseVersion.choose(copyVersion = null, serverVersion = 0, hasPendingOps = true, sentBefore = true))
    }
}

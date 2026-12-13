package app.kuchiyose.library

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class OnlineCheckTest {
    private val other = OnlineCheck.Result(OwnershipStatus.OTHER_EDITION, listOf("新装版"))

    @Test
    fun pathTakesOnlyIsbn13() {
        assertEquals("/api/check?isbn=9784000001014", OnlineCheck.path("9784000001014"))
        assertNull(OnlineCheck.path("978400000101"))
        assertNull(OnlineCheck.path("978400000101X"))
        assertNull(OnlineCheck.path("9784000001014&x=1"))
    }

    @Test
    fun usesTheServerWhenNothingIsPending() {
        assertEquals(other, OnlineCheck.choose(OwnershipStatus.NOT_OWNED, OwnershipStatus.NOT_OWNED, other))
        // 蔵書データがまだ無くても、サーバーの判定を使う。
        assertEquals(other, OnlineCheck.choose(null, null, other))
    }

    @Test
    fun usesTheDeviceWhenOffline() {
        assertEquals(
            OnlineCheck.Result(OwnershipStatus.OWNED_PAPER, emptyList()),
            OnlineCheck.choose(OwnershipStatus.OWNED_PAPER, OwnershipStatus.OWNED_PAPER, null),
        )
        assertNull(OnlineCheck.choose(null, null, null))
    }

    @Test
    fun usesTheDeviceWhenAPendingOperationChangesTheAnswer() {
        // 登録して、まだ送っていない本。サーバーは未所持と答えるが、端末では所持。
        assertEquals(
            OnlineCheck.Result(OwnershipStatus.OWNED_PAPER, emptyList()),
            OnlineCheck.choose(
                OwnershipStatus.NOT_OWNED,
                OwnershipStatus.OWNED_PAPER,
                OnlineCheck.Result(OwnershipStatus.NOT_OWNED, emptyList()),
            ),
        )
    }

    @Test
    fun readsTheStatusNames() {
        OwnershipStatus.entries.forEach { assertEquals(it, OwnershipStatus.fromWire(it.wire)) }
        assertNull(OwnershipStatus.fromWire("owned"))
    }
}

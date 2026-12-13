package app.kuchiyose.send

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class NetworkKindTest {
    private fun s(
        internet: Boolean = true,
        wifi: Boolean = false,
        ethernet: Boolean = false,
        cellular: Boolean = false,
        notMetered: Boolean = false,
        notRoaming: Boolean = true,
        dataSaver: Boolean = false,
    ) = NetworkKind.Signals(internet, wifi, ethernet, cellular, notMetered, notRoaming, dataSaver)

    @Test
    fun classifies() {
        assertEquals(NetworkKind.UNMETERED, NetworkKind.classify(s(wifi = true, notMetered = true)))
        assertEquals(NetworkKind.UNMETERED, NetworkKind.classify(s(ethernet = true, notMetered = true)))
        // テザリングなど、従量制の印のある Wi-Fi。
        assertEquals(NetworkKind.METERED_WIFI, NetworkKind.classify(s(wifi = true)))
        assertEquals(NetworkKind.MOBILE, NetworkKind.classify(s(cellular = true)))
        assertEquals(NetworkKind.ROAMING, NetworkKind.classify(s(cellular = true, notRoaming = false)))
        assertNull(NetworkKind.classify(s(internet = false, wifi = true, notMetered = true)))
    }

    @Test
    fun dataSaverMakesMeteredNetworksMobile() {
        assertEquals(NetworkKind.MOBILE, NetworkKind.classify(s(wifi = true, dataSaver = true)))
        assertEquals(NetworkKind.MOBILE, NetworkKind.classify(s(cellular = true, dataSaver = true)))
        // データセーバーは従量制でない回線には効かない。ローミングはローミングのまま。
        assertEquals(NetworkKind.UNMETERED, NetworkKind.classify(s(wifi = true, notMetered = true, dataSaver = true)))
        assertEquals(NetworkKind.ROAMING, NetworkKind.classify(s(cellular = true, notRoaming = false, dataSaver = true)))
    }

    @Test
    fun defaultsSendOnlyOnUnmetered() {
        for (data in DataKind.entries) {
            assertEquals(SendMode.AUTO, SendSettings.default(NetworkKind.UNMETERED, data))
            assertEquals(SendMode.NEVER, SendSettings.default(NetworkKind.METERED_WIFI, data))
            assertEquals(SendMode.NEVER, SendSettings.default(NetworkKind.MOBILE, data))
            assertEquals(SendMode.NEVER, SendSettings.default(NetworkKind.ROAMING, data))
        }
    }
}

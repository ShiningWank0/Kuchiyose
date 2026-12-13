package app.kuchiyose.cover

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class CoverDecodeTest {
    @Test
    fun keepsSmallImagesWhole() {
        assertEquals(1, CoverDecode.sampleSize(800, 1200, 1200))
    }

    @Test
    fun halvesUntilTheLongSideFits() {
        assertEquals(2, CoverDecode.sampleSize(1000, 1500, 1200))
        assertEquals(4, CoverDecode.sampleSize(3000, 4000, 1200))
        assertEquals(4, CoverDecode.sampleSize(4000, 3000, 1200))
    }

    @Test
    fun recognisesTheJpegMarker() {
        assertTrue(CoverDecode.isJpeg(byteArrayOf(0xFF.toByte(), 0xD8.toByte(), 0xFF.toByte(), 0xE0.toByte())))
        assertFalse(CoverDecode.isJpeg(byteArrayOf(0x89.toByte(), 0x50, 0x4E, 0x47)))
        assertFalse(CoverDecode.isJpeg(byteArrayOf(0xFF.toByte(), 0xD8.toByte())))
    }
}

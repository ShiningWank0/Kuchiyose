package app.kuchiyose.cover

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Test

class CoverSizeTest {
    @Test
    fun shrinksAPortraitPhotoToTheLongSide() {
        assertEquals(CoverSize.Size(600, 800), CoverSize.fit(3000, 4000))
    }

    @Test
    fun shrinksALandscapePhotoToTheLongSide() {
        assertEquals(CoverSize.Size(800, 450), CoverSize.fit(4000, 2250))
    }

    @Test
    fun keepsTheRatioWithRounding() {
        // 2480 x 3508(A4 の比)→ 800 / 3508 * 2480 = 565.56…
        assertEquals(CoverSize.Size(566, 800), CoverSize.fit(2480, 3508))
    }

    @Test
    fun doesNotEnlargeASmallImage() {
        assertEquals(CoverSize.Size(500, 700), CoverSize.fit(500, 700))
        assertEquals(CoverSize.Size(800, 800), CoverSize.fit(800, 800))
    }

    @Test
    fun aVeryThinImageKeepsAtLeastOnePixel() {
        assertEquals(CoverSize.Size(1, 800), CoverSize.fit(1, 5000))
    }

    @Test(expected = IllegalArgumentException::class)
    fun rejectsAnEmptySize() {
        CoverSize.fit(0, 100)
    }
}

class CoverJpegTest {
    /** 画質ごとの大きさを決めた偽の JPEG。 */
    private fun fake(sizes: Map<Int, Int>, tried: MutableList<Int>): (Int) -> ByteArray = { quality ->
        tried += quality
        ByteArray(sizes.getValue(quality)) { quality.toByte() }
    }

    @Test
    fun takesTheHighestQualityWithinTheTarget() {
        val tried = mutableListOf<Int>()
        val sizes = mapOf(85 to 150_000, 80 to 120_000, 75 to 99_000, 70 to 90_000, 65 to 80_000, 60 to 70_000)
        val jpeg = CoverJpeg.encode(encodeAt = fake(sizes, tried))
        assertEquals(99_000, jpeg.size)
        assertEquals(listOf(85, 80, 75), tried)
    }

    @Test
    fun stopsAtTheFirstQualityWhenItIsSmallEnough() {
        val tried = mutableListOf<Int>()
        val jpeg = CoverJpeg.encode(encodeAt = fake(mapOf(85 to 40_000), tried))
        assertEquals(listOf(85), tried)
        assertEquals(40_000, jpeg.size)
    }

    @Test
    fun theTargetItselfIsAccepted() {
        val tried = mutableListOf<Int>()
        val jpeg = CoverJpeg.encode(encodeAt = fake(mapOf(85 to CoverJpeg.TARGET_BYTES), tried))
        assertEquals(CoverJpeg.TARGET_BYTES, jpeg.size)
    }

    @Test
    fun fallsBackToTheLowestQualityWhenNoneFits() {
        val tried = mutableListOf<Int>()
        val sizes = CoverJpeg.QUALITIES.associateWith { 200_000 + it }
        val jpeg = CoverJpeg.encode(encodeAt = fake(sizes, tried))
        assertEquals(CoverJpeg.QUALITIES, tried)
        assertArrayEquals(ByteArray(200_060) { 60.toByte() }, jpeg)
    }
}

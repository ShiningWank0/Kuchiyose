package app.kuchiyose.cover

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File

class CoverStoreTest {
    @get:Rule
    val temp = TemporaryFolder()

    @Test
    fun savesTheBytesAsAJpegInTheFolder() {
        val dir = File(temp.root, "covers/pending")
        val bytes = byteArrayOf(1, 2, 3)
        val file = CoverStore(dir).save(bytes)
        assertEquals(dir, file.parentFile)
        assertTrue(file.name.endsWith(".jpg"))
        assertArrayEquals(bytes, file.readBytes())
    }

    @Test
    fun leavesNoPartialFile() {
        val dir = temp.newFolder("pending")
        CoverStore(dir).save(byteArrayOf(9))
        assertEquals(listOf("jpg"), dir.listFiles()!!.map { it.extension })
    }

    @Test
    fun eachCoverGetsItsOwnFile() {
        val store = CoverStore(temp.newFolder("pending"))
        assertNotEquals(store.save(byteArrayOf(1)), store.save(byteArrayOf(1)))
    }
}

package app.kuchiyose.cover

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File

class CoverStoreTest {
    @get:Rule
    val temp = TemporaryFolder()

    private val id = "0b8f8a0e-1c2d-4e5f-8a9b-0c1d2e3f4a5b"

    @Test
    fun savesTheBytesUnderTheBookId() {
        val dir = File(temp.root, "covers/pending")
        val bytes = byteArrayOf(1, 2, 3)
        val file = CoverStore(dir).save(id, bytes)
        assertEquals(File(dir, "$id.jpg"), file)
        assertArrayEquals(bytes, file.readBytes())
        assertEquals(file, CoverStore(dir).pending(id))
    }

    @Test
    fun aNewPhotoReplacesTheOldOne() {
        val store = CoverStore(temp.newFolder("pending"))
        store.save(id, byteArrayOf(1))
        store.save(id, byteArrayOf(2))
        assertArrayEquals(byteArrayOf(2), store.pending(id)!!.readBytes())
    }

    @Test
    fun leavesNoPartialFile() {
        val dir = temp.newFolder("pending")
        CoverStore(dir).save(id, byteArrayOf(9))
        assertEquals(listOf("$id.jpg"), dir.listFiles()!!.map { it.name })
    }

    @Test
    fun noCoverYet() {
        assertNull(CoverStore(temp.newFolder("pending")).pending(id))
        assertNull(CoverStore(File(temp.root, "missing")).pending(id))
    }

    @Test
    fun rejectsAnIdThatIsNotAFileName() {
        val store = CoverStore(temp.newFolder("pending"))
        assertNull(store.pending("../x"))
        assertFalse(CoverStore.isId("../x"))
        assertFalse(CoverStore.isId(""))
        assertTrue(CoverStore.isId(id))
        try {
            store.save("../x", byteArrayOf(1))
            throw AssertionError("saved with a bad id")
        } catch (e: IllegalArgumentException) {
            // 期待どおり。
        }
    }

    @Test
    fun clearRemovesEverything() {
        val dir = temp.newFolder("pending")
        val store = CoverStore(dir)
        store.save(id, byteArrayOf(1))
        store.clear()
        assertNull(store.pending(id))
    }
}

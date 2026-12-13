package app.kuchiyose.cover

import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.util.UUID

/**
 * 撮った表紙を、サーバーへ送るまで置いておくアプリ専用のフォルダー。
 * 送る作り(POST /api/sync/covers)はログインの後に足す。
 */
class CoverStore(private val dir: File) {
    /** JPEG を新しい名前で保存する。書き終えてから名前を付け替えるので、途中のファイルは .jpg にならない。 */
    fun save(jpeg: ByteArray): File {
        if (!dir.isDirectory && !dir.mkdirs()) throw IOException("cannot create $dir")
        val name = UUID.randomUUID().toString()
        val partial = File(dir, "$name.part")
        val done = File(dir, "$name.jpg")
        try {
            FileOutputStream(partial).use {
                it.write(jpeg)
                it.fd.sync()
            }
            if (!partial.renameTo(done)) throw IOException("cannot rename $partial")
        } catch (e: IOException) {
            partial.delete()
            throw e
        }
        return done
    }
}

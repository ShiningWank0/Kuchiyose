package app.kuchiyose.cover

import android.content.Context
import java.io.File
import java.io.FileOutputStream
import java.io.IOException

/**
 * 本ごとの送信待ちの表紙を置く、アプリ専用のフォルダー。1 冊に 1 枚で、撮り直したら新しいものに替える。
 * ファイルの名前は本の ID。送る作り(POST /api/sync/covers)は、送信の仕組みに載せるときに足す。
 */
class CoverStore(private val dir: File) {
    /** 本 [bookId] の表紙として JPEG を保存する。書き終えてから名前を付け替えるので、途中のファイルは .jpg にならない。 */
    fun save(bookId: String, jpeg: ByteArray): File {
        require(isId(bookId)) { "bad book id" }
        if (!dir.isDirectory && !dir.mkdirs()) throw IOException("cannot create $dir")
        val partial = File(dir, "$bookId.part")
        val done = File(dir, "$bookId.jpg")
        try {
            FileOutputStream(partial).use {
                it.write(jpeg)
                it.fd.sync()
            }
            // 同じ本の前の表紙は、付け替えで置き換わる。
            if (!partial.renameTo(done)) throw IOException("cannot rename $partial")
        } catch (e: IOException) {
            partial.delete()
            throw e
        }
        return done
    }

    /** 本 [bookId] の送信待ちの表紙。無ければ null。 */
    fun pending(bookId: String): File? {
        if (!isId(bookId)) return null
        return File(dir, "$bookId.jpg").takeIf { it.isFile }
    }

    /** 全部を消す(別のサーバーと連携したとき。表紙は前のサーバーの本に結び付いているため)。 */
    fun clear() {
        dir.listFiles()?.forEach { it.delete() }
    }

    companion object {
        /** このアプリの送信待ちの表紙のフォルダー。 */
        fun forApp(context: Context) = CoverStore(File(context.filesDir, "covers/pending"))

        /** 本の ID(サーバーは UUID を使う)。端末内の蔵書データの ID と同じ決まりで、ファイルの名前に使える文字だけ。 */
        fun isId(s: String): Boolean = s.length in 1..64 && s.all { it in '0'..'9' || it in 'a'..'f' || it == '-' }
    }
}

package app.kuchiyose.library

import android.content.ContentValues
import android.content.Context
import android.database.sqlite.SQLiteDatabase
import android.database.sqlite.SQLiteOpenHelper
import org.json.JSONArray

/**
 * 端末内の蔵書データ(§17.6)を、アプリ専用の SQLite のファイルに持つ。
 *
 * - books: 本 1 冊が 1 行。ISBN で引くための索引を付ける。
 * - meta: どのサーバーの写しか(origin)、覚えた変更番号(change_seq)、取り直しの途中の位置(cursor)、
 *   知っている最新の巻の答えの ETag(series_etag)。
 * - series_latest: シリーズごとの知っている最新の巻(§12。GET /api/sync/series)。抜けた巻をオフラインでも数えるため。
 *
 * 1 回分の答えは 1 つの取引で書く。途中で通信が切れても、書き終えた回までと、その続きの位置が残る。
 */
class LibraryDb private constructor(context: Context) :
    SQLiteOpenHelper(context, FILE, null, VERSION) {

    override fun onCreate(db: SQLiteDatabase) {
        db.execSQL(
            """CREATE TABLE books (
                id TEXT PRIMARY KEY NOT NULL,
                isbn TEXT NOT NULL,
                title TEXT NOT NULL,
                series TEXT NOT NULL,
                title_norm TEXT NOT NULL,
                series_norm TEXT NOT NULL,
                volume TEXT NOT NULL,
                edition_name TEXT NOT NULL,
                ownership TEXT NOT NULL,
                format_paper INTEGER NOT NULL,
                format_ebook INTEGER NOT NULL,
                is_read INTEGER NOT NULL,
                tags TEXT NOT NULL,
                version INTEGER NOT NULL
            )""",
        )
        db.execSQL("CREATE INDEX books_isbn ON books (isbn)")
        db.execSQL("CREATE TABLE meta (key TEXT PRIMARY KEY NOT NULL, value TEXT NOT NULL)")
        db.execSQL("CREATE TABLE series_latest (series_norm TEXT PRIMARY KEY NOT NULL, known_latest INTEGER NOT NULL)")
    }

    override fun onUpgrade(db: SQLiteDatabase, oldVersion: Int, newVersion: Int) {
        // 写しはサーバーから取り直せるので、形が変わったら作り直す。
        db.execSQL("DROP TABLE IF EXISTS books")
        db.execSQL("DROP TABLE IF EXISTS meta")
        db.execSQL("DROP TABLE IF EXISTS series_latest")
        onCreate(db)
    }

    /** 取り直しを始める位置。[origin] の写しでなければ、空の写しから始める位置(0)を返す。 */
    class Position(val since: Long, val cursor: String?)

    fun position(origin: String): Position {
        val db = readableDatabase
        if (meta(db, KEY_ORIGIN) != origin) return Position(0, null)
        return Position(meta(db, KEY_CHANGE_SEQ)?.toLongOrNull() ?: 0, meta(db, KEY_CURSOR))
    }

    /** [origin] の写しを、一度でも最後まで取り終えたか。 */
    fun isReady(origin: String): Boolean {
        val db = readableDatabase
        return meta(db, KEY_ORIGIN) == origin && meta(db, KEY_CHANGE_SEQ) != null
    }

    /**
     * 1 回分の答えを書く。[origin] の写しでなければ、先に全部を消す。
     * reset の答えなら、全部を消してから入れ、覚えた変更番号も捨てる。
     */
    fun apply(origin: String, page: ChangesPage) {
        val db = writableDatabase
        db.beginTransaction()
        try {
            if (meta(db, KEY_ORIGIN) != origin || page.reset) {
                db.delete("books", null, null)
                db.delete("meta", null, null)
                db.delete("series_latest", null, null)
                putMeta(db, KEY_ORIGIN, origin)
            }
            for (id in page.removed) db.delete("books", "id = ?", arrayOf(id))
            for (b in page.books) db.insertWithOnConflict("books", null, values(b), SQLiteDatabase.CONFLICT_REPLACE)
            if (page.next != null) {
                putMeta(db, KEY_CURSOR, page.next)
            } else {
                db.delete("meta", "key = ?", arrayOf(KEY_CURSOR))
                putMeta(db, KEY_CHANGE_SEQ, page.changeSeq!!.toString())
            }
            db.setTransactionSuccessful()
        } finally {
            db.endTransaction()
        }
    }

    /**
     * 送った操作の結果の本 1 冊を置き換える(§17.4。次の取り直しを待たずに写しを今の状態にする)。
     * [origin] の写しでなければ何もしない。覚えた変更番号は変えない(次の取り直しで同じ本がまた来ても、置き換えるだけ)。
     */
    fun put(origin: String, book: CopyBook) {
        val db = writableDatabase
        if (meta(db, KEY_ORIGIN) != origin) return
        db.insertWithOnConflict("books", null, values(book), SQLiteDatabase.CONFLICT_REPLACE)
    }

    /** 本 1 冊を写しから消す(削除した・買う予定にした本)。 */
    fun remove(origin: String, id: String) {
        val db = writableDatabase
        if (meta(db, KEY_ORIGIN) != origin) return
        db.delete("books", "id = ?", arrayOf(id))
    }

    /** 全部を消す(別のサーバーと連携したとき)。 */
    fun clear() {
        val db = writableDatabase
        db.beginTransaction()
        try {
            db.delete("books", null, null)
            db.delete("meta", null, null)
            db.delete("series_latest", null, null)
            db.setTransactionSuccessful()
        } finally {
            db.endTransaction()
        }
    }

    /** 覚えた、知っている最新の巻の答えの ETag。[origin] の写しでなければ null。 */
    fun seriesEtag(origin: String): String? {
        val db = readableDatabase
        if (meta(db, KEY_ORIGIN) != origin) return null
        return meta(db, KEY_SERIES_ETAG)
    }

    /**
     * 知っている最新の巻を、[latest](整えたシリーズ名 → 巻)で全部置き換え、答えの [etag] を覚える(null なら忘れる)。
     * [origin] の写しでなければ何もしない(取り直しの後に呼ぶので、ふつうは写しがある)。
     */
    fun replaceSeriesLatest(origin: String, latest: Map<String, Int>, etag: String?) {
        val db = writableDatabase
        db.beginTransaction()
        try {
            if (meta(db, KEY_ORIGIN) != origin) return
            db.delete("series_latest", null, null)
            for ((key, n) in latest) {
                db.insertWithOnConflict(
                    "series_latest",
                    null,
                    ContentValues().apply {
                        put("series_norm", key)
                        put("known_latest", n)
                    },
                    SQLiteDatabase.CONFLICT_REPLACE,
                )
            }
            if (etag == null) db.delete("meta", "key = ?", arrayOf(KEY_SERIES_ETAG)) else putMeta(db, KEY_SERIES_ETAG, etag)
            db.setTransactionSuccessful()
        } finally {
            db.endTransaction()
        }
    }

    /** [origin] の写しの、知っている最新の巻(整えたシリーズ名 → 巻)。無いシリーズは 0 として扱う。 */
    fun seriesLatest(origin: String): Map<String, Int> {
        val db = readableDatabase
        if (meta(db, KEY_ORIGIN) != origin) return emptyMap()
        return db.rawQuery("SELECT series_norm, known_latest FROM series_latest", null).use { c ->
            buildMap { while (c.moveToNext()) put(c.getString(0), c.getInt(1)) }
        }
    }

    /** [origin] の写しから、ISBN が [isbn] の本を引く。 */
    fun findByIsbn(origin: String, isbn: String): List<CopyBook> {
        val db = readableDatabase
        if (meta(db, KEY_ORIGIN) != origin || isbn.isEmpty()) return emptyList()
        return query(db, "WHERE isbn = ? ORDER BY id", arrayOf(isbn))
    }

    /** [origin] の写しの本を全部返す(一覧・シリーズは、これを端末の中で絞り込む)。 */
    fun all(origin: String): List<CopyBook> {
        val db = readableDatabase
        if (meta(db, KEY_ORIGIN) != origin) return emptyList()
        return query(db, "ORDER BY id", emptyArray())
    }

    /** [origin] の写しから、ID が [id] の本を引く。無ければ null。 */
    fun findById(origin: String, id: String): CopyBook? {
        val db = readableDatabase
        if (meta(db, KEY_ORIGIN) != origin || id.isEmpty()) return null
        return query(db, "WHERE id = ?", arrayOf(id)).firstOrNull()
    }

    private fun query(db: SQLiteDatabase, tail: String, args: Array<String>): List<CopyBook> =
        db.rawQuery(
            "SELECT id, isbn, title_norm, series_norm, volume, edition_name, ownership, format_paper, format_ebook, " +
                "is_read, tags, version, title, series FROM books $tail",
            args,
        ).use { c ->
            buildList {
                while (c.moveToNext()) {
                    val ownership = Ownership.fromWire(c.getString(6)) ?: continue
                    val tags = JSONArray(c.getString(10)).let { a -> List(a.length()) { a.getString(it) } }
                    add(
                        CopyBook(
                            id = c.getString(0), isbn = c.getString(1), title = c.getString(12), series = c.getString(13),
                            titleNorm = c.getString(2),
                            seriesNorm = c.getString(3), volume = c.getString(4), editionName = c.getString(5),
                            ownership = ownership, formatPaper = c.getInt(7) != 0, formatEbook = c.getInt(8) != 0,
                            isRead = c.getInt(9) != 0, tags = tags, version = c.getInt(11),
                        ),
                    )
                }
            }
        }

    private fun values(b: CopyBook) = ContentValues().apply {
        put("id", b.id)
        put("isbn", b.isbn)
        put("title", b.title)
        put("series", b.series)
        put("title_norm", b.titleNorm)
        put("series_norm", b.seriesNorm)
        put("volume", b.volume)
        put("edition_name", b.editionName)
        put("ownership", b.ownership.wire)
        put("format_paper", if (b.formatPaper) 1 else 0)
        put("format_ebook", if (b.formatEbook) 1 else 0)
        put("is_read", if (b.isRead) 1 else 0)
        put("tags", JSONArray(b.tags).toString())
        put("version", b.version)
    }

    private fun meta(db: SQLiteDatabase, key: String): String? =
        db.rawQuery("SELECT value FROM meta WHERE key = ?", arrayOf(key)).use { if (it.moveToFirst()) it.getString(0) else null }

    private fun putMeta(db: SQLiteDatabase, key: String, value: String) {
        db.insertWithOnConflict(
            "meta",
            null,
            ContentValues().apply {
                put("key", key)
                put("value", value)
            },
            SQLiteDatabase.CONFLICT_REPLACE,
        )
    }

    companion object {
        private const val FILE = "library.db"
        // 2: 表示用の title・series を足した。onUpgrade で作り直すので、写しは全部を取り直す。
        // 3: 知っている最新の巻(series_latest)を足した。同じく作り直し、写しと一緒に取り直す。
        private const val VERSION = 3
        private const val KEY_ORIGIN = "origin"
        private const val KEY_CHANGE_SEQ = "change_seq"
        private const val KEY_CURSOR = "cursor"
        private const val KEY_SERIES_ETAG = "series_etag"

        @Volatile
        private var instance: LibraryDb? = null

        /** アプリの中で 1 つだけ作る(SQLite の 1 つの接続を共有すると、別々の処理から呼んでも安全)。 */
        fun get(context: Context): LibraryDb =
            instance ?: synchronized(this) { instance ?: LibraryDb(context.applicationContext).also { instance = it } }
    }
}

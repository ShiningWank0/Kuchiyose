package app.kuchiyose.outbox

import android.content.ContentValues
import android.content.Context
import android.database.Cursor
import android.database.sqlite.SQLiteDatabase
import android.database.sqlite.SQLiteOpenHelper
import java.io.File

/**
 * 端末で行った操作を、送るまで順に貯める(§17.1)。アプリ専用の SQLite のファイル(outbox.db)に置く。
 * 表紙の画像は、アプリ専用のフォルダー([coverDir])に置いたファイルの名前だけを持つ。
 *
 * - 操作ごとに端末で UUID を作る。送り直すときは同じ値を使う(サーバーは 1 回だけ反映する)。
 * - 追加した本は、送って本の ID が分かるまで、端末で作った仮の ID で指す。
 *   仮の ID の本への変更・表紙は、追加が反映されるまで送らない。
 * - 操作はどのサーバー(オリジン)へのものかを持ち、今連携しているサーバーの分だけを扱う。
 */
class OutboxDb private constructor(context: Context) : SQLiteOpenHelper(context, FILE, null, VERSION) {
    /** 表紙の画像を置くフォルダー(撮った表紙を置く所と同じ)。 */
    val coverDir: File = File(context.filesDir, "covers/pending")

    override fun onCreate(db: SQLiteDatabase) {
        db.execSQL(
            """CREATE TABLE operations (
                seq INTEGER PRIMARY KEY AUTOINCREMENT,
                op_id TEXT NOT NULL UNIQUE,
                origin TEXT NOT NULL,
                kind TEXT NOT NULL,
                book_id TEXT NOT NULL,
                provisional INTEGER NOT NULL,
                base_version INTEGER,
                allow_duplicate INTEGER NOT NULL DEFAULT 0,
                book_json TEXT,
                add_isbn TEXT,
                add_title TEXT,
                add_volume TEXT,
                add_ownership TEXT,
                add_paper INTEGER,
                add_ebook INTEGER,
                add_read INTEGER,
                ownership TEXT,
                is_read INTEGER,
                cover_file TEXT,
                bytes INTEGER NOT NULL,
                state TEXT NOT NULL,
                review TEXT,
                created_at INTEGER NOT NULL
            )""",
        )
        db.execSQL("CREATE INDEX operations_book ON operations (book_id)")
    }

    override fun onUpgrade(db: SQLiteDatabase, oldVersion: Int, newVersion: Int) {
        // 貯めた操作は取り直せないので、形を変えるときは、ここで移し替えを書く(消して作り直さない)。
        throw IllegalStateException("no migration from $oldVersion to $newVersion")
    }

    /** ISBN だけで追加する(§17.1)。仮の本の ID を返す。 */
    fun addIsbn(origin: String, book: NewBook): String {
        require(book.isbn.length == 13 && book.isbn.all { it in '0'..'9' }) { "isbn must be ISBN-13" }
        require(!book.hasBibliography) { "add_isbn must not have bibliographic fields" }
        return insertAdd(origin, OpKind.ADD_ISBN, book)
    }

    /** 手入力で追加する(§17.1)。仮の本の ID を返す。 */
    fun addManual(origin: String, book: NewBook): String {
        require(book.title.isNotBlank() || book.isbn.isNotEmpty()) { "add_manual needs a title or an isbn" }
        return insertAdd(origin, OpKind.ADD_MANUAL, book)
    }

    /** 持ち方を変える。[baseVersion] は端末内の蔵書データの版(仮の ID の本なら無視する)。 */
    fun setOwnership(origin: String, bookId: String, baseVersion: Int, ownership: TargetOwnership) =
        insertChange(origin, OpKind.SET_OWNERSHIP, bookId, baseVersion) { put("ownership", ownership.wire) }

    fun setRead(origin: String, bookId: String, baseVersion: Int, isRead: Boolean) =
        insertChange(origin, OpKind.SET_READ, bookId, baseVersion) { put("is_read", if (isRead) 1 else 0) }

    fun delete(origin: String, bookId: String, baseVersion: Int) =
        insertChange(origin, OpKind.DELETE, bookId, baseVersion) {}

    /**
     * 表紙を送る操作を貯める。[file] は [coverDir] の中の JPEG。
     * 撮り直して同じファイルを置き換えたときは、まだ送っていない同じファイルの操作があれば足さない(送るときに新しい画像を読む)。
     */
    fun addCover(origin: String, bookId: String, file: File) {
        require(file.canonicalFile.parentFile == coverDir.canonicalFile && file.name.endsWith(".jpg")) {
            "cover must be a .jpg in the cover folder"
        }
        require(file.isFile) { "cover file is missing" }
        val queued = readableDatabase.rawQuery(
            "SELECT 1 FROM operations WHERE origin = ? AND book_id = ? AND kind = ? AND cover_file = ? AND state = ? LIMIT 1",
            arrayOf(origin, bookId, OpKind.COVER.wire, file.name, OpState.PENDING.name),
        ).use { it.moveToFirst() }
        if (queued) return
        insertChange(origin, OpKind.COVER, bookId, null) {
            put("cover_file", file.name)
            put("bytes", file.length())
        }
    }

    /** [origin] への操作を、古い順に返す。 */
    fun all(origin: String): List<PendingOp> =
        readableDatabase.rawQuery("SELECT * FROM operations WHERE origin = ? ORDER BY seq", arrayOf(origin)).use { c ->
            buildList { while (c.moveToNext()) add(read(c)) }
        }

    /**
     * 操作が反映された(§17.4)。操作を消し、後に貯めた同じ本の操作を付け替える。
     * - 追加: 仮の ID を、サーバーが作った本の ID [bookId] に替え、版を [version] にする。
     * - 変更・表紙: 後の操作の版を [version] にする(自分の操作で版が進んだのを、食い違いと取り違えないため)。
     * 消した表紙のファイルは呼ぶ側が消す。
     */
    fun applied(op: PendingOp, bookId: String?, version: Int?) {
        val db = writableDatabase
        db.beginTransaction()
        try {
            db.delete("operations", "seq = ?", arrayOf(op.seq.toString()))
            if (op.kind.isAdd && bookId != null) {
                db.update(
                    "operations",
                    ContentValues().apply {
                        put("book_id", bookId)
                        put("provisional", 0)
                        if (version != null) put("base_version", version) else putNull("base_version")
                    },
                    "book_id = ? AND provisional = 1 AND origin = ?",
                    arrayOf(op.bookId, op.origin),
                )
            } else if (version != null) {
                db.update(
                    "operations",
                    ContentValues().apply { put("base_version", version) },
                    "book_id = ? AND provisional = 0 AND seq > ? AND origin = ?",
                    arrayOf(op.bookId, op.seq.toString(), op.origin),
                )
            }
            db.setTransactionSuccessful()
        } finally {
            db.endTransaction()
        }
    }

    /** 表紙のファイル。 */
    fun coverFileOf(op: PendingOp): File? = op.coverFile?.let { File(coverDir, it) }

    private fun insertAdd(origin: String, kind: OpKind, book: NewBook): String {
        val json = book.toJson()
        require(json.length < OpRequest.MAX_BODY_CHARS - 512) { "book is too large" }
        val id = Uuid.random()
        val s = book.summary()
        insert(origin, kind, id, provisional = true, baseVersion = null) {
            put("book_json", json)
            put("add_isbn", s.isbn)
            put("add_title", s.title)
            put("add_volume", s.volume)
            put("add_ownership", s.ownership.wire)
            put("add_paper", if (s.formatPaper) 1 else 0)
            put("add_ebook", if (s.formatEbook) 1 else 0)
            put("add_read", if (s.isRead) 1 else 0)
            put("bytes", json.length.toLong() + REQUEST_OVERHEAD)
        }
        return id
    }

    private fun insertChange(origin: String, kind: OpKind, bookId: String, baseVersion: Int?, extra: ContentValues.() -> Unit) {
        require(Uuid.isUuid(bookId)) { "book_id must be a UUID" }
        val db = writableDatabase
        db.beginTransaction()
        try {
            // まだ送っていない追加の本なら、仮の ID のまま貯める(版は追加が反映されたときに付ける)。
            val provisional = db.rawQuery(
                "SELECT 1 FROM operations WHERE book_id = ? AND provisional = 1 AND origin = ? LIMIT 1",
                arrayOf(bookId, origin),
            ).use { it.moveToFirst() }
            if (!provisional && kind != OpKind.COVER) require(baseVersion != null && baseVersion >= 1) { "base_version is required" }
            insert(origin, kind, bookId, provisional, if (provisional) null else baseVersion, db) {
                put("bytes", REQUEST_OVERHEAD)
                extra()
            }
            db.setTransactionSuccessful()
        } finally {
            db.endTransaction()
        }
    }

    private fun insert(
        origin: String,
        kind: OpKind,
        bookId: String,
        provisional: Boolean,
        baseVersion: Int?,
        db: SQLiteDatabase = writableDatabase,
        extra: ContentValues.() -> Unit,
    ) {
        val v = ContentValues().apply {
            put("op_id", Uuid.random())
            put("origin", origin)
            put("kind", kind.wire)
            put("book_id", bookId)
            put("provisional", if (provisional) 1 else 0)
            if (baseVersion != null) put("base_version", baseVersion)
            put("state", OpState.PENDING.name)
            put("created_at", System.currentTimeMillis())
            extra()
        }
        db.insertOrThrow("operations", null, v)
    }

    private fun read(c: Cursor): PendingOp {
        fun str(name: String): String? = c.getColumnIndexOrThrow(name).let { if (c.isNull(it)) null else c.getString(it) }
        fun int(name: String): Int? = c.getColumnIndexOrThrow(name).let { if (c.isNull(it)) null else c.getInt(it) }
        val kind = OpKind.fromWire(str("kind")!!)!!
        val add = if (kind.isAdd) {
            AddSummary(
                isbn = str("add_isbn") ?: "",
                title = str("add_title") ?: "",
                volume = str("add_volume") ?: "",
                ownership = TargetOwnership.fromWire(str("add_ownership") ?: "") ?: TargetOwnership.OWNED,
                formatPaper = int("add_paper") == 1,
                formatEbook = int("add_ebook") == 1,
                isRead = int("add_read") == 1,
            )
        } else {
            null
        }
        return PendingOp(
            seq = c.getLong(c.getColumnIndexOrThrow("seq")),
            opId = str("op_id")!!,
            origin = str("origin")!!,
            kind = kind,
            bookId = str("book_id")!!,
            provisional = int("provisional") == 1,
            baseVersion = int("base_version"),
            allowDuplicate = int("allow_duplicate") == 1,
            bookJson = str("book_json"),
            add = add,
            ownership = str("ownership")?.let { TargetOwnership.fromWire(it) },
            isRead = int("is_read")?.let { it == 1 },
            coverFile = str("cover_file"),
            bytes = c.getLong(c.getColumnIndexOrThrow("bytes")),
            state = OpState.valueOf(str("state")!!),
            review = str("review"),
            createdAt = c.getLong(c.getColumnIndexOrThrow("created_at")),
        )
    }

    companion object {
        private const val FILE = "outbox.db"
        private const val VERSION = 1

        /** 本文のほかに付く分(op_id・kind・book_id など)の目安。 */
        private const val REQUEST_OVERHEAD = 160L

        @Volatile
        private var instance: OutboxDb? = null

        fun get(context: Context): OutboxDb =
            instance ?: synchronized(this) { instance ?: OutboxDb(context.applicationContext).also { instance = it } }
    }
}

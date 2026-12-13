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

    /**
     * ISBN だけで追加する(§17.1)。仮の本の ID を返す。
     * [allowDuplicate] は、持っている本だと分かったうえで「このまま登録する」を選んだとき。
     */
    fun addIsbn(origin: String, book: NewBook, allowDuplicate: Boolean = false): String {
        require(book.isbn.length == 13 && book.isbn.all { it in '0'..'9' }) { "isbn must be ISBN-13" }
        require(!book.hasBibliography) { "add_isbn must not have bibliographic fields" }
        return insertAdd(origin, OpKind.ADD_ISBN, book, allowDuplicate)
    }

    /**
     * 手入力で追加する(§17.1)。仮の本の ID を返す。
     * [allowDuplicate] は、同じ本を持っていると分かったうえで「このまま登録する」を選んだとき。
     */
    fun addManual(origin: String, book: NewBook, allowDuplicate: Boolean = false): String {
        require(book.title.isNotBlank() || book.isbn.isNotEmpty()) { "add_manual needs a title or an isbn" }
        return insertAdd(origin, OpKind.ADD_MANUAL, book, allowDuplicate)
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
        if (queued) {
            // 送る量の見積もりだけ、新しい画像の大きさにする。
            writableDatabase.execSQL(
                "UPDATE operations SET bytes = ? WHERE origin = ? AND book_id = ? AND kind = ? AND cover_file = ? AND state = ?",
                arrayOf<Any>(file.length(), origin, bookId, OpKind.COVER.wire, file.name, OpState.PENDING.name),
            )
            return
        }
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

    /** 送った結果が食い違った操作を「要確認」に入れる(§17.5)。[review] はサーバーの答えなど(JSON)。 */
    fun toReview(op: PendingOp, review: String) {
        writableDatabase.update(
            "operations",
            ContentValues().apply {
                put("state", OpState.REVIEW.name)
                put("review", review)
            },
            "seq = ?",
            arrayOf(op.seq.toString()),
        )
    }

    /**
     * 要確認の操作を、新しい操作の ID で送り直す(§17.5)。
     * - 「このまま登録する」: [allowDuplicate] を true にする。
     * - 「端末側を採用」: [baseVersion] をサーバーの今の版にする。
     */
    fun resend(op: PendingOp, allowDuplicate: Boolean = op.allowDuplicate, baseVersion: Int? = op.baseVersion) {
        writableDatabase.update(
            "operations",
            ContentValues().apply {
                put("op_id", Uuid.random())
                put("allow_duplicate", if (allowDuplicate) 1 else 0)
                if (baseVersion != null) put("base_version", baseVersion) else putNull("base_version")
                put("state", OpState.PENDING.name)
                putNull("review")
            },
            "seq = ?",
            arrayOf(op.seq.toString()),
        )
    }

    /**
     * 「登録し直す」(§17.5): Web で削除されていた本への変更を、追加に替える。
     * 本の ID は仮の ID として残し、後に貯めた同じ本の操作も、追加が反映されるまで待たせる。
     */
    fun reRegister(op: PendingOp, kind: OpKind, book: NewBook) {
        require(kind.isAdd)
        val json = book.toJson()
        val sum = book.summary()
        val db = writableDatabase
        db.beginTransaction()
        try {
            db.update(
                "operations",
                ContentValues().apply {
                    put("op_id", Uuid.random())
                    put("kind", kind.wire)
                    put("provisional", 1)
                    putNull("base_version")
                    put("allow_duplicate", 1)
                    put("book_json", json)
                    put("add_isbn", sum.isbn)
                    put("add_title", sum.title)
                    put("add_volume", sum.volume)
                    put("add_ownership", sum.ownership.wire)
                    put("add_paper", if (sum.formatPaper) 1 else 0)
                    put("add_ebook", if (sum.formatEbook) 1 else 0)
                    put("add_read", if (sum.isRead) 1 else 0)
                    putNull("ownership")
                    putNull("is_read")
                    put("bytes", json.length.toLong() + REQUEST_OVERHEAD)
                    put("state", OpState.PENDING.name)
                    putNull("review")
                },
                "seq = ?",
                arrayOf(op.seq.toString()),
            )
            db.update(
                "operations",
                ContentValues().apply {
                    put("provisional", 1)
                    putNull("base_version")
                },
                "book_id = ? AND seq > ? AND origin = ?",
                arrayOf(op.bookId, op.seq.toString(), op.origin),
            )
            db.setTransactionSuccessful()
        } finally {
            db.endTransaction()
        }
    }

    /**
     * 操作を取り消す(「取り消す」「サーバー側を採用」「破棄する」)。
     * まだ反映されていない追加を取り消すときは、その本への後の操作(表紙も)も一緒に消す。
     * 消した操作の表紙のファイルを返す(呼ぶ側が消す)。
     */
    fun cancel(op: PendingOp): List<File> {
        val db = writableDatabase
        val files = mutableListOf<File>()
        db.beginTransaction()
        try {
            val targets = if (op.kind.isAdd && op.provisional) {
                all(op.origin).filter { it.seq == op.seq || (it.bookId == op.bookId && it.provisional) }
            } else {
                listOf(op)
            }
            for (t in targets) {
                coverFileOf(t)?.let { files.add(it) }
                db.delete("operations", "seq = ?", arrayOf(t.seq.toString()))
            }
            db.setTransactionSuccessful()
        } finally {
            db.endTransaction()
        }
        return files
    }

    /** 送信待ち(要確認も含む)の数。[exceptOrigin] を渡すと、それ以外の宛先のものだけを数える。 */
    fun count(exceptOrigin: String? = null): Int {
        val (where, args) = scope(exceptOrigin)
        return readableDatabase.rawQuery("SELECT COUNT(*) FROM operations$where", args).use { c ->
            if (c.moveToFirst()) c.getInt(0) else 0
        }
    }

    /**
     * 送信待ちを全部 [origin] 宛てに付け替える(連携し直して、新しいサーバーに送ると決めたとき)。
     * 表紙のファイルはそのまま使う。前のサーバーの本の ID を指す操作は、新しいサーバーが受け付けなければ要確認に入る。
     */
    fun retarget(origin: String) {
        writableDatabase.execSQL("UPDATE operations SET origin = ?", arrayOf<Any>(origin))
    }

    /**
     * 送信待ち(要確認も含む)を消し、その表紙のファイルも消す(連携し直して、破棄すると決めたとき)。
     * [exceptOrigin] を渡すと、それ以外の宛先のものだけを消す。
     */
    fun discard(exceptOrigin: String?) {
        val (where, args) = scope(exceptOrigin)
        val db = writableDatabase
        val files = mutableListOf<File>()
        db.beginTransaction()
        try {
            db.rawQuery("SELECT cover_file FROM operations$where", args).use { c ->
                while (c.moveToNext()) if (!c.isNull(0)) files.add(File(coverDir, c.getString(0)))
            }
            db.execSQL("DELETE FROM operations$where", args)
            db.setTransactionSuccessful()
        } finally {
            db.endTransaction()
        }
        files.forEach { it.delete() }
    }

    private fun scope(exceptOrigin: String?): Pair<String, Array<String>> =
        if (exceptOrigin == null) "" to emptyArray() else " WHERE origin <> ?" to arrayOf(exceptOrigin)

    /** 表紙のファイル。 */
    fun coverFileOf(op: PendingOp): File? = op.coverFile?.let { File(coverDir, it) }

    private fun insertAdd(origin: String, kind: OpKind, book: NewBook, allowDuplicate: Boolean): String {
        val json = book.toJson()
        require(json.length < OpRequest.MAX_BODY_CHARS - 512) { "book is too large" }
        val id = Uuid.random()
        val s = book.summary()
        insert(origin, kind, id, provisional = true, baseVersion = null) {
            put("book_json", json)
            put("allow_duplicate", if (allowDuplicate) 1 else 0)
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

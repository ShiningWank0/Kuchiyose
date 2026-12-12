package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func openTest(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), FileName)
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, path
}

func TestOpenAppliesMigrations(t *testing.T) {
	db, path := openTest(t)

	want := []string{
		"applied_operations", "book_authors", "book_fields", "book_refresh", "book_tags", "book_tombstones",
		"books", "change_counter", "new_releases", "pairing_codes", "schema_migrations",
		"series_searches", "settings", "source_results", "tags",
	}
	rows, err := db.Query(`SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		got = append(got, n)
	}
	rows.Close()
	if !slices.Equal(got, want) {
		t.Fatalf("tables = %v\nwant %v", got, want)
	}

	ms, err := LoadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&n)
	if n != len(ms) {
		t.Fatalf("schema_migrations rows = %d, want %d", n, len(ms))
	}

	// 開き直しても、もう流さない。
	db.Close()
	db2, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	done, err := Migrate(context.Background(), db2)
	if err != nil || len(done) != 0 {
		t.Fatalf("second Migrate: done=%v err=%v", done, err)
	}
}

func TestPragmasOnEveryConnection(t *testing.T) {
	db, _ := openTest(t)
	db.SetMaxIdleConns(0) // 毎回新しい接続にする
	for range 3 {
		var fk int
		var mode string
		if err := db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
			t.Fatal(err)
		}
		if fk != 1 || mode != "wal" {
			t.Fatalf("foreign_keys=%d journal_mode=%s", fk, mode)
		}
	}
}

func TestForeignKeysEnforced(t *testing.T) {
	db, _ := openTest(t)
	_, err := db.Exec(`INSERT INTO book_tags (book_id, tag_id) VALUES ('00000000-0000-0000-0000-000000000000', 1)`)
	if err == nil || !strings.Contains(err.Error(), "FOREIGN KEY") {
		t.Fatalf("insert without parent: %v", err)
	}
}

const now = "2026-12-01T04:00:00.000Z"

func insertBook(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO books (id, isbn, title, created_at, updated_at) VALUES (?, '9784000000000', 't', ?, ?)`, id, now, now); err != nil {
		t.Fatal(err)
	}
}

func seq(t *testing.T, db *sql.DB, id string) int64 {
	t.Helper()
	var s int64
	if err := db.QueryRow(`SELECT change_seq FROM books WHERE id = ?`, id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func counter(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	var v int64
	db.QueryRow(`SELECT value FROM change_counter WHERE id = 1`).Scan(&v)
	return v
}

func TestChangeSequence(t *testing.T) {
	db, _ := openTest(t)
	const a = "aaaaaaaa-0000-0000-0000-000000000000"
	const b = "bbbbbbbb-0000-0000-0000-000000000000"

	insertBook(t, db, a)
	if got := seq(t, db, a); got != 1 {
		t.Fatalf("seq after insert = %d", got)
	}
	insertBook(t, db, b)
	if got := seq(t, db, b); got != 2 {
		t.Fatalf("seq of second book = %d", got)
	}

	db.Exec(`UPDATE books SET is_read = 1 WHERE id = ?`, a)
	if got := seq(t, db, a); got != 3 {
		t.Fatalf("seq after update = %d", got)
	}
	if got := counter(t, db); got != 3 {
		t.Fatalf("counter = %d (update must bump once)", got)
	}

	// タグを付ける・外す・名前を変えると、その本の番号が増える。
	db.Exec(`INSERT INTO tags (id, name, created_at) VALUES (1, 'manga', ?)`, now)
	db.Exec(`INSERT INTO book_tags (book_id, tag_id) VALUES (?, 1)`, a)
	if got := seq(t, db, a); got != 4 {
		t.Fatalf("seq after tagging = %d", got)
	}
	db.Exec(`UPDATE tags SET name = 'comics' WHERE id = 1`)
	if got := seq(t, db, a); got != 5 {
		t.Fatalf("seq after tag rename = %d", got)
	}
	if got := seq(t, db, b); got != 2 {
		t.Fatalf("untagged book changed: %d", got)
	}
	db.Exec(`DELETE FROM book_tags WHERE book_id = ?`, a)
	if got := seq(t, db, a); got != 6 {
		t.Fatalf("seq after untagging = %d", got)
	}

	// 消すと記録が残り、番号は 1 だけ増える(連鎖で消えるタグでは増えない)。
	db.Exec(`INSERT INTO book_tags (book_id, tag_id) VALUES (?, 1)`, a) // 7
	if _, err := db.Exec(`DELETE FROM books WHERE id = ?`, a); err != nil {
		t.Fatal(err)
	}
	var ts int64
	if err := db.QueryRow(`SELECT change_seq FROM book_tombstones WHERE id = ?`, a).Scan(&ts); err != nil {
		t.Fatal(err)
	}
	if ts != 8 || counter(t, db) != 8 {
		t.Fatalf("tombstone seq = %d, counter = %d, want 8", ts, counter(t, db))
	}
	var tags int
	db.QueryRow(`SELECT count(*) FROM book_tags`).Scan(&tags)
	if tags != 0 {
		t.Fatalf("book_tags not cascaded: %d", tags)
	}

	// 同じ ID で登録し直すと、消した記録は消える。
	insertBook(t, db, a)
	var n int
	db.QueryRow(`SELECT count(*) FROM book_tombstones`).Scan(&n)
	if n != 0 || seq(t, db, a) != 9 {
		t.Fatalf("tombstones=%d seq=%d", n, seq(t, db, a))
	}
}

func TestBookConstraints(t *testing.T) {
	db, _ := openTest(t)
	bad := []string{
		`INSERT INTO books (id, created_at, updated_at) VALUES ('short', '` + now + `', '` + now + `')`,
		`INSERT INTO books (id, isbn, created_at, updated_at) VALUES ('cccccccc-0000-0000-0000-000000000000', '978400000000X', '` + now + `', '` + now + `')`,
		`INSERT INTO books (id, release_date, created_at, updated_at) VALUES ('cccccccc-0000-0000-0000-000000000000', '2026/12', '` + now + `', '` + now + `')`,
		`INSERT INTO books (id, ownership, created_at, updated_at) VALUES ('cccccccc-0000-0000-0000-000000000000', 'lent', '` + now + `', '` + now + `')`,
		`INSERT INTO books (id, format_paper, format_ebook, created_at, updated_at) VALUES ('cccccccc-0000-0000-0000-000000000000', 0, 0, '` + now + `', '` + now + `')`,
		`INSERT INTO tags (name, created_at) VALUES ('a;b', '` + now + `')`,
		`INSERT INTO pairing_codes (id, code, created_at, expires_at) VALUES (2, '0123456789ABCDEFGHJK', '` + now + `', '` + now + `')`,
		`INSERT INTO new_releases (dedupe_key, found_at, answer) VALUES ('k', '` + now + `', 'added')`,
	}
	for _, q := range bad {
		if _, err := db.Exec(q); err == nil {
			t.Errorf("accepted: %s", q)
		}
	}
	for _, d := range []string{"2026", "2026-12", "2026-12-15"} {
		if _, err := db.Exec(`INSERT INTO books (id, release_date, created_at, updated_at) VALUES (?, ?, ?, ?)`,
			"dddddddd-0000-0000-0000-00000000"+map[string]string{"2026": "0001", "2026-12": "0002", "2026-12-15": "0003"}[d], d, now, now); err != nil {
			t.Errorf("release_date %q: %v", d, err)
		}
	}
}

func TestLoadMigrationsValidation(t *testing.T) {
	file := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	ok := fstest.MapFS{
		"migrations/0002_second.sql": file("SELECT 2;"),
		"migrations/0001_first.sql":  file("SELECT 1;"),
	}
	ms, err := LoadMigrations(ok)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 || ms[0].Version != 1 || ms[1].Name != "second" {
		t.Fatalf("migrations = %+v", ms)
	}

	for name, fsys := range map[string]fstest.MapFS{
		"gap":      {"migrations/0001_a.sql": file(""), "migrations/0003_c.sql": file("")},
		"dup":      {"migrations/0001_a.sql": file(""), "migrations/0001_b.sql": file("")},
		"start":    {"migrations/0002_a.sql": file("")},
		"bad name": {"migrations/1_a.sql": file("")},
		"upper":    {"migrations/0001_A.sql": file("")},
		"ext":      {"migrations/0001_a.txt": file("")},
	} {
		if _, err := LoadMigrations(fsys); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestMigrateOrderAndNewerDatabase(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "m.db")+"?"+connParams)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ms := []Migration{
		{1, "a", "CREATE TABLE t (v INTEGER) STRICT; INSERT INTO t VALUES (1);"},
		{2, "b", "INSERT INTO t VALUES (2);"},
	}
	done, err := migrate(ctx, db, ms[:1])
	if err != nil || !slices.Equal(done, []int{1}) {
		t.Fatalf("first: %v %v", done, err)
	}
	done, err = migrate(ctx, db, ms)
	if err != nil || !slices.Equal(done, []int{2}) {
		t.Fatalf("second: %v %v", done, err)
	}
	// このバイナリが知らない新しい版のデータベースでは止める。
	if _, err := migrate(ctx, db, ms[:1]); err == nil {
		t.Fatal("older binary accepted a newer database")
	}

	// 失敗したマイグレーションは記録も残さない。
	bad := append(ms, Migration{3, "c", "INSERT INTO t VALUES (3); INSERT INTO missing VALUES (1);"})
	if _, err := migrate(ctx, db, bad); err == nil {
		t.Fatal("broken migration succeeded")
	}
	var n, rows int
	db.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&n)
	db.QueryRow(`SELECT count(*) FROM t`).Scan(&rows)
	if n != 2 || rows != 2 {
		t.Fatalf("after failure: migrations=%d rows=%d", n, rows)
	}
}

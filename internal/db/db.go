// Package db は、SQLite のデータベースを開き、表を作り直す(マイグレーション)。
package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"

	_ "modernc.org/sqlite" // cgo を使わない SQLite のドライバー("sqlite")
)

// FileName は、データのフォルダーに置くデータベースのファイルの名前。
const FileName = "kuchiyose.db"

//go:embed migrations/*.sql
var migrationFiles embed.FS

// connParams は、つなぐたびに効かせる設定。
//   - foreign_keys: 外部キーを効かせる(接続ごとの設定なので、DSN で毎回かける)。
//   - journal_mode=WAL: 読むのと書くのを同時にできるようにする。
//   - busy_timeout: 他の書き込みが終わるのを待つ時間(ミリ秒)。
//   - temp_store=MEMORY: 一時ファイルを作らない(読み取り専用のファイルシステムで動かすため)。
//   - _txlock=immediate: 書く取引は最初から書き込みの鍵を取る(途中で鍵を上げて失敗しないように)。
const connParams = "_pragma=foreign_keys(1)" +
	"&_pragma=journal_mode(WAL)" +
	"&_pragma=busy_timeout(5000)" +
	"&_pragma=temp_store(MEMORY)" +
	"&_txlock=immediate"

// Open は、path のデータベースを開き、まだ流していないマイグレーションを流す。
func Open(ctx context.Context, path string) (*sql.DB, error) {
	// ドライバーは最初の "?" で、ファイルの名前と設定を分ける。
	if strings.ContainsRune(path, '?') {
		return nil, fmt.Errorf("database path must not contain '?': %q", path)
	}
	db, err := sql.Open("sqlite", path+"?"+connParams)
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("open database: %w", err)
	}
	if _, err := Migrate(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Migration は、1 つのマイグレーションの SQL。
type Migration struct {
	Version int
	Name    string
	SQL     string
}

// ファイルの名前は "0001_init.sql" のように、4 桁の番号・下線・小文字の名前。
var migrationName = regexp.MustCompile(`^([0-9]{4})_([a-z0-9_]+)\.sql$`)

// LoadMigrations は、fsys の migrations/*.sql を番号順に読む。
// 番号は 1 から始まり、抜けも重なりも無いこと。
func LoadMigrations(fsys fs.FS) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, "migrations")
	if err != nil {
		return nil, err
	}
	var ms []Migration
	for _, e := range entries {
		if e.IsDir() {
			return nil, fmt.Errorf("migrations: unexpected directory %q", e.Name())
		}
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, fmt.Errorf("migrations: bad file name %q", e.Name())
		}
		v, _ := strconv.Atoi(m[1])
		body, err := fs.ReadFile(fsys, "migrations/"+e.Name())
		if err != nil {
			return nil, err
		}
		ms = append(ms, Migration{Version: v, Name: m[2], SQL: string(body)})
	}
	slices.SortFunc(ms, func(a, b Migration) int { return a.Version - b.Version })
	for i, m := range ms {
		if m.Version != i+1 {
			return nil, fmt.Errorf("migrations: expected version %d, found %04d_%s", i+1, m.Version, m.Name)
		}
	}
	return ms, nil
}

// Migrate は、埋め込んだマイグレーションのうち、まだ流していないものを番号順に流す。
// 流した番号を返す。
func Migrate(ctx context.Context, db *sql.DB) ([]int, error) {
	ms, err := LoadMigrations(migrationFiles)
	if err != nil {
		return nil, err
	}
	return migrate(ctx, db, ms)
}

func migrate(ctx context.Context, db *sql.DB, ms []Migration) ([]int, error) {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
    version    INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL,
    applied_at TEXT    NOT NULL
) STRICT`); err != nil {
		return nil, fmt.Errorf("migrations: %w", err)
	}

	applied, err := appliedVersions(ctx, db)
	if err != nil {
		return nil, err
	}
	// 流した番号は 1 から抜けなく並んでいるはず。知らない番号(新しい版で流したもの)があれば止める。
	for i, v := range applied {
		if v != i+1 {
			return nil, fmt.Errorf("migrations: applied versions are not contiguous: %v", applied)
		}
		if v > len(ms) {
			return nil, fmt.Errorf("migrations: database has version %d, but this binary knows only up to %d", v, len(ms))
		}
	}

	var done []int
	for _, m := range ms[len(applied):] {
		if err := applyOne(ctx, db, m); err != nil {
			return done, err
		}
		done = append(done, m.Version)
	}
	return done, nil
}

func appliedVersions(ctx context.Context, db *sql.DB) ([]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		return nil, fmt.Errorf("migrations: %w", err)
	}
	defer rows.Close()
	var vs []int
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		vs = append(vs, v)
	}
	return vs, rows.Err()
}

func applyOne(ctx context.Context, db *sql.DB, m Migration) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, m.SQL); err != nil {
		return fmt.Errorf("migration %04d_%s: %w", m.Version, m.Name, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))`,
		m.Version, m.Name); err != nil {
		return fmt.Errorf("migration %04d_%s: record: %w", m.Version, m.Name, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migration %04d_%s: commit: %w", m.Version, m.Name, err)
	}
	return nil
}

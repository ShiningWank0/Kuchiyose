package books

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// 表紙のファイル(§6.1・§9)。
//
// データのフォルダーの covers/ に、1 冊 1 ファイルで置く。名前は "<本の ID>-<中身のハッシュ>.jpg"。
// 中身が変われば名前も変わるので、配る URL(CoverURL)も変わり、ブラウザーの古いキャッシュを使わない。
// 書くときは、一時ファイルに書いてから名前を変え(途中で止まっても壊れたファイルを残さない)、
// データベースを書き換えて確定してから、前のファイルを消す。

const (
	// CoverDirName は、データのフォルダーの中の、表紙を置くフォルダーの名前。
	CoverDirName = "covers"
	// OwnCover は、自分で撮った(手で付けた)表紙の cover_source。この表紙は自動では書き換えない(§5.2・§7)。
	OwnCover = "own"
	// coverHashLen は、ファイルの名前に入れるハッシュの長さ(16 進の文字数)。
	coverHashLen = 16
	// sweepGrace は、SweepCovers が消さない、新しいファイルの年齢。書いている途中のファイル
	// (一時ファイルや、データベースに書く前のファイル)を消さないため。
	sweepGrace = time.Hour
)

var (
	// ErrNoCoverDir は、表紙を置くフォルダーを決めていない(WithCoverDir を呼んでいない)こと。
	ErrNoCoverDir = errors.New("books: cover directory is not configured")
	// ErrHasCover は、自動の表紙を付けようとした本に、既に表紙があること。何もしていない。
	ErrHasCover = errors.New("books: book already has a cover")
)

// WithCoverDir は、データのフォルダー dataDir の covers/ に表紙を置くようにする。s を返す。
// dataDir が空なら何もしない(表紙を扱わない)。
func (s *Store) WithCoverDir(dataDir string) *Store {
	if dataDir != "" {
		s.coverDir = filepath.Join(dataDir, CoverDirName)
	}
	return s
}

// coverName は、本 id の、中身 data の表紙のファイルの名前。
func coverName(id string, data []byte) string {
	sum := sha256.Sum256(data)
	return id + "-" + hex.EncodeToString(sum[:])[:coverHashLen] + ".jpg"
}

// CoverURL は、本の表紙を配る URL を返す。表紙が無ければ空。v は中身のハッシュ(中身が変われば変わる)。
func CoverURL(b *Book) string {
	v, ok := coverVersion(b.ID, b.CoverPath)
	if !ok {
		return ""
	}
	return "/covers/" + b.ID + "?v=" + v
}

// coverVersion は、cover_path から中身のハッシュを取り出す。形が違えば ok = false。
func coverVersion(id, coverPath string) (string, bool) {
	name, ok := strings.CutPrefix(coverPath, CoverDirName+"/")
	if !ok {
		return "", false
	}
	v, ok := strings.CutPrefix(name, id+"-")
	if !ok {
		return "", false
	}
	v, ok = strings.CutSuffix(v, ".jpg")
	return v, ok && len(v) == coverHashLen && strings.Trim(v, "0123456789abcdef") == ""
}

// writeCoverFile は、data を本 id の表紙のファイルとして書き、cover_path に入れる値(相対パス)を返す。
func (s *Store) writeCoverFile(id string, data []byte) (string, error) {
	if s.coverDir == "" {
		return "", ErrNoCoverDir
	}
	if err := os.MkdirAll(s.coverDir, 0o700); err != nil {
		return "", err
	}
	name := coverName(id, data)
	tmp, err := os.CreateTemp(s.coverDir, ".tmp-*")
	if err != nil {
		return "", err
	}
	_, werr := tmp.Write(data)
	if werr == nil {
		werr = tmp.Sync()
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), filepath.Join(s.coverDir, name))
	}
	if werr != nil {
		os.Remove(tmp.Name())
		return "", werr
	}
	return path.Join(CoverDirName, name), nil
}

// removeCoverFile は、cover_path の値 rel のファイルを消す。無くてもよい。
// 消せなくても本の処理は失敗にしない(残ったファイルは SweepCovers が消す)。
func (s *Store) removeCoverFile(rel string) {
	if s.coverDir == "" || rel == "" {
		return
	}
	name, ok := strings.CutPrefix(rel, CoverDirName+"/")
	if !ok || name != filepath.Base(name) {
		return
	}
	_ = os.Remove(filepath.Join(s.coverDir, name))
}

// setCoverTx は、tx の中で本 id の表紙を rel にする。前の cover_path を返す。
// source が OwnCover でなければ(自動の表紙)、表紙が既にある本には付けず ErrHasCover を返す。
// 表紙の変更では版を増やさない(写しの項目でなく、APK の操作と食い違いにしないため)。
func (s *Store) setCoverTx(ctx context.Context, tx *sql.Tx, id, rel, source string) (string, error) {
	var old sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT cover_path FROM books WHERE id = ?`, id).Scan(&old); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", err
	}
	if source != OwnCover && old.Valid {
		return "", ErrHasCover
	}
	now := s.stamp()
	if _, err := tx.ExecContext(ctx, `UPDATE books SET cover_path = ?, cover_source = ?, updated_at = ? WHERE id = ?`,
		rel, source, now, id); err != nil {
		return "", err
	}
	// 項目の記録: 自分で撮った表紙は手で直した印、自動の表紙は取った情報源と日時。
	q := `INSERT INTO book_fields (book_id, field, is_manual, source, fetched_at) VALUES (?, 'cover', 0, ?, ?)
ON CONFLICT (book_id, field) DO UPDATE SET source = excluded.source, fetched_at = excluded.fetched_at`
	args := []any{id, source, now}
	if source == OwnCover {
		q = `INSERT INTO book_fields (book_id, field, is_manual) VALUES (?, 'cover', 1)
ON CONFLICT (book_id, field) DO UPDATE SET is_manual = 1`
		args = []any{id}
	}
	if _, err := tx.ExecContext(ctx, q, args...); err != nil {
		return "", err
	}
	return old.String, nil
}

// SetCover は、書き直した JPEG(internal/covers が作ったもの)を本 id の表紙にし、本を返す。
//
//   - source が OwnCover(自分で撮った表紙)なら、今の表紙を置き換える。
//   - それ以外(情報源の名前)は自動の表紙。表紙が無い本にだけ付け、あれば ErrHasCover。
//
// 本が無ければ ErrNotFound。どの失敗でも、書いたファイルは消す。
func (s *Store) SetCover(ctx context.Context, id string, jpeg []byte, source string) (*Book, error) {
	if source == "" {
		return nil, fmt.Errorf("%w: cover source is empty", ErrInvalid)
	}
	rel, err := s.writeCoverFile(id, jpeg)
	if err != nil {
		return nil, err
	}
	old, err := s.commitCover(ctx, id, rel, source, nil)
	if err != nil {
		return nil, err
	}
	if old != rel {
		s.removeCoverFile(old)
	}
	return s.Get(ctx, id)
}

// commitCover は、取引の中で表紙を rel にし(also があれば同じ取引で呼び)、確定する。前の cover_path を返す。
// 失敗したら、書いたファイル rel を消す(前の表紙と同じ中身で同じ名前なら消さない)。
func (s *Store) commitCover(ctx context.Context, id, rel, source string, also func(*sql.Tx) error) (old string, err error) {
	defer func() {
		if err != nil && old != rel {
			s.removeCoverFile(rel)
		}
	}()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	// 前の表紙を先に読み、失敗したときに同じ名前のファイル(= 前の表紙)を消さないようにする。
	var cur sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT cover_path FROM books WHERE id = ?`, id).Scan(&cur); err == nil {
		old = cur.String
	}
	if _, err = s.setCoverTx(ctx, tx, id, rel, source); err != nil {
		return old, err
	}
	if also != nil {
		if err = also(tx); err != nil {
			return old, err
		}
	}
	if err = tx.Commit(); err != nil {
		return old, err
	}
	return old, nil
}

// OpenCover は、本 id の表紙のファイルを開く。表紙が無ければ ErrNotFound。v は中身のハッシュ。
// ファイルは表紙のフォルダーの中でだけ開く(os.OpenInRoot)。
func (s *Store) OpenCover(ctx context.Context, id string) (f *os.File, v string, err error) {
	if s.coverDir == "" {
		return nil, "", ErrNotFound
	}
	var rel sql.NullString
	err = s.db.QueryRowContext(ctx, `SELECT cover_path FROM books WHERE id = ?`, id).Scan(&rel)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !rel.Valid) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	v, ok := coverVersion(id, rel.String)
	if !ok {
		return nil, "", ErrNotFound
	}
	f, err = os.OpenInRoot(s.coverDir, strings.TrimPrefix(rel.String, CoverDirName+"/"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", ErrNotFound
	}
	return f, v, err
}

// SweepCovers は、表紙のフォルダーの、どの本も指していないファイル(消し損ねた前の表紙・止まった書き込みの
// 一時ファイルなど)を消し、消した数を返す。書いている途中のファイルを消さないよう、sweepGrace より新しいものは残す。
// 読むのはフォルダーの一覧と、本の cover_path だけ(本の数に比例する)。
func (s *Store) SweepCovers(ctx context.Context) (int, error) {
	if s.coverDir == "" {
		return 0, nil
	}
	entries, err := os.ReadDir(s.coverDir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT cover_path FROM books WHERE cover_path IS NOT NULL`)
	if err != nil {
		return 0, err
	}
	used := make(map[string]bool)
	for rows.Next() {
		var rel string
		if err := rows.Scan(&rel); err != nil {
			rows.Close()
			return 0, err
		}
		used[strings.TrimPrefix(rel, CoverDirName+"/")] = true
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	cutoff := s.now().Add(-sweepGrace)
	n := 0
	for _, e := range entries {
		if e.IsDir() || used[e.Name()] {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		if os.Remove(filepath.Join(s.coverDir, e.Name())) == nil {
			n++
		}
	}
	return n, nil
}

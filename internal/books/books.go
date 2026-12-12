// Package books は、本の保存・読み出し・検索と、本どうしの関係(シリーズの抜けた巻・版違い・持っているかの確認)を扱う
// (仕様書 §6・§8・§10・§11・§12・§13・§16)。表は internal/db/migrations にある。
package books

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"kuchiyose/internal/isbn"
	"kuchiyose/internal/normalize"
)

// Ownership は、持ち方(§6.1)。
type Ownership string

const (
	Owned    Ownership = "owned"    // 持っている
	Wanted   Ownership = "wanted"   // 買う予定
	Released Ownership = "released" // 手放した
)

func (o Ownership) valid() bool { return o == Owned || o == Wanted || o == Released }

// InfoStatus は、本の情報の状態(§5.2・§7)。
type InfoStatus string

const (
	Pending   InfoStatus = "pending"   // 情報待ち
	Confirmed InfoStatus = "confirmed" // 確定
)

func (s InfoStatus) valid() bool { return s == Pending || s == Confirmed }

// 失敗のわけ。
var (
	// ErrNotFound は、その ID の本(またはタグ)が無いこと。
	ErrNotFound = errors.New("books: not found")
	// ErrConflict は、渡した版が今の版と違うこと(§17.5: 送る前に Web で変わっていた)。
	ErrConflict = errors.New("books: version conflict")
	// ErrInvalid は、入力が決まりに合わないこと。fmt.Errorf の %w で包み、どの項目かを添える。
	ErrInvalid = errors.New("books: invalid input")
	// ErrExists は、同じ名前のタグが既にあること。
	ErrExists = errors.New("books: already exists")
)

// Author は、著者の 1 人(§6.1: 名前と役割の並び)。
type Author struct {
	Name string
	// 役割("著"・"作"・"画"・"訳" など)。分からなければ空。
	Role string
}

// Book は、1 冊の本。
type Book struct {
	ID string
	// ISBN-13。無ければ空。
	ISBN         string
	Title        string
	TitleReading string
	Subtitle     string
	Series       string
	Volume       string
	// 巻が数字のときの番号(normalize.VolumeNumber)。数字でなければ nil。
	VolumeNumber *int
	EditionName  string
	Publisher    string
	// "YYYY"・"YYYY-MM"・"YYYY-MM-DD"。分からなければ空。
	ReleaseDate string
	Language    string
	Authors     []Author
	Tags        []string
	// 表紙のファイルのパスと、どこから取ったか。無ければ空。表紙を付ける処理は後の PR。
	CoverPath   string
	CoverSource string

	Ownership       Ownership
	FormatPaper     bool
	FormatEbook     bool
	IsRead          bool
	Copies          int
	Location        string
	Memo            string
	InfoStatus      InfoStatus
	DistinctEdition bool

	// 整えた形(アプリが書く。手では変えない)。
	TitleNorm        string // normalize.Search(Title)。APK の写しに入れる(§17.6)
	TitleReadingNorm string // normalize.Search(TitleReading)
	SeriesKey        string // normalize.SeriesKey(Series)

	CreatedAt time.Time
	UpdatedAt time.Time
	Version   int
	ChangeSeq int64
}

// Store は、データベースの上の本の処理。
type Store struct {
	db  *sql.DB
	now func() time.Time
	// coverDir は、表紙のファイルを置くフォルダー(covers.go)。空なら表紙を扱わない。
	coverDir string
}

// New は、db(internal/db.Open で開いたもの)の上の Store を返す。
func New(db *sql.DB) *Store {
	return &Store{db: db, now: time.Now}
}

// querier は、*sql.DB と *sql.Tx の両方にある関数。
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// timeLayout は、表に書く時刻の形(0001 の決まり)。
const timeLayout = "2006-01-02T15:04:05.000Z"

func (s *Store) stamp() string { return s.now().UTC().Format(timeLayout) }

// newID は、UUID の版 4 を作る(RFC 9562)。
func newID() string {
	var b [16]byte
	rand.Read(b[:])         // crypto/rand.Read は失敗しない(Go 1.24 から)
	b[6] = b[6]&0x0f | 0x40 // 版 4
	b[8] = b[8]&0x3f | 0x80 // 変種 10
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// manualFields は、手で直した印(book_fields.is_manual)を付ける項目。情報源から取る項目だけ(§7)。
// 持ち方・読んだ・置き場所などは毎日の引き直しで書き換えないので、印は要らない。
var manualFields = []string{
	"title", "title_reading", "subtitle", "series", "volume", "edition_name",
	"publisher", "release_date", "language", "authors",
}

// Input は、登録するときの項目。
type Input struct {
	// ISBN-10 か ISBN-13。ハイフンや全角の文字が入っていてもよい(isbn.Parse で整える)。
	ISBN         string
	Title        string
	TitleReading string
	Subtitle     string
	Series       string
	Volume       string
	EditionName  string
	Publisher    string
	ReleaseDate  string
	Language     string
	Authors      []Author

	// 空なら「持っている」。
	Ownership Ownership
	// 両方 false なら紙。
	FormatPaper bool
	FormatEbook bool
	IsRead      bool
	// 0 なら 1。
	Copies   int
	Location string
	Memo     string
	Tags     []string
}

// AddResult は、登録の結果。
type AddResult struct {
	Book *Book
	// 買う予定の本を「持っている」に移したとき true(§6.1・§8)。このとき新しい本は作らない。
	MovedFromWanted bool
}

// AddManual は、手で入力した本を登録する(§8)。タイトルだけ必須。
// 入れた書誌の項目には、手で直した印を付ける(毎日の引き直しで書き換えない)。
// ISBN があれば「情報待ち」にして、空の項目を毎日の引き直しで埋める。ISBN が無ければ「確定」。
func (s *Store) AddManual(ctx context.Context, in Input) (*AddResult, error) {
	if strings.TrimSpace(in.Title) == "" {
		return nil, fmt.Errorf("%w: title is required", ErrInvalid)
	}
	status := Confirmed
	if in.ISBN != "" {
		status = Pending
	}
	return s.add(ctx, in, status, true)
}

// AddByISBN は、ISBN だけで「情報待ち」の本を登録する(§5.2・§17.1)。
// 書誌の項目は渡したまま入れ、手で直した印は付けない(情報源から埋まるのを待つ)。
func (s *Store) AddByISBN(ctx context.Context, in Input) (*AddResult, error) {
	if in.ISBN == "" {
		return nil, fmt.Errorf("%w: isbn is required", ErrInvalid)
	}
	return s.add(ctx, in, Pending, false)
}

func (s *Store) add(ctx context.Context, in Input, status InfoStatus, manual bool) (*AddResult, error) {
	b, tags, err := buildBook(in, status)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := s.insertTx(ctx, tx, b, tags, manual)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return res, nil
}

// buildBook は、登録の項目を確かめて整え、本とタグにする(まだ書かない)。
func buildBook(in Input, status InfoStatus) (*Book, []string, error) {
	b := &Book{
		Title:        strings.TrimSpace(in.Title),
		TitleReading: strings.TrimSpace(in.TitleReading),
		Subtitle:     strings.TrimSpace(in.Subtitle),
		Series:       strings.TrimSpace(in.Series),
		Volume:       strings.TrimSpace(in.Volume),
		EditionName:  strings.TrimSpace(in.EditionName),
		Publisher:    strings.TrimSpace(in.Publisher),
		ReleaseDate:  strings.TrimSpace(in.ReleaseDate),
		Language:     strings.TrimSpace(in.Language),
		Authors:      in.Authors,
		Ownership:    in.Ownership,
		FormatPaper:  in.FormatPaper,
		FormatEbook:  in.FormatEbook,
		IsRead:       in.IsRead,
		Copies:       in.Copies,
		Location:     strings.TrimSpace(in.Location),
		Memo:         in.Memo,
		InfoStatus:   status,
	}
	if in.ISBN != "" {
		code, err := isbn.Parse(in.ISBN)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: isbn: %w", ErrInvalid, err)
		}
		b.ISBN = code
	}
	if b.Ownership == "" {
		b.Ownership = Owned
	}
	if !b.FormatPaper && !b.FormatEbook {
		b.FormatPaper = true
	}
	if b.Copies == 0 {
		b.Copies = 1
	}
	if err := prepare(b); err != nil {
		return nil, nil, err
	}
	tags, err := cleanTags(in.Tags)
	if err != nil {
		return nil, nil, err
	}
	return b, tags, nil
}

// insertTx は、buildBook で作った本を tx の中で書き、書いた本を読み直して返す。
// 「持っている」で、同じ ISBN の買う予定の本があれば、新しく作らずにその本を移す(§6.1・§8)。
func (s *Store) insertTx(ctx context.Context, tx *sql.Tx, b *Book, tags []string, manual bool) (*AddResult, error) {
	now := s.stamp()
	if b.Ownership == Owned && b.ISBN != "" {
		var id string
		err := tx.QueryRowContext(ctx,
			`SELECT id FROM books WHERE isbn = ? AND ownership = 'wanted' ORDER BY created_at, rowid LIMIT 1`,
			b.ISBN).Scan(&id)
		switch {
		case err == nil:
			if err := s.moveWanted(ctx, tx, id, b, tags, now); err != nil {
				return nil, err
			}
			got, err := getBook(ctx, tx, id)
			if err != nil {
				return nil, err
			}
			return &AddResult{Book: got, MovedFromWanted: true}, nil
		case !errors.Is(err, sql.ErrNoRows):
			return nil, err
		}
	}

	if err := insertBook(ctx, tx, b, tags, now); err != nil {
		return nil, err
	}
	if manual {
		var fields []string
		for _, f := range manualFields {
			if !fieldEmpty(b, f) {
				fields = append(fields, f)
			}
		}
		if err := markManual(ctx, tx, b.ID, fields); err != nil {
			return nil, err
		}
	}
	got, err := getBook(ctx, tx, b.ID)
	if err != nil {
		return nil, err
	}
	return &AddResult{Book: got}, nil
}

// insertBook は、整えた本 b(prepare 済み)を入れ、著者とタグを書く。
// b.ID が空なら新しい ID を付ける(CSV の取り込みでは、CSV の ID のまま入れる)。
func insertBook(ctx context.Context, tx *sql.Tx, b *Book, tags []string, now string) error {
	if b.ID == "" {
		b.ID = newID()
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO books (
    id, isbn, title, title_reading, subtitle, title_norm, title_reading_norm, series, series_norm,
    volume, volume_number, edition_name, publisher, release_date, language,
    ownership, format_paper, format_ebook, is_read, copies, location, memo, info_status,
    created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.ID, nullString(b.ISBN), b.Title, b.TitleReading, b.Subtitle, b.TitleNorm, b.TitleReadingNorm,
		b.Series, b.SeriesKey, b.Volume, nullInt(b.VolumeNumber), b.EditionName, b.Publisher,
		nullString(b.ReleaseDate), b.Language,
		string(b.Ownership), b.FormatPaper, b.FormatEbook, b.IsRead, b.Copies, b.Location, b.Memo,
		string(b.InfoStatus), now, now); err != nil {
		return err
	}
	if err := writeAuthors(ctx, tx, b.ID, b.Authors); err != nil {
		return err
	}
	for _, t := range tags {
		if _, err := addTag(ctx, tx, b.ID, t, now); err != nil {
			return err
		}
	}
	return nil
}

// moveWanted は、買う予定の本 id を「持っている」にする。形は登録のときの形にし、
// 置き場所が入っていれば入れ、タグを足す。他の項目は買う予定の本のまま。
func (s *Store) moveWanted(ctx context.Context, tx *sql.Tx, id string, in *Book, tags []string, now string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE books SET
    ownership = 'owned', format_paper = ?, format_ebook = ?,
    location = CASE WHEN ? <> '' THEN ? ELSE location END,
    version = version + 1, updated_at = ?
WHERE id = ?`, in.FormatPaper, in.FormatEbook, in.Location, in.Location, now, id); err != nil {
		return err
	}
	for _, t := range tags {
		if _, err := addTag(ctx, tx, id, t, now); err != nil {
			return err
		}
	}
	return nil
}

// releaseDate は、発売日の書き方(§6.1)。
var releaseDate = regexp.MustCompile(`^[0-9]{4}(-(0[1-9]|1[0-2])(-(0[1-9]|[12][0-9]|3[01]))?)?$`)

// prepare は、b の項目を確かめ、整えた形の項目(TitleNorm など)を埋める。
func prepare(b *Book) error {
	if !b.Ownership.valid() {
		return fmt.Errorf("%w: ownership %q", ErrInvalid, b.Ownership)
	}
	if !b.InfoStatus.valid() {
		return fmt.Errorf("%w: info status %q", ErrInvalid, b.InfoStatus)
	}
	if !b.FormatPaper && !b.FormatEbook {
		return fmt.Errorf("%w: format: paper or ebook is required", ErrInvalid)
	}
	if b.Copies < 1 {
		return fmt.Errorf("%w: copies must be at least 1", ErrInvalid)
	}
	if b.ReleaseDate != "" && !releaseDate.MatchString(b.ReleaseDate) {
		return fmt.Errorf("%w: release date %q (want YYYY, YYYY-MM or YYYY-MM-DD)", ErrInvalid, b.ReleaseDate)
	}
	authors := make([]Author, 0, len(b.Authors))
	for _, a := range b.Authors {
		a.Name, a.Role = strings.TrimSpace(a.Name), strings.TrimSpace(a.Role)
		if a.Name == "" {
			if a.Role != "" {
				return fmt.Errorf("%w: author name is empty", ErrInvalid)
			}
			continue
		}
		authors = append(authors, a)
	}
	b.Authors = authors
	b.TitleNorm = normalize.Search(b.Title)
	b.TitleReadingNorm = normalize.Search(b.TitleReading)
	b.SeriesKey = normalize.SeriesKey(b.Series)
	b.VolumeNumber = nil
	if n, ok := normalize.VolumeNumber(b.Volume); ok {
		b.VolumeNumber = &n
	}
	return nil
}

// fieldEmpty は、書誌の項目 f が空かを返す。
func fieldEmpty(b *Book, f string) bool {
	switch f {
	case "title":
		return b.Title == ""
	case "title_reading":
		return b.TitleReading == ""
	case "subtitle":
		return b.Subtitle == ""
	case "series":
		return b.Series == ""
	case "volume":
		return b.Volume == ""
	case "edition_name":
		return b.EditionName == ""
	case "publisher":
		return b.Publisher == ""
	case "release_date":
		return b.ReleaseDate == ""
	case "language":
		return b.Language == ""
	case "authors":
		return len(b.Authors) == 0
	}
	panic("books: unknown field " + f)
}

func writeAuthors(ctx context.Context, q querier, id string, authors []Author) error {
	if _, err := q.ExecContext(ctx, `DELETE FROM book_authors WHERE book_id = ?`, id); err != nil {
		return err
	}
	for i, a := range authors {
		if _, err := q.ExecContext(ctx,
			`INSERT INTO book_authors (book_id, position, name, role, name_norm) VALUES (?, ?, ?, ?, ?)`,
			id, i, a.Name, a.Role, normalize.Search(a.Name)); err != nil {
			return err
		}
	}
	return nil
}

func markManual(ctx context.Context, q querier, id string, fields []string) error {
	for _, f := range fields {
		if _, err := q.ExecContext(ctx, `INSERT INTO book_fields (book_id, field, is_manual) VALUES (?, ?, 1)
ON CONFLICT (book_id, field) DO UPDATE SET is_manual = 1`, id, f); err != nil {
			return err
		}
	}
	return nil
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(n *int) any {
	if n == nil {
		return nil
	}
	return *n
}

// bookColumns は、読み出す列。scanBook と同じ順。
const bookColumns = `b.id, b.isbn, b.title, b.title_reading, b.subtitle, b.series, b.volume, b.volume_number,
    b.edition_name, b.publisher, b.release_date, b.language, b.cover_path, b.cover_source,
    b.ownership, b.format_paper, b.format_ebook, b.is_read, b.copies, b.location, b.memo,
    b.info_status, b.distinct_edition, b.title_norm, b.title_reading_norm, b.series_norm,
    b.created_at, b.updated_at, b.version, b.change_seq`

type scanner interface{ Scan(dest ...any) error }

func scanBook(r scanner) (*Book, error) {
	var (
		b                                       Book
		isbn, release, coverPath, coverSource   sql.NullString
		volNum                                  sql.NullInt64
		ownership, status, createdAt, updatedAt string
		paper, ebook, read, distinct            bool
	)
	if err := r.Scan(&b.ID, &isbn, &b.Title, &b.TitleReading, &b.Subtitle, &b.Series, &b.Volume, &volNum,
		&b.EditionName, &b.Publisher, &release, &b.Language, &coverPath, &coverSource,
		&ownership, &paper, &ebook, &read, &b.Copies, &b.Location, &b.Memo,
		&status, &distinct, &b.TitleNorm, &b.TitleReadingNorm, &b.SeriesKey,
		&createdAt, &updatedAt, &b.Version, &b.ChangeSeq); err != nil {
		return nil, err
	}
	b.ISBN, b.ReleaseDate, b.CoverPath, b.CoverSource = isbn.String, release.String, coverPath.String, coverSource.String
	if volNum.Valid {
		n := int(volNum.Int64)
		b.VolumeNumber = &n
	}
	b.Ownership, b.InfoStatus = Ownership(ownership), InfoStatus(status)
	b.FormatPaper, b.FormatEbook, b.IsRead, b.DistinctEdition = paper, ebook, read, distinct
	var err error
	if b.CreatedAt, err = time.Parse(timeLayout, createdAt); err != nil {
		return nil, err
	}
	if b.UpdatedAt, err = time.Parse(timeLayout, updatedAt); err != nil {
		return nil, err
	}
	return &b, nil
}

// Get は、ID の本を著者・タグと一緒に返す。無ければ ErrNotFound。
func (s *Store) Get(ctx context.Context, id string) (*Book, error) {
	return getBook(ctx, s.db, id)
}

func getBook(ctx context.Context, q querier, id string) (*Book, error) {
	b, err := scanBook(q.QueryRowContext(ctx, `SELECT `+bookColumns+` FROM books b WHERE b.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := attach(ctx, q, []*Book{b}); err != nil {
		return nil, err
	}
	return b, nil
}

// queryBooks は、bookColumns を選ぶ問い合わせを流し、著者とタグを付けて返す。
func queryBooks(ctx context.Context, q querier, query string, args ...any) ([]*Book, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var bs []*Book
	for rows.Next() {
		b, err := scanBook(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		bs = append(bs, b)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := attach(ctx, q, bs); err != nil {
		return nil, err
	}
	return bs, nil
}

// attach は、本の並びに著者とタグを付ける。
func attach(ctx context.Context, q querier, bs []*Book) error {
	if len(bs) == 0 {
		return nil
	}
	byID := make(map[string]*Book, len(bs))
	ids := make([]any, 0, len(bs))
	for _, b := range bs {
		byID[b.ID] = b
		ids = append(ids, b.ID)
	}
	// SQLite の変数の上限(32766)より十分少なく分ける。
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		in := placeholders(len(chunk))
		rows, err := q.QueryContext(ctx,
			`SELECT book_id, name, role FROM book_authors WHERE book_id IN (`+in+`) ORDER BY book_id, position`, chunk...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			var a Author
			if err := rows.Scan(&id, &a.Name, &a.Role); err != nil {
				rows.Close()
				return err
			}
			byID[id].Authors = append(byID[id].Authors, a)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		rows, err = q.QueryContext(ctx, `SELECT bt.book_id, t.name FROM book_tags bt JOIN tags t ON t.id = bt.tag_id
WHERE bt.book_id IN (`+in+`) ORDER BY t.name`, chunk...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, name string
			if err := rows.Scan(&id, &name); err != nil {
				rows.Close()
				return err
			}
			byID[id].Tags = append(byID[id].Tags, name)
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// ManualFields は、本の手で直した印の付いた項目の名前を、名前の順に返す。
func (s *Store) ManualFields(ctx context.Context, id string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT field FROM book_fields WHERE book_id = ? AND is_manual = 1 ORDER BY field`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var fs []string
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			return nil, err
		}
		fs = append(fs, f)
	}
	return fs, rows.Err()
}

// Patch は、変える項目。nil の項目は変えない。
type Patch struct {
	// 空にすると ISBN を消す。
	ISBN         *string
	Title        *string
	TitleReading *string
	Subtitle     *string
	Series       *string
	Volume       *string
	EditionName  *string
	Publisher    *string
	ReleaseDate  *string
	Language     *string
	// 並びごと置き換える。
	Authors *[]Author

	Ownership       *Ownership
	FormatPaper     *bool
	FormatEbook     *bool
	IsRead          *bool
	Copies          *int
	Location        *string
	Memo            *string
	InfoStatus      *InfoStatus
	DistinctEdition *bool
}

// Update は、本 id の項目を変える(§7・§17.5)。
//
//   - baseVersion が 0 でなく、今の版と違えば ErrConflict を返し、何も変えない。
//   - 値が変わった項目があれば版を 1 増やす。変わった書誌の項目には手で直した印を付ける。
//   - 何も変わらなければ、版も変えずに今の本を返す。
//
// 手放した本は消さずに、Ownership を Released にする(§16.2)。
func (s *Store) Update(ctx context.Context, id string, baseVersion int, p Patch) (*Book, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	b, err := s.updateTx(ctx, tx, id, baseVersion, p)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return b, nil
}

// updateTx は、Update の中身を tx の中で行い、変えた後の本を返す。
func (s *Store) updateTx(ctx context.Context, tx *sql.Tx, id string, baseVersion int, p Patch) (*Book, error) {
	old, err := getBook(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if baseVersion != 0 && baseVersion != old.Version {
		return nil, ErrConflict
	}
	nb := *old
	nb.Authors = slices.Clone(old.Authors)
	if err := applyPatch(&nb, p); err != nil {
		return nil, err
	}
	if err := prepare(&nb); err != nil {
		return nil, err
	}

	var changed []string
	for _, f := range manualFields {
		if fieldChanged(old, &nb, f) {
			changed = append(changed, f)
		}
	}
	other := nb.ISBN != old.ISBN || nb.Ownership != old.Ownership ||
		nb.FormatPaper != old.FormatPaper || nb.FormatEbook != old.FormatEbook ||
		nb.IsRead != old.IsRead || nb.Copies != old.Copies || nb.Location != old.Location ||
		nb.Memo != old.Memo || nb.InfoStatus != old.InfoStatus || nb.DistinctEdition != old.DistinctEdition
	if len(changed) == 0 && !other {
		return old, nil
	}

	res, err := tx.ExecContext(ctx, `UPDATE books SET
    isbn = ?, title = ?, title_reading = ?, subtitle = ?, title_norm = ?, title_reading_norm = ?,
    series = ?, series_norm = ?, volume = ?, volume_number = ?, edition_name = ?, publisher = ?,
    release_date = ?, language = ?, ownership = ?, format_paper = ?, format_ebook = ?, is_read = ?,
    copies = ?, location = ?, memo = ?, info_status = ?, distinct_edition = ?,
    version = version + 1, updated_at = ?
WHERE id = ? AND version = ?`,
		nullString(nb.ISBN), nb.Title, nb.TitleReading, nb.Subtitle, nb.TitleNorm, nb.TitleReadingNorm,
		nb.Series, nb.SeriesKey, nb.Volume, nullInt(nb.VolumeNumber), nb.EditionName, nb.Publisher,
		nullString(nb.ReleaseDate), nb.Language, string(nb.Ownership), nb.FormatPaper, nb.FormatEbook, nb.IsRead,
		nb.Copies, nb.Location, nb.Memo, string(nb.InfoStatus), nb.DistinctEdition,
		s.stamp(), id, old.Version)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, ErrConflict
	}
	if slices.Contains(changed, "authors") {
		if err := writeAuthors(ctx, tx, id, nb.Authors); err != nil {
			return nil, err
		}
	}
	if err := markManual(ctx, tx, id, changed); err != nil {
		return nil, err
	}
	return getBook(ctx, tx, id)
}

func applyPatch(b *Book, p Patch) error {
	if p.ISBN != nil {
		b.ISBN = ""
		if v := strings.TrimSpace(*p.ISBN); v != "" {
			code, err := isbn.Parse(v)
			if err != nil {
				return fmt.Errorf("%w: isbn: %w", ErrInvalid, err)
			}
			b.ISBN = code
		}
	}
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	set(&b.Title, p.Title)
	set(&b.TitleReading, p.TitleReading)
	set(&b.Subtitle, p.Subtitle)
	set(&b.Series, p.Series)
	set(&b.Volume, p.Volume)
	set(&b.EditionName, p.EditionName)
	set(&b.Publisher, p.Publisher)
	set(&b.ReleaseDate, p.ReleaseDate)
	set(&b.Language, p.Language)
	set(&b.Location, p.Location)
	if p.Authors != nil {
		b.Authors = slices.Clone(*p.Authors)
	}
	if p.Ownership != nil {
		b.Ownership = *p.Ownership
	}
	if p.FormatPaper != nil {
		b.FormatPaper = *p.FormatPaper
	}
	if p.FormatEbook != nil {
		b.FormatEbook = *p.FormatEbook
	}
	if p.IsRead != nil {
		b.IsRead = *p.IsRead
	}
	if p.Copies != nil {
		b.Copies = *p.Copies
	}
	if p.Memo != nil {
		b.Memo = *p.Memo
	}
	if p.InfoStatus != nil {
		b.InfoStatus = *p.InfoStatus
	}
	if p.DistinctEdition != nil {
		b.DistinctEdition = *p.DistinctEdition
	}
	// ISBN もタイトルも無い本は、何の本か分からない。
	if b.Title == "" && b.ISBN == "" {
		return fmt.Errorf("%w: title is required for a book without ISBN", ErrInvalid)
	}
	return nil
}

func fieldChanged(a, b *Book, f string) bool {
	switch f {
	case "title":
		return a.Title != b.Title
	case "title_reading":
		return a.TitleReading != b.TitleReading
	case "subtitle":
		return a.Subtitle != b.Subtitle
	case "series":
		return a.Series != b.Series
	case "volume":
		return a.Volume != b.Volume
	case "edition_name":
		return a.EditionName != b.EditionName
	case "publisher":
		return a.Publisher != b.Publisher
	case "release_date":
		return a.ReleaseDate != b.ReleaseDate
	case "language":
		return a.Language != b.Language
	case "authors":
		return !slices.Equal(a.Authors, b.Authors)
	}
	panic("books: unknown field " + f)
}

// Delete は、本 id を消す(§17.1 の削除)。著者・タグの付け方・項目の記録も一緒に消える。
// 手放した本は消さずに Update で持ち方を変える(§16.2)。無ければ ErrNotFound。
// 表紙のファイルも消す。
func (s *Store) Delete(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cover, err := deleteTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.removeCoverFile(cover)
	return nil
}

// deleteTx は、tx の中で本 id を消し、表紙のファイルの cover_path を返す(確定した後に消すため)。
func deleteTx(ctx context.Context, tx *sql.Tx, id string) (string, error) {
	var cover sql.NullString
	err := tx.QueryRowContext(ctx, `DELETE FROM books WHERE id = ? RETURNING cover_path`, id).Scan(&cover)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return cover.String, err
}

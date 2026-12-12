package books

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"kuchiyose/internal/sources"
)

// ApplyFetched は、情報源から取った本の情報 rec を本 id に書く(§5.2・§7)。
//
//   - 手で直した印の付いた項目は書き換えない。
//   - rec で空の項目は書き換えない(情報源に値が無いだけで、今の値を消さない)。
//   - 書いた項目には、取った情報源と日時を記録する(book_fields.source・fetched_at)。値が今と同じでも記録する
//     (本の画面に「最後に引いた日時と情報源」を出すため)。
//   - タイトルが埋まれば「情報待ち」を「確定」にする。
//   - 版(version)は増やさない。版は APK の操作との食い違いを見るためのもので(§17.5)、
//     引き直しで書誌が変わっても、APK の持ち方・読んだの変更と食い違いにしないため。変更番号はトリガーが付ける。
//
// rec の ISBN が本の ISBN と違えば ErrInvalid。本が無ければ ErrNotFound。
func (s *Store) ApplyFetched(ctx context.Context, id string, rec *sources.Record) (*Book, error) {
	if rec == nil {
		return nil, fmt.Errorf("%w: no record", ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	old, err := getBook(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if rec.ISBN != "" && old.ISBN != "" && rec.ISBN != old.ISBN {
		return nil, fmt.Errorf("%w: record ISBN %s does not match book ISBN %s", ErrInvalid, rec.ISBN, old.ISBN)
	}
	manual, err := manualSet(ctx, tx, id)
	if err != nil {
		return nil, err
	}

	nb := *old
	nb.Authors = slices.Clone(old.Authors)
	var written []string
	for _, f := range sources.Fields {
		if manual[f] || rec.Value(f) == "" {
			continue
		}
		setFetched(&nb, rec, f)
		written = append(written, f)
	}
	if nb.InfoStatus == Pending && nb.Title != "" {
		nb.InfoStatus = Confirmed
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
	now := s.stamp()
	if len(changed) > 0 || nb.InfoStatus != old.InfoStatus {
		if _, err := tx.ExecContext(ctx, `UPDATE books SET
    title = ?, title_reading = ?, subtitle = ?, title_norm = ?, title_reading_norm = ?,
    series = ?, series_norm = ?, volume = ?, volume_number = ?, edition_name = ?, publisher = ?,
    release_date = ?, language = ?, info_status = ?, updated_at = ?
WHERE id = ?`,
			nb.Title, nb.TitleReading, nb.Subtitle, nb.TitleNorm, nb.TitleReadingNorm,
			nb.Series, nb.SeriesKey, nb.Volume, nullInt(nb.VolumeNumber), nb.EditionName, nb.Publisher,
			nullString(nb.ReleaseDate), nb.Language, string(nb.InfoStatus), now, id); err != nil {
			return nil, err
		}
		if slices.Contains(changed, "authors") {
			if err := writeAuthors(ctx, tx, id, nb.Authors); err != nil {
				return nil, err
			}
		}
	}
	for _, f := range written {
		if _, err := tx.ExecContext(ctx, `INSERT INTO book_fields (book_id, field, is_manual, source, fetched_at)
VALUES (?, ?, 0, ?, ?)
ON CONFLICT (book_id, field) DO UPDATE SET source = excluded.source, fetched_at = excluded.fetched_at`,
			id, f, rec.SourceOf(f), now); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

// setFetched は、rec の項目 f を b に入れる。
func setFetched(b *Book, rec *sources.Record, f string) {
	switch f {
	case "title":
		b.Title = rec.Title
	case "title_reading":
		b.TitleReading = rec.TitleReading
	case "subtitle":
		b.Subtitle = rec.Subtitle
	case "series":
		b.Series = rec.Series
	case "volume":
		b.Volume = rec.Volume
	case "edition_name":
		b.EditionName = rec.EditionName
	case "publisher":
		b.Publisher = rec.Publisher
	case "release_date":
		b.ReleaseDate = rec.ReleaseDate
	case "language":
		b.Language = rec.Language
	case "authors":
		b.Authors = b.Authors[:0]
		for _, a := range rec.Authors {
			b.Authors = append(b.Authors, Author{Name: a.Name, Role: a.Role})
		}
	default:
		panic("books: unknown field " + f)
	}
}

func manualSet(ctx context.Context, q querier, id string) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT field FROM book_fields WHERE book_id = ? AND is_manual = 1`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]bool{}
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			return nil, err
		}
		m[f] = true
	}
	return m, rows.Err()
}

// FieldRecord は、本の 1 つの項目の記録(§6.1 の「手で直した印」「取得の記録」)。
type FieldRecord struct {
	Field  string
	Manual bool
	// 最後に値を取った情報源と日時。取ったことが無ければ空と零値。
	Source    string
	FetchedAt time.Time
}

// FieldRecords は、本 id の項目の記録を、項目の名前の順に返す(本の画面の「最後に引いた日時と情報源」)。
func (s *Store) FieldRecords(ctx context.Context, id string) ([]FieldRecord, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT field, is_manual, source, fetched_at FROM book_fields WHERE book_id = ? ORDER BY field`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FieldRecord
	for rows.Next() {
		var fr FieldRecord
		var src, at sql.NullString
		if err := rows.Scan(&fr.Field, &fr.Manual, &src, &at); err != nil {
			return nil, err
		}
		fr.Source = src.String
		if at.Valid {
			if fr.FetchedAt, err = time.Parse(timeLayout, at.String); err != nil {
				return nil, err
			}
		}
		out = append(out, fr)
	}
	return out, rows.Err()
}

// SaveSourceResult は、情報源への 1 回の問い合わせの結果を source_results に書く(§5.2: 結果を保存し、
// 同じ ISBN を何度も問い合わせない)。同じ情報源・同じ問い合わせの前の結果は置き換える。
// 応答の中身は、見つかったときだけ書く。
func (s *Store) SaveSourceResult(ctx context.Context, r sources.Result) error {
	if r.Source == "" || r.Query == "" || (r.QueryKind != "isbn" && r.QueryKind != "title") {
		return fmt.Errorf("%w: source result %q %q %q", ErrInvalid, r.Source, r.QueryKind, r.Query)
	}
	switch r.Outcome {
	case sources.Found, sources.NotFound, sources.Failed:
	default:
		return fmt.Errorf("%w: outcome %q", ErrInvalid, r.Outcome)
	}
	var payload any
	ct := ""
	if r.Outcome == sources.Found {
		payload, ct = r.Payload, r.ContentType
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO source_results (source, query_kind, query, outcome, payload, content_type, fetched_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (source, query_kind, query) DO UPDATE SET
    outcome = excluded.outcome, payload = excluded.payload, content_type = excluded.content_type, fetched_at = excluded.fetched_at`,
		r.Source, r.QueryKind, r.Query, string(r.Outcome), payload, ct, s.stamp())
	return err
}

// StoredResult は、保存した問い合わせの結果。
type StoredResult struct {
	Outcome     sources.Outcome
	Payload     []byte
	ContentType string
	FetchedAt   time.Time
}

// SourceResult は、保存した問い合わせの結果を返す。無ければ ErrNotFound。
// 保存した結果をいつまで使うか(問い合わせ直すか)は、呼ぶ側(スキャン・毎日の引き直し)が FetchedAt で決める。
func (s *Store) SourceResult(ctx context.Context, source, kind, query string) (*StoredResult, error) {
	var r StoredResult
	var outcome, at string
	err := s.db.QueryRowContext(ctx, `SELECT outcome, payload, content_type, fetched_at FROM source_results
WHERE source = ? AND query_kind = ? AND query = ?`, source, kind, query).Scan(&outcome, &r.Payload, &r.ContentType, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.Outcome = sources.Outcome(outcome)
	if r.FetchedAt, err = time.Parse(timeLayout, at); err != nil {
		return nil, err
	}
	return &r, nil
}

// AddFromSource は、情報源で見つけた本 rec を登録する(書名で探して入れる、§14・§16.1)。
// 持ち方・形などは in のものを使い、書誌の項目は rec から書く(手で直した印は付けず、取った情報源を記録する)。
// in の書誌の項目と ISBN は使わない。rec に ISBN があれば、買う予定の本を「持っている」で入れたときは
// AddByISBN と同じに移す(移した本の書誌はそのまま)。rec にタイトルが無ければ ErrInvalid。
func (s *Store) AddFromSource(ctx context.Context, in Input, rec *sources.Record) (*AddResult, error) {
	if rec == nil || strings.TrimSpace(rec.Title) == "" {
		return nil, fmt.Errorf("%w: title is required", ErrInvalid)
	}
	add := Input{ISBN: rec.ISBN, Ownership: in.Ownership, FormatPaper: in.FormatPaper, FormatEbook: in.FormatEbook,
		IsRead: in.IsRead, Copies: in.Copies, Location: in.Location, Memo: in.Memo, Tags: in.Tags}
	res, err := s.add(ctx, add, Pending, false)
	if err != nil || res.MovedFromWanted {
		return res, err
	}
	b, err := s.ApplyFetched(ctx, res.Book.ID, rec)
	if err != nil {
		return nil, err
	}
	res.Book = b
	return res, nil
}

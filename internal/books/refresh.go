package books

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"kuchiyose/internal/isbn"
	"kuchiyose/internal/normalize"
	"kuchiyose/internal/sources"
)

// 毎日の引き直しの対象の決まり(§7)。
const (
	// PendingRefreshDays は、情報待ちの本を引き直す日数(登録から)。過ぎたら止める(PendingExpired)。
	PendingRefreshDays = 90
	// ReleaseRefreshDays は、発売日を過ぎても引き直す日数(発売前の仮の情報が正式な情報に変わるため)。
	ReleaseRefreshDays = 30
)

// RefreshReason は、本が引き直しの対象になったわけ。
type RefreshReason string

const (
	ReasonPending RefreshReason = "pending" // 情報待ち(登録から PendingRefreshDays 日まで)
	ReasonRelease RefreshReason = "release" // 発売日が先か、発売から ReleaseRefreshDays 日まで
	ReasonNoCover RefreshReason = "no_cover"
)

// RefreshTarget は、引き直す本。
type RefreshTarget struct {
	ID     string
	ISBN   string
	Reason RefreshReason
}

// TargetOptions は、引き直しの対象の選び方。
type TargetOptions struct {
	// 表紙の無い本も対象にする(§7)。表紙を付ける処理(後の PR)ができるまでは false にしておく。
	// 今は全部の本に表紙が無いので、true にすると全部の本が毎日の対象になる。
	IncludeNoCover bool
	// 返す数の上限。0 以下なら上限なし。
	Limit int
}

// dayStamp は、now の日付から days 日前の日付("YYYY-MM-DD")を返す。
func dayStamp(now time.Time, days int) string {
	return now.AddDate(0, 0, -days).Format("2006-01-02")
}

// RefreshTargets は、毎日の引き直しの対象の本を返す(§7)。ISBN の無い本は引けないので入れない。
// 情報待ち → 発売日 → 表紙の順に優先し、同じ優先のなかでは長く試していない本から並べる(上限で切っても順に回るように)。
//
//   - 情報待ち: 登録から PendingRefreshDays 日まで。過ぎた本は止める(PendingExpired で分かる)。
//   - 発売日: 発売日が今日より先か、発売から ReleaseRefreshDays 日まで。年・年月だけの発売日は、
//     その期間の終わり(年末・月末)を発売日とみなす。
func (s *Store) RefreshTargets(ctx context.Context, now time.Time, o TargetOptions) ([]RefreshTarget, error) {
	pendingSince := now.UTC().AddDate(0, 0, -PendingRefreshDays).Format(timeLayout)
	releaseSince := dayStamp(now, ReleaseRefreshDays)
	noCover := 0
	if o.IncludeNoCover {
		noCover = 1
	}
	q := `SELECT id, isbn, reason FROM (
  SELECT b.id, b.isbn,
    CASE
      WHEN b.info_status = 'pending' AND b.created_at >= ?1 THEN 0
      WHEN b.release_date IS NOT NULL AND (CASE length(b.release_date)
             WHEN 4 THEN b.release_date || '-99-99'
             WHEN 7 THEN b.release_date || '-99'
             ELSE b.release_date END) >= ?2 THEN 1
      WHEN ?3 = 1 AND b.cover_path IS NULL THEN 2
    END AS reason,
    r.attempted_at, b.rowid AS rid
  FROM books b LEFT JOIN book_refresh r ON r.book_id = b.id
  WHERE b.isbn IS NOT NULL
)
WHERE reason IS NOT NULL
ORDER BY reason, attempted_at IS NOT NULL, attempted_at, rid`
	args := []any{pendingSince, releaseSince, noCover}
	if o.Limit > 0 {
		q += ` LIMIT ?4`
		args = append(args, o.Limit)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RefreshTarget
	for rows.Next() {
		var t RefreshTarget
		var reason int
		if err := rows.Scan(&t.ID, &t.ISBN, &reason); err != nil {
			return nil, err
		}
		t.Reason = []RefreshReason{ReasonPending, ReasonRelease, ReasonNoCover}[reason]
		out = append(out, t)
	}
	return out, rows.Err()
}

// PendingExpired は、情報待ちのまま PendingRefreshDays 日を過ぎ、毎日の引き直しを止めた本かを返す(§7: 本の画面に出す)。
// 「今すぐ引き直す」では、止めた本も引ける。
func PendingExpired(b *Book, now time.Time) bool {
	return b.InfoStatus == Pending && b.CreatedAt.Before(now.AddDate(0, 0, -PendingRefreshDays))
}

// RefreshRecord は、本の最後の引き直しの記録。
type RefreshRecord struct {
	AttemptedAt time.Time
	Outcome     sources.Outcome
	Error       string
}

// RecordRefresh は、本 id の引き直しを試した記録を書く(前の記録は置き換える)。errText は失敗のわけ。
func (s *Store) RecordRefresh(ctx context.Context, id string, outcome sources.Outcome, errText string) error {
	if err := validOutcome(outcome); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO book_refresh (book_id, attempted_at, outcome, error) VALUES (?, ?, ?, ?)
ON CONFLICT (book_id) DO UPDATE SET attempted_at = excluded.attempted_at, outcome = excluded.outcome, error = excluded.error`,
		id, s.stamp(), string(outcome), truncate(errText, maxErrorText))
	return err
}

// LastRefresh は、本 id の最後の引き直しの記録を返す。試したことが無ければ ErrNotFound。
func (s *Store) LastRefresh(ctx context.Context, id string) (*RefreshRecord, error) {
	var r RefreshRecord
	var at, outcome string
	err := s.db.QueryRowContext(ctx, `SELECT attempted_at, outcome, error FROM book_refresh WHERE book_id = ?`, id).
		Scan(&at, &outcome, &r.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.Outcome = sources.Outcome(outcome)
	if r.AttemptedAt, err = time.Parse(timeLayout, at); err != nil {
		return nil, err
	}
	return &r, nil
}

// maxErrorText は、記録に残す失敗のわけの長さの上限(バイト)。情報源の応答の文が長くても表が大きくならないように。
const maxErrorText = 500

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	// 文字の途中で切らない。
	for n > 0 && s[n]&0xc0 == 0x80 {
		n--
	}
	return s[:n]
}

func validOutcome(o sources.Outcome) error {
	switch o {
	case sources.Found, sources.NotFound, sources.Failed:
		return nil
	}
	return fmt.Errorf("%w: outcome %q", ErrInvalid, o)
}

// SeriesToSearch は、新刊を探すシリーズ(§15)を、長く探していないものから最大 limit 個返す(0 以下なら全部)。
// 持っている本があり、持っている最大の巻(数字の巻)が 1 以上のシリーズだけ。
func (s *Store) SeriesToSearch(ctx context.Context, limit int) ([]SeriesSummary, error) {
	all, err := s.AllSeries(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT series_key, searched_at FROM series_searches`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	searched := map[string]string{}
	for rows.Next() {
		var k, at string
		if err := rows.Scan(&k, &at); err != nil {
			return nil, err
		}
		searched[k] = at
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []SeriesSummary
	for _, sr := range all {
		if sr.OwnedMax >= 1 {
			out = append(out, sr)
		}
	}
	// 探したことの無いもの("" が先)、次に古いもの。
	slices.SortStableFunc(out, func(a, b SeriesSummary) int { return cmp.Compare(searched[a.Key], searched[b.Key]) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// RecordSeriesSearch は、シリーズ key の新刊を探した記録を書く(前の記録は置き換える)。
func (s *Store) RecordSeriesSearch(ctx context.Context, key string, outcome sources.Outcome, errText string) error {
	if key == "" {
		return fmt.Errorf("%w: empty series key", ErrInvalid)
	}
	if err := validOutcome(outcome); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO series_searches (series_key, searched_at, outcome, error) VALUES (?, ?, ?, ?)
ON CONFLICT (series_key) DO UPDATE SET searched_at = excluded.searched_at, outcome = excluded.outcome, error = excluded.error`,
		key, s.stamp(), string(outcome), truncate(errText, maxErrorText))
	return err
}

// NewRelease は、新刊の一覧に入れる本(§6.2・§15)。
type NewRelease struct {
	// ISBN-13。分からなければ空。
	ISBN        string
	Title       string
	Series      string
	Volume      string
	ReleaseDate string
}

// AddNewRelease は、新刊の一覧に本を入れる(§15)。入れたら true。
// 同じ本は 2 回入れない。答えた本(入れた・入れない)も、もう一度は入れない。次のときは入れずに false を返す:
//
//   - 同じ鍵の行がある。鍵は、シリーズと数字の巻が分かれば "series:<整えたシリーズ名>:<巻の番号>"、
//     無ければ "isbn:<ISBN>"(ISBN で引き直したときに ISBN が付いても、同じ鍵になるように、シリーズと巻を先にする)。
//   - 同じ ISBN の行が一覧にある。
//   - 同じ ISBN の本、または同じシリーズ・同じ巻の本が登録済み(持っている・買う予定・手放した)。
//
// シリーズと数字の巻も ISBN も無いものは ErrInvalid。
func (s *Store) AddNewRelease(ctx context.Context, nr NewRelease) (bool, error) {
	code := ""
	if nr.ISBN != "" {
		c, err := isbn.Parse(nr.ISBN)
		if err != nil {
			return false, fmt.Errorf("%w: isbn: %w", ErrInvalid, err)
		}
		code = c
	}
	seriesKey := normalize.SeriesKey(nr.Series)
	vol, hasVol := normalize.VolumeNumber(nr.Volume)
	var key string
	switch {
	case seriesKey != "" && hasVol:
		key = "series:" + seriesKey + ":" + strconv.Itoa(vol)
	case code != "":
		key = "isbn:" + code
	default:
		return false, fmt.Errorf("%w: new release needs series and volume, or ISBN", ErrInvalid)
	}
	if nr.ReleaseDate != "" && !releaseDate.MatchString(nr.ReleaseDate) {
		return false, fmt.Errorf("%w: release date %q", ErrInvalid, nr.ReleaseDate)
	}

	// 登録済みの本との比べは、数字の巻が分かるときだけ(巻の無い本どうしを同じ本としない)。
	bookSeries := ""
	if hasVol {
		bookSeries = seriesKey
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT
  (SELECT count(*) FROM new_releases WHERE dedupe_key = ?1 OR (?2 <> '' AND isbn = ?2)) +
  (SELECT count(*) FROM books WHERE (?2 <> '' AND isbn = ?2)
                                 OR (?3 <> '' AND series_norm = ?3 AND volume_number = ?4))`,
		key, code, bookSeries, vol).Scan(&n); err != nil {
		return false, err
	}
	if n > 0 {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO new_releases (dedupe_key, isbn, title, series, volume, release_date, found_at)
VALUES (?, ?, ?, ?, ?, ?, ?)`, key, nullString(code), nr.Title, nr.Series, nr.Volume, nullString(nr.ReleaseDate), s.stamp()); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// Setting は、設定 key の値を返す(§4: 引き直しの時刻など)。無ければ ("", false)。
func (s *Store) Setting(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

// SetSetting は、設定 key に値を書く。
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	if key == "" {
		return fmt.Errorf("%w: empty setting key", ErrInvalid)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, key, value, s.stamp())
	return err
}

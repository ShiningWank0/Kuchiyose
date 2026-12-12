package books

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ReleaseAnswer は、新刊の一覧の答え(§6.2・§15)。
type ReleaseAnswer string

const (
	Unanswered ReleaseAnswer = "unanswered"
	// ReleaseAdded は「買う予定に入れる」と答えたこと。
	ReleaseAdded ReleaseAnswer = "added"
	// ReleaseDeclined は「入れない」と答えたこと。
	ReleaseDeclined ReleaseAnswer = "declined"
)

// ListedRelease は、新刊の一覧の 1 行。
type ListedRelease struct {
	ID int64
	NewRelease
	FoundAt time.Time
	Answer  ReleaseAnswer
	// 答えた日時。答えていなければゼロ。
	AnsweredAt time.Time
	// 「買う予定に入れる」で作った本。無い(消した)ときは空。
	BookID string
}

// ReleasePage は、新刊の一覧の 1 ページ。
type ReleasePage struct {
	Releases []ListedRelease
	// 条件(答えていない / 答えた)に合う行の全部の数(ページ分けに使う)。
	Total int
}

// NewReleases は、新刊の一覧の 1 ページを返す(§15)。answered が false なら答えていない行を、発売日の早い順
// (発売日の無いものは後)に返す。true なら答えた行(答えた新刊)を、答えた日時の新しい順に返す。
// 答えた新刊は消さずに増え続けるので、1 回に読む数は本の一覧と同じ上限で切る:
// limit が 0 以下なら DefaultLimit、MaxLimit より大きければ MaxLimit。offset は飛ばす行の数。
func (s *Store) NewReleases(ctx context.Context, answered bool, limit, offset int) (*ReleasePage, error) {
	if limit <= 0 {
		limit = DefaultLimit
	}
	limit = min(limit, MaxLimit)
	offset = max(offset, 0)
	where, order := `answer = 'unanswered'`, `release_date IS NULL, release_date, found_at, id`
	if answered {
		where, order = `answer <> 'unanswered'`, `answered_at DESC, id DESC`
	}
	page := &ReleasePage{}
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM new_releases WHERE `+where).Scan(&page.Total); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, coalesce(isbn, ''), title, series, volume, coalesce(release_date, ''),
  found_at, answer, coalesce(answered_at, ''), coalesce(book_id, '')
FROM new_releases WHERE `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r ListedRelease
		var found, answer, answeredAt string
		if err := rows.Scan(&r.ID, &r.ISBN, &r.Title, &r.Series, &r.Volume, &r.ReleaseDate, &found, &answer,
			&answeredAt, &r.BookID); err != nil {
			return nil, err
		}
		r.Answer = ReleaseAnswer(answer)
		if r.FoundAt, err = time.Parse(timeLayout, found); err != nil {
			return nil, err
		}
		if answeredAt != "" {
			if r.AnsweredAt, err = time.Parse(timeLayout, answeredAt); err != nil {
				return nil, err
			}
		}
		page.Releases = append(page.Releases, r)
	}
	return page, rows.Err()
}

// UnansweredReleases は、答えていない新刊の数を返す(§15: 画面の上に数字で出す)。
func (s *Store) UnansweredReleases(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM new_releases WHERE answer = 'unanswered'`).Scan(&n)
	return n, err
}

// AddReleaseToWanted は、新刊 id を買う予定の本として入れ、答えを「入れた」にする(§15)。
// 答えていない行と「入れない」にした行(後から入れ直す)に使える。入れた本を返す。
// 行が無ければ ErrNotFound、もう入れた行なら ErrExists。
// 本は、ISBN があれば「情報待ち」(毎日の引き直しで埋まる)、無ければ「確定」で、紙の本として作る。
func (s *Store) AddReleaseToWanted(ctx context.Context, id int64) (*Book, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var nr NewRelease
	var answer string
	err = tx.QueryRowContext(ctx, `SELECT coalesce(isbn, ''), title, series, volume, coalesce(release_date, ''), answer
FROM new_releases WHERE id = ?`, id).Scan(&nr.ISBN, &nr.Title, &nr.Series, &nr.Volume, &nr.ReleaseDate, &answer)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if ReleaseAnswer(answer) == ReleaseAdded {
		return nil, ErrExists
	}
	b := &Book{ISBN: nr.ISBN, Title: nr.Title, Series: nr.Series, Volume: nr.Volume, ReleaseDate: nr.ReleaseDate,
		Ownership: Wanted, FormatPaper: true, Copies: 1, InfoStatus: Confirmed}
	if b.ISBN != "" {
		b.InfoStatus = Pending
	}
	if err := prepare(b); err != nil {
		return nil, err
	}
	now := s.stamp()
	if err := insertBook(ctx, tx, b, nil, now); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE new_releases SET answer = 'added', answered_at = ?, book_id = ? WHERE id = ?`,
		now, b.ID, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, b.ID)
}

// DeclineRelease は、答えていない新刊 id の答えを「入れない」にする(§15)。
// 行が無ければ ErrNotFound、もう答えた行なら ErrExists。
func (s *Store) DeclineRelease(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE new_releases SET answer = 'declined', answered_at = ?
WHERE id = ? AND answer = 'unanswered'`, s.stamp(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	var one int
	err = s.db.QueryRowContext(ctx, `SELECT 1 FROM new_releases WHERE id = ?`, id).Scan(&one)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ErrNotFound
	case err != nil:
		return err
	}
	return fmt.Errorf("%w: new release %d is already answered", ErrExists, id)
}

package books

import (
	"context"
	"fmt"
	"strings"

	"kuchiyose/internal/isbn"
	"kuchiyose/internal/normalize"
)

// SortKey は、一覧の並べ方(§11)。
type SortKey string

const (
	SortTitle    SortKey = "title"    // タイトル(読み)。読みが無ければタイトル
	SortAuthor   SortKey = "author"   // 最初の著者
	SortCreated  SortKey = "created"  // 登録日
	SortReleased SortKey = "released" // 発売日。分からない本は向きにかかわらず最後
)

// Format は、形での絞り込み。
type Format string

const (
	FormatAny   Format = ""
	FormatPaper Format = "paper" // 紙の印がある本(電子と両方の本も入る)
	FormatEbook Format = "ebook" // 電子の印がある本(紙と両方の本も入る)
)

// 1 回に返す本の数。
const (
	DefaultLimit = 50
	MaxLimit     = 200
)

// Query は、一覧と検索の条件(§11)。空の項目は絞り込まない。
type Query struct {
	// タイトル・タイトルの読み・著者・シリーズ・ISBN・置き場所のどれかに含む本。
	// 全角・半角、ひらがな・カタカナの違いは無視する。
	Text      string
	Ownership Ownership
	Format    Format
	// nil なら絞り込まない。false で「まだ読んでいない」(積んだままの本)。
	Read *bool
	// 全部のタグが付いた本。
	Tags []string
	// 空なら SortTitle。
	Sort SortKey
	Desc bool
	// 0 なら DefaultLimit。MaxLimit より大きければ MaxLimit。
	Limit  int
	Offset int
}

// Page は、一覧の 1 ページ。
type Page struct {
	Books []*Book
	// 条件に合う本の全部の数(ページ分けに使う)。
	Total int
}

// escapeLike は、LIKE の '%'・'_' と、逃がしの文字 '\' を逃がす。
func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// List は、条件に合う本を並べて返す(§11)。
func (s *Store) List(ctx context.Context, q Query) (*Page, error) {
	var where []string
	var args []any

	if text := strings.TrimSpace(q.Text); text != "" {
		var or []string
		if n := normalize.Search(text); n != "" {
			like := "%" + escapeLike(n) + "%"
			or = append(or,
				`b.title_norm LIKE ? ESCAPE '\'`,
				`b.title_reading_norm LIKE ? ESCAPE '\'`,
				`EXISTS (SELECT 1 FROM book_authors a WHERE a.book_id = b.id AND a.name_norm LIKE ? ESCAPE '\')`)
			args = append(args, like, like, like)
		}
		// シリーズは比べる用の形(空白・記号・版の語を除いたもの)で持っているので、語も同じ形にする。
		if k := normalize.SeriesKey(text); k != "" {
			or = append(or, `b.series_norm LIKE ? ESCAPE '\'`)
			args = append(args, "%"+escapeLike(k)+"%")
		}
		// ISBN はハイフン入りでも探せるように整える。ISBN-10 なら ISBN-13 に直す。
		if c := isbn.Clean(text); c != "" && strings.Trim(c, "0123456789X") == "" {
			if code, err := isbn.ToISBN13(c); err == nil {
				c = code
			}
			or = append(or, `b.isbn LIKE ? ESCAPE '\'`)
			args = append(args, "%"+escapeLike(c)+"%")
		}
		// 置き場所は自由な文字なので、打った語のままで探す(英字の大小は LIKE が無視する)。
		or = append(or, `b.location LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLike(text)+"%")
		where = append(where, "("+strings.Join(or, " OR ")+")")
	}
	if q.Ownership != "" {
		if !q.Ownership.valid() {
			return nil, fmt.Errorf("%w: ownership %q", ErrInvalid, q.Ownership)
		}
		where = append(where, `b.ownership = ?`)
		args = append(args, string(q.Ownership))
	}
	switch q.Format {
	case FormatAny:
	case FormatPaper:
		where = append(where, `b.format_paper = 1`)
	case FormatEbook:
		where = append(where, `b.format_ebook = 1`)
	default:
		return nil, fmt.Errorf("%w: format %q", ErrInvalid, q.Format)
	}
	if q.Read != nil {
		where = append(where, `b.is_read = ?`)
		args = append(args, *q.Read)
	}
	for _, t := range q.Tags {
		where = append(where,
			`EXISTS (SELECT 1 FROM book_tags bt JOIN tags t ON t.id = bt.tag_id WHERE bt.book_id = b.id AND t.name = ?)`)
		args = append(args, strings.TrimSpace(t))
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}

	dir := "ASC"
	if q.Desc {
		dir = "DESC"
	}
	var order string
	switch q.Sort {
	case SortTitle, "":
		order = `CASE WHEN b.title_reading_norm <> '' THEN b.title_reading_norm ELSE b.title_norm END ` + dir
	case SortAuthor:
		// 著者の無い本は最後。
		order = `(SELECT a.name_norm FROM book_authors a WHERE a.book_id = b.id AND a.position = 0) IS NULL, ` +
			`(SELECT a.name_norm FROM book_authors a WHERE a.book_id = b.id AND a.position = 0) ` + dir
	case SortCreated:
		order = `b.created_at ` + dir
	case SortReleased:
		order = `b.release_date IS NULL, b.release_date ` + dir
	default:
		return nil, fmt.Errorf("%w: sort %q", ErrInvalid, q.Sort)
	}
	// 同じ値のときは登録の順(rowid)で、ページをまたいでも順が変わらないようにする。
	order += `, b.rowid ` + dir

	limit := q.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	limit = min(limit, MaxLimit)
	offset := max(q.Offset, 0)

	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM books b`+cond, args...).Scan(&total); err != nil {
		return nil, err
	}
	bs, err := queryBooks(ctx, s.db,
		`SELECT `+bookColumns+` FROM books b`+cond+` ORDER BY `+order+` LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	return &Page{Books: bs, Total: total}, nil
}

// CountByOwnership は、持ち方ごとの本の数を返す(一覧のタブに出す)。本の無い持ち方は 0。
func (s *Store) CountByOwnership(ctx context.Context) (map[Ownership]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT ownership, count(*) FROM books GROUP BY ownership`)
	if err != nil {
		return nil, fmt.Errorf("count by ownership: %w", err)
	}
	defer rows.Close()
	out := map[Ownership]int{Owned: 0, Wanted: 0, Released: 0}
	for rows.Next() {
		var o string
		var n int
		if err := rows.Scan(&o, &n); err != nil {
			return nil, fmt.Errorf("count by ownership: %w", err)
		}
		out[Ownership(o)] = n
	}
	return out, rows.Err()
}

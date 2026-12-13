package books

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// この file は、APK と送受信する処理(§17.1・§17.5・§17.6)。
// JSON の形は、そのまま API の形になる(internal/server はこれを読み書きするだけ)。

// CopyBook は、APK の手元の写し(§17.6)の 1 冊。写しに持つ項目だけを入れる。
type CopyBook struct {
	ID string `json:"id"`
	// ISBN-13。無ければ空。
	ISBN string `json:"isbn"`
	// 表示用の、整える前のタイトルとシリーズ(最大 CopyTextMaxRunes 文字)。
	// 本棚に出すのと、§17.5 の「登録し直す」で元の書き方のまま送り直すのに使う。
	Title  string `json:"title"`
	Series string `json:"series"`
	// 探す用に整えたタイトルとシリーズ(normalize.Search・normalize.SeriesKey)。
	TitleNorm   string    `json:"title_norm"`
	SeriesNorm  string    `json:"series_norm"`
	Volume      string    `json:"volume"`
	EditionName string    `json:"edition_name"`
	Ownership   Ownership `json:"ownership"`
	FormatPaper bool      `json:"format_paper"`
	FormatEbook bool      `json:"format_ebook"`
	IsRead      bool      `json:"is_read"`
	// タグの名前。無ければ空の並び(null にしない)。
	Tags    []string `json:"tags"`
	Version int      `json:"version"`
}

// CopyTextMaxRunes は、写しの title・series の長さの上限(文字)。本の画面の入力欄の上限(maxlength)と同じ。
// 情報源や CSV から入った本はこれより長いことがあるので、写しでは切る(サーバーの本はそのまま)。
const CopyTextMaxRunes = 500

// clipRunes は、s を最大 n 文字にする。
func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func copyOf(b *Book) CopyBook {
	tags := b.Tags
	if tags == nil {
		tags = []string{}
	}
	return CopyBook{
		ID: b.ID, ISBN: b.ISBN, Title: clipRunes(b.Title, CopyTextMaxRunes), Series: clipRunes(b.Series, CopyTextMaxRunes),
		TitleNorm: b.TitleNorm, SeriesNorm: b.SeriesKey,
		Volume: b.Volume, EditionName: b.EditionName, Ownership: b.Ownership,
		FormatPaper: b.FormatPaper, FormatEbook: b.FormatEbook, IsRead: b.IsRead,
		Tags: tags, Version: b.Version,
	}
}

// ---- 写しの取り直し(§17.6) ----

// 1 回に返す数。1 冊 150 バイト程度なので、上限でも 150KB ほど。
const (
	DefaultChangesLimit = 500
	MaxChangesLimit     = 1000
)

// Cursor は、変更の並び(変更番号・ID の順)の中の位置。この位置より後を返す。
//
// 1 つの文で変わった本は同じ変更番号になる(タグの名前を変えたときなど)ので、
// 番号だけでは途中で切れない。ID も持って、同じ番号の途中から続けられるようにする。
type Cursor struct {
	// Full は、最初の 1 回の取り直し(全部を取る)のとき true。手元に何も無いので、消えた本は返さない。
	Full bool
	Seq  int64
	// ID が空なら、変更番号 Seq までを全部取り終えた位置(Seq より大きい番号から返す)。
	ID string
}

// StartCursor は、前回覚えた変更番号 since から始める位置を返す。0 なら最初の 1 回(全部)。
func StartCursor(since int64) Cursor { return Cursor{Full: since == 0, Seq: since} }

// String は、続きを取るときに API に渡す文字列("f.12.<ID>" など)を返す。
func (c Cursor) String() string {
	mode := "d"
	if c.Full {
		mode = "f"
	}
	return mode + "." + strconv.FormatInt(c.Seq, 10) + "." + c.ID
}

// ErrBadCursor は、ParseCursor に渡した文字列が Cursor.String の形でないときの誤り。
var ErrBadCursor = errors.New("books: bad cursor")

// ParseCursor は、Cursor.String の文字列を読む。
func ParseCursor(s string) (Cursor, error) {
	mode, rest, ok1 := strings.Cut(s, ".")
	seq, id, ok2 := strings.Cut(rest, ".")
	n, err := strconv.ParseInt(seq, 10, 64)
	if !ok1 || !ok2 || (mode != "f" && mode != "d") || err != nil || n < 0 || (id != "" && !uuidRe.MatchString(id)) {
		return Cursor{}, ErrBadCursor
	}
	return Cursor{Full: mode == "f", Seq: n, ID: id}, nil
}

// Changes は、写しの取り直しの 1 回分。
type Changes struct {
	// Reset が true なら、APK は手元の写しを空にしてから、この応答の Books を入れる(§17.6)。
	// 渡された変更番号(since か、取り直しの途中の cursor)が、サーバーが消した本の印の範囲にかかり、
	// その間に消えた本を Removed で返せないときに true になる。このときの応答は、最初の 1 回(全部)の 1 回目と同じ中身で、
	// 続きは Next でふつうに取る(続きの応答では false)。
	Reset bool `json:"reset"`
	// 足すか置き換える本。
	Books []CopyBook `json:"books"`
	// 写しから消す本の ID。消した本と、買う予定に変わった本(写しに持たないため)。
	Removed []string `json:"removed"`
	// 続きがあれば true。Next を渡して続きを取る。
	HasMore bool   `json:"has_more"`
	Next    string `json:"next,omitempty"`
	// 続きが無いとき(HasMore が false)だけ入る。APK は次の取り直しのためにこれを覚える。
	ChangeSeq *int64 `json:"change_seq,omitempty"`
}

// Changes は、位置 from より後の変更を、変更番号・ID の順に最大 limit 件返す。
// 件数は、消した本の分も含めて数える。limit が 1 から MaxChangesLimit の外なら既定の数にする。
// from が消した本の印の範囲にかかれば、全部の取り直しに切り替え、Reset を true にする(§17.6)。
func (s *Store) Changes(ctx context.Context, from Cursor, limit int) (*Changes, error) {
	if limit < 1 || limit > MaxChangesLimit {
		limit = DefaultChangesLimit
	}
	// 消した印の範囲と、変更の読み出しを、同じ読み取りの取引で見る(間に印を消されても食い違わない)。
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	purged, err := purgedSeq(ctx, tx)
	if err != nil {
		return nil, err
	}
	reset := false
	// 変更番号 purged までの印は消した。from.Seq がそれより前なら、from.Seq より後・purged まで に消えた本を返せない。
	if !from.Full && from.Seq < purged {
		from, reset = Cursor{Full: true}, true
	}
	// 本の表と消した印の表を合わせ、位置より後を順に読む。1 件多く読んで、続きがあるかを知る。
	// 消した本(b.id が NULL)と買う予定の本は、消す本として扱う。
	after, args := `change_seq > ?`, []any{from.Seq}
	if from.ID != "" {
		after, args = `change_seq >= ? AND (change_seq > ? OR id > ?)`, []any{from.Seq, from.Seq, from.ID}
	}
	args = append(append(args, args...), limit+1)
	rows, err := tx.QueryContext(ctx, `SELECT u.change_seq, u.id,
    b.id IS NULL OR b.ownership = 'wanted',
    COALESCE(b.isbn, ''), COALESCE(b.title, ''), COALESCE(b.series, ''), COALESCE(b.title_norm, ''), COALESCE(b.series_norm, ''),
    COALESCE(b.volume, ''), COALESCE(b.edition_name, ''), COALESCE(b.ownership, ''),
    COALESCE(b.format_paper, 0), COALESCE(b.format_ebook, 0), COALESCE(b.is_read, 0), COALESCE(b.version, 0)
FROM (
    SELECT change_seq, id FROM books WHERE `+after+`
    UNION ALL
    SELECT change_seq, id FROM book_tombstones WHERE `+after+`
) u LEFT JOIN books b ON b.id = u.id
ORDER BY u.change_seq, u.id
LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := &Changes{Reset: reset, Books: []CopyBook{}, Removed: []string{}}
	pos := from
	n := 0
	for rows.Next() {
		if n == limit {
			out.HasMore = true
			break
		}
		n++
		var (
			c         CopyBook
			removed   bool
			ownership string
			seq       int64
		)
		if err := rows.Scan(&seq, &c.ID, &removed, &c.ISBN, &c.Title, &c.Series, &c.TitleNorm, &c.SeriesNorm,
			&c.Volume, &c.EditionName, &ownership, &c.FormatPaper, &c.FormatEbook, &c.IsRead, &c.Version); err != nil {
			return nil, err
		}
		pos.Seq, pos.ID = seq, c.ID
		switch {
		case removed && from.Full:
			// 最初の 1 回は手元に何も無いので、消す本は返さない(位置だけ進める)。
		case removed:
			out.Removed = append(out.Removed, c.ID)
		default:
			c.Ownership = Ownership(ownership)
			c.Title, c.Series = clipRunes(c.Title, CopyTextMaxRunes), clipRunes(c.Series, CopyTextMaxRunes)
			c.Tags = []string{}
			out.Books = append(out.Books, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := attachCopyTags(ctx, tx, out.Books); err != nil {
		return nil, err
	}
	if out.HasMore {
		out.Next = pos.String()
	} else {
		// 印を消した範囲の番号(purged)までは、残っている本を全部返し終えているので、そこまで進めてよい。
		// こうしないと、最後の変更が消した印だけだったとき、返す番号が purged より前になり、次もまた Reset になる。
		seq := max(pos.Seq, purged)
		out.ChangeSeq = &seq
	}
	return out, nil
}

// attachCopyTags は、写しの本にタグの名前を付ける。
// 本の行と別に読むので、その間にタグが変わることはある。そのときは本の変更番号も進むので、次の取り直しで直る。
func attachCopyTags(ctx context.Context, q querier, bs []CopyBook) error {
	idx := make(map[string]int, len(bs))
	ids := make([]any, 0, len(bs))
	for i, b := range bs {
		idx[b.ID] = i
		ids = append(ids, b.ID)
	}
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		rows, err := q.QueryContext(ctx, `SELECT bt.book_id, t.name FROM book_tags bt JOIN tags t ON t.id = bt.tag_id
WHERE bt.book_id IN (`+placeholders(len(chunk))+`) ORDER BY t.name`, chunk...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, name string
			if err := rows.Scan(&id, &name); err != nil {
				rows.Close()
				return err
			}
			b := &bs[idx[id]]
			b.Tags = append(b.Tags, name)
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}

// ---- 操作の受け取り(§17.1・§17.5) ----

// OpKind は、操作の種類。
type OpKind string

const (
	OpAddISBN      OpKind = "add_isbn"      // ISBN だけで追加
	OpAddManual    OpKind = "add_manual"    // 手入力で追加
	OpSetOwnership OpKind = "set_ownership" // 持ち方の変更
	OpSetRead      OpKind = "set_read"      // 読んだの変更
	OpDelete       OpKind = "delete"        // 削除
	OpCover        OpKind = "cover"         // 表紙の画像(ApplyCover で受け取る)
)

// OpAuthor は、手入力で追加するときの著者。
type OpAuthor struct {
	Name string `json:"name"`
	Role string `json:"role,omitempty"`
}

// OpBook は、追加の操作の本の項目。
// add_isbn では、書誌の項目(タイトル・著者など)は入れない(情報源から埋める)。
type OpBook struct {
	ISBN         string     `json:"isbn,omitempty"`
	Title        string     `json:"title,omitempty"`
	TitleReading string     `json:"title_reading,omitempty"`
	Subtitle     string     `json:"subtitle,omitempty"`
	Series       string     `json:"series,omitempty"`
	Volume       string     `json:"volume,omitempty"`
	EditionName  string     `json:"edition_name,omitempty"`
	Publisher    string     `json:"publisher,omitempty"`
	ReleaseDate  string     `json:"release_date,omitempty"`
	Language     string     `json:"language,omitempty"`
	Authors      []OpAuthor `json:"authors,omitempty"`

	// 空なら「持っている」。
	Ownership Ownership `json:"ownership,omitempty"`
	// 両方 false なら紙。
	FormatPaper bool `json:"format_paper,omitempty"`
	FormatEbook bool `json:"format_ebook,omitempty"`
	IsRead      bool `json:"is_read,omitempty"`
	// 0 なら 1。
	Copies   int      `json:"copies,omitempty"`
	Location string   `json:"location,omitempty"`
	Memo     string   `json:"memo,omitempty"`
	Tags     []string `json:"tags,omitempty"`
}

func (b *OpBook) hasBibliography() bool {
	return b.Title != "" || b.TitleReading != "" || b.Subtitle != "" || b.Series != "" || b.Volume != "" ||
		b.EditionName != "" || b.Publisher != "" || b.ReleaseDate != "" || b.Language != "" || len(b.Authors) > 0
}

func (b *OpBook) input() Input {
	in := Input{
		ISBN: b.ISBN, Title: b.Title, TitleReading: b.TitleReading, Subtitle: b.Subtitle,
		Series: b.Series, Volume: b.Volume, EditionName: b.EditionName, Publisher: b.Publisher,
		ReleaseDate: b.ReleaseDate, Language: b.Language,
		Ownership: b.Ownership, FormatPaper: b.FormatPaper, FormatEbook: b.FormatEbook, IsRead: b.IsRead,
		Copies: b.Copies, Location: b.Location, Memo: b.Memo, Tags: b.Tags,
	}
	for _, a := range b.Authors {
		in.Authors = append(in.Authors, Author{Name: a.Name, Role: a.Role})
	}
	return in
}

// Operation は、APK から届いた 1 つの操作。
type Operation struct {
	// 端末で作った UUID。同じ ID は 1 回だけ反映する。
	OpID string `json:"op_id"`
	Kind OpKind `json:"kind"`

	// 変更・削除の対象の本と、端末が知っていた版(§17.5)。
	BookID      string `json:"book_id,omitempty"`
	BaseVersion int    `json:"base_version,omitempty"`

	// 追加の本。
	Book *OpBook `json:"book,omitempty"`
	// 追加で、同じ ISBN の本が既にあっても登録する(§17.5 の「2 冊目として登録」「登録し直す」)。
	AllowDuplicate bool `json:"allow_duplicate,omitempty"`

	// 持ち方の変更の、新しい持ち方。
	Ownership Ownership `json:"ownership,omitempty"`
	// 読んだの変更の、新しい値。
	IsRead *bool `json:"is_read,omitempty"`
}

var (
	// ErrBadOperation は、操作の形の誤り(要る項目が無い・要らない項目があるなど)。反映も記録もしない。
	ErrBadOperation = errors.New("books: bad operation")
)

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func bad(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrBadOperation}, args...)...)
}

// check は、操作の形を確かめる。値の中身(ISBN の誤りなど)は反映のときに確かめ、OpRejected にする。
func (op *Operation) check() error {
	op.OpID = strings.ToLower(op.OpID)
	if !uuidRe.MatchString(op.OpID) {
		return bad("op_id must be a UUID")
	}
	isAdd := op.Kind == OpAddISBN || op.Kind == OpAddManual
	switch op.Kind {
	case OpAddISBN, OpAddManual, OpSetOwnership, OpSetRead, OpDelete:
	case OpCover:
		// 表紙は画像を本文で送るので、別の道筋(ApplyCover)で受け取る。
		return bad("cover is sent to POST /api/sync/covers")
	default:
		return bad("unknown kind %q", op.Kind)
	}
	if isAdd {
		if op.Book == nil {
			return bad("%s needs book", op.Kind)
		}
		if op.BookID != "" || op.BaseVersion != 0 {
			return bad("%s must not have book_id or base_version", op.Kind)
		}
		if op.Kind == OpAddISBN && op.Book.ISBN == "" {
			return bad("add_isbn needs book.isbn")
		}
		if op.Kind == OpAddISBN && op.Book.hasBibliography() {
			return bad("add_isbn must not have bibliographic fields; use add_manual")
		}
	} else {
		if !uuidRe.MatchString(op.BookID) {
			return bad("%s needs book_id (UUID)", op.Kind)
		}
		if op.BaseVersion < 1 {
			return bad("%s needs base_version", op.Kind)
		}
		if op.Book != nil || op.AllowDuplicate {
			return bad("%s must not have book or allow_duplicate", op.Kind)
		}
	}
	if (op.Ownership != "") != (op.Kind == OpSetOwnership) {
		return bad("ownership is only for set_ownership, and set_ownership needs it")
	}
	if (op.IsRead != nil) != (op.Kind == OpSetRead) {
		return bad("is_read is only for set_read, and set_read needs it")
	}
	return nil
}

// OpStatus は、操作の結果の種類。
type OpStatus string

const (
	// 反映した。
	OpApplied OpStatus = "applied"
	// 追加しようとした本が既にある(§17.5 の 1 つ目): 同じ ISBN の本か、ISBN の無い手入力の追加では
	// 整えたタイトルと巻が同じ本。何もしていない。
	OpDuplicate OpStatus = "duplicate"
	// 対象の本が、端末の知っていた版から変わっていた(§17.5 の 2 つ目)。何もしていない。
	OpChanged OpStatus = "changed"
	// 対象の本が消されていた(§17.5 の 3 つ目)。何もしていない。
	OpDeleted OpStatus = "deleted"
	// 値が決まりに合わない(ISBN の誤りなど)。何もしていない。送り直しても同じ結果になる。
	OpRejected OpStatus = "rejected"
)

// 重なりの結果に入れる、既にある本の数の上限。
const maxExisting = 20

// OpResult は、操作の結果。1 回目に返したものを記録し、同じ op_id がまた来たらそれを返す。
type OpResult struct {
	OpID   string   `json:"op_id"`
	Status OpStatus `json:"status"`
	// 対象の本(追加では作った本・移した本)。
	BookID string `json:"book_id,omitempty"`
	// applied: 反映した後の本。changed: サーバーの今の本(要確認に両方の値を出すため)。
	Book *CopyBook `json:"book,omitempty"`
	// duplicate: 既にある同じ本(同じ ISBN、または ISBN が無ければ同じタイトルと巻。最大 20 冊)。
	Existing []CopyBook `json:"existing,omitempty"`
	// 追加で、買う予定の本を「持っている」に移したとき true(§8)。
	MovedFromWanted bool `json:"moved_from_wanted,omitempty"`
	// rejected の理由。
	Error string `json:"error,omitempty"`
	// 前に受け取った op_id で、記録した結果を返したとき true(記録には入れない)。
	Replayed bool `json:"replayed,omitempty"`

	// removeFile は、確定した後に消す表紙のファイル(削除した本の表紙)。
	removeFile string
}

// ApplyOperation は、操作を 1 回だけ反映し、結果を返す(§17.1・§17.4・§17.5)。
//
// 操作の反映と、applied_operations への記録は 1 つの取引で行う。書く取引は最初から書き込みの鍵を取るので
// (internal/db の _txlock=immediate)、同じ op_id が同時に来ても 2 回は反映しない。
// 形の誤りは ErrBadOperation を返し、記録しない。表紙の操作は ApplyCover で受け取る。
func (s *Store) ApplyOperation(ctx context.Context, op Operation) (*OpResult, error) {
	if err := op.check(); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if prev, err := storedResult(ctx, tx, op.OpID, op.Kind); prev != nil || err != nil {
		return prev, err
	}

	res, err := s.applyTx(ctx, tx, &op)
	if errors.Is(err, ErrInvalid) {
		// 値の誤りは、書く前に見つかる(buildBook・applyPatch・prepare)ので、何も書いていない。
		res, err = &OpResult{Status: OpRejected, BookID: op.BookID, Error: err.Error()}, nil
	}
	if err != nil {
		return nil, err
	}
	if err := s.recordResult(ctx, tx, op.OpID, op.Kind, res); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.removeCoverFile(res.removeFile)
	return res, nil
}

// storedResult は、op_id の記録した結果を返す(replayed を付ける)。記録が無ければ nil, nil。
// 同じ op_id が別の種類に使われていたら ErrBadOperation。
func storedResult(ctx context.Context, q querier, opID string, kind OpKind) (*OpResult, error) {
	var k, stored string
	err := q.QueryRowContext(ctx, `SELECT kind, result FROM applied_operations WHERE op_id = ?`, opID).Scan(&k, &stored)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	case k != string(kind):
		return nil, bad("op_id %s was already used for %s", opID, k)
	}
	var res OpResult
	if err := json.Unmarshal([]byte(stored), &res); err != nil {
		return nil, err
	}
	res.Replayed = true
	return &res, nil
}

// recordResult は、操作の結果を applied_operations に記録する。
func (s *Store) recordResult(ctx context.Context, tx *sql.Tx, opID string, kind OpKind, res *OpResult) error {
	res.OpID = opID
	data, err := json.Marshal(res)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO applied_operations (op_id, kind, book_id, result, applied_at) VALUES (?, ?, ?, ?, ?)`,
		opID, string(kind), nullString(res.BookID), string(data), s.stamp())
	return err
}

// CoverOp は、APK から届いた表紙の操作(§17.1 の「表紙の画像」)。画像は本文で別に送るので、JSON の操作とは分ける。
type CoverOp struct {
	OpID   string
	BookID string
	// JPEG は、internal/covers で書き直した画像。
	JPEG []byte
	// Invalid は、画像として使えなかったわけ(covers.IsBadImage の誤り)。nil でなければ rejected を記録する。
	Invalid error
}

// StoredResult は、op_id の記録した結果を返す。記録が無ければ nil, nil。
// 表紙の操作で、重い画像の書き直しの前に、前に受け取った操作かを確かめるために使う。
func (s *Store) StoredResult(ctx context.Context, opID string, kind OpKind) (*OpResult, error) {
	return storedResult(ctx, s.db, strings.ToLower(opID), kind)
}

// ApplyCover は、表紙の操作を 1 回だけ反映する(自分で撮った表紙として置き換える)。
// 結果は applied(book に写しの本)・deleted(本が消されていた)・rejected(画像として使えない)。
// 表紙は版を増やさず、版を比べない(写しの項目でなく、食い違いを選ぶ値が無いため。後から送った表紙が残る)。
func (s *Store) ApplyCover(ctx context.Context, op CoverOp) (*OpResult, error) {
	op.OpID = strings.ToLower(op.OpID)
	if !uuidRe.MatchString(op.OpID) {
		return nil, bad("op_id must be a UUID")
	}
	if !uuidRe.MatchString(op.BookID) {
		return nil, bad("cover needs book_id (UUID)")
	}
	if op.Invalid == nil && len(op.JPEG) == 0 {
		return nil, bad("cover needs an image")
	}
	var rel string
	if op.Invalid == nil {
		var err error
		if rel, err = s.writeCoverFile(op.BookID, op.JPEG); err != nil {
			return nil, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.removeCoverFile(rel)
		return nil, err
	}
	defer tx.Rollback()
	// 書いたファイルが今の表紙と同じ名前(同じ中身)なら、やめるときにも消さない。
	var cur sql.NullString
	_ = tx.QueryRowContext(ctx, `SELECT cover_path FROM books WHERE id = ?`, op.BookID).Scan(&cur)
	keep := false
	defer func() {
		if !keep && rel != cur.String {
			s.removeCoverFile(rel)
		}
	}()

	if prev, err := storedResult(ctx, tx, op.OpID, OpCover); prev != nil || err != nil {
		return prev, err
	}
	res, err := s.applyCoverTx(ctx, tx, op, rel)
	if err != nil {
		return nil, err
	}
	if err := s.recordResult(ctx, tx, op.OpID, OpCover, res); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	keep = res.Status == OpApplied
	s.removeCoverFile(res.removeFile)
	return res, nil
}

func (s *Store) applyCoverTx(ctx context.Context, tx *sql.Tx, op CoverOp, rel string) (*OpResult, error) {
	if op.Invalid != nil {
		return &OpResult{Status: OpRejected, BookID: op.BookID, Error: op.Invalid.Error()}, nil
	}
	var res *OpResult
	switch old, err := s.setCoverTx(ctx, tx, op.BookID, rel, OwnCover); {
	case errors.Is(err, ErrNotFound):
		res = &OpResult{Status: OpDeleted, BookID: op.BookID}
	case err != nil:
		return nil, err
	default:
		b, err := getBook(ctx, tx, op.BookID)
		if err != nil {
			return nil, err
		}
		c := copyOf(b)
		res = &OpResult{Status: OpApplied, BookID: op.BookID, Book: &c}
		if old != rel {
			res.removeFile = old
		}
	}
	return res, nil
}

func (s *Store) applyTx(ctx context.Context, tx *sql.Tx, op *Operation) (*OpResult, error) {
	switch op.Kind {
	case OpAddISBN, OpAddManual:
		return s.applyAdd(ctx, tx, op)
	case OpSetOwnership:
		return s.applyChange(ctx, tx, op, Patch{Ownership: &op.Ownership})
	case OpSetRead:
		return s.applyChange(ctx, tx, op, Patch{IsRead: op.IsRead})
	case OpDelete:
		return s.applyDelete(ctx, tx, op)
	}
	panic("books: unchecked operation kind " + string(op.Kind))
}

func (s *Store) applyAdd(ctx context.Context, tx *sql.Tx, op *Operation) (*OpResult, error) {
	status, manual := Pending, false
	if op.Kind == OpAddManual {
		// AddManual と同じ: タイトルは必須。ISBN が無ければ「確定」。入れた書誌の項目に手で直した印を付ける。
		if strings.TrimSpace(op.Book.Title) == "" {
			return nil, fmt.Errorf("%w: title is required", ErrInvalid)
		}
		manual = true
		if op.Book.ISBN == "" {
			status = Confirmed
		}
	}
	b, tags, err := buildBook(op.Book.input(), status)
	if err != nil {
		return nil, err
	}
	// 同じ本を Web で既に登録していたら、要確認にする(§17.5)。
	// ISBN があれば同じ ISBN の本。ISBN の無い手入力の追加は、整えたタイトルと巻が同じ本。
	// 買う予定の本は重なりにしない(「持っている」で追加したら、その本を移す。§8)。
	if !op.AllowDuplicate {
		var existing []*Book
		var err error
		if b.ISBN != "" {
			existing, err = queryBooks(ctx, tx, `SELECT `+bookColumns+` FROM books b
WHERE b.isbn = ? AND b.ownership <> 'wanted' ORDER BY b.created_at, b.rowid LIMIT ?`, b.ISBN, maxExisting)
		} else {
			existing, err = sameTitle(ctx, tx, b)
		}
		if err != nil {
			return nil, err
		}
		if len(existing) > 0 {
			res := &OpResult{Status: OpDuplicate}
			for _, e := range existing {
				res.Existing = append(res.Existing, copyOf(e))
			}
			return res, nil
		}
	}
	added, err := s.insertTx(ctx, tx, b, tags, manual)
	if err != nil {
		return nil, err
	}
	c := copyOf(added.Book)
	return &OpResult{Status: OpApplied, BookID: c.ID, Book: &c, MovedFromWanted: added.MovedFromWanted}, nil
}

// sameTitle は、ISBN の無い本 b と、整えたタイトルと巻が同じ本(買う予定の本を除く)を、最大 maxExisting 冊返す。
// タイトルだけでは、巻を書名に入れない本(巻の項目だけが違う本)を取り違えるので、巻も比べる。
func sameTitle(ctx context.Context, q querier, b *Book) ([]*Book, error) {
	if b.TitleNorm == "" {
		return nil, nil
	}
	// 巻の比べ方(sameVolume)は SQL で書けないので、同じタイトルの本を読んでから絞る。
	// 同じタイトルの本は多くないが、読む数にも上限を付ける。
	cands, err := queryBooks(ctx, q, `SELECT `+bookColumns+` FROM books b
WHERE b.title_norm = ? AND b.ownership <> 'wanted' ORDER BY b.created_at, b.rowid LIMIT ?`, b.TitleNorm, 10*maxExisting)
	if err != nil {
		return nil, err
	}
	var out []*Book
	for _, c := range cands {
		if sameVolume(c.Volume, b.Volume) && len(out) < maxExisting {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *Store) applyChange(ctx context.Context, tx *sql.Tx, op *Operation, p Patch) (*OpResult, error) {
	b, err := s.updateTx(ctx, tx, op.BookID, op.BaseVersion, p)
	switch {
	case errors.Is(err, ErrNotFound):
		return &OpResult{Status: OpDeleted, BookID: op.BookID}, nil
	case errors.Is(err, ErrConflict):
		return s.changed(ctx, tx, op.BookID)
	case err != nil:
		return nil, err
	}
	c := copyOf(b)
	return &OpResult{Status: OpApplied, BookID: c.ID, Book: &c}, nil
}

// applyDelete は、本を消す。既に消えていれば、望んだ形になっているので applied にする。
func (s *Store) applyDelete(ctx context.Context, tx *sql.Tx, op *Operation) (*OpResult, error) {
	var version int
	err := tx.QueryRowContext(ctx, `SELECT version FROM books WHERE id = ?`, op.BookID).Scan(&version)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return &OpResult{Status: OpApplied, BookID: op.BookID}, nil
	case err != nil:
		return nil, err
	case version != op.BaseVersion:
		return s.changed(ctx, tx, op.BookID)
	}
	cover, err := deleteTx(ctx, tx, op.BookID)
	if err != nil {
		return nil, err
	}
	return &OpResult{Status: OpApplied, BookID: op.BookID, removeFile: cover}, nil
}

func (s *Store) changed(ctx context.Context, tx *sql.Tx, id string) (*OpResult, error) {
	cur, err := getBook(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	c := copyOf(cur)
	return &OpResult{Status: OpChanged, BookID: id, Book: &c}, nil
}

package books

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"kuchiyose/internal/isbn"
)

// CSV の書き出し・取り込み(§16.5)。
//
// 書き出しは、全部の本を 1 つの CSV にする(UTF-8・BOM 付き、タグと著者は ";" でつなぐ、表紙は含めない)。
// 取り込みは、同じ形の CSV を読み、ID か ISBN で既にある本と突き合わせ、先に計画(PlanImport)を作って見せ、
// 確かめた後に ApplyImport で反映する。ApplyImport は、同じ CSV からもう一度計画を作り、確かめた計画と
// 同じ(Fingerprint が同じ)ときだけ反映する。

// CSVColumns は、CSV の列の名前と順(書き出しの順)。取り込みでは、この中の列だけを受け付ける(順は問わない。無い列は変えない)。
// version・created_at・updated_at は取り込みでは本に書かない。version は、書き出した後に本が変わっていないかを確かめるのに使う。
var CSVColumns = []string{
	"id", "isbn", "title", "title_reading", "subtitle", "series", "volume", "edition_name",
	"publisher", "release_date", "language", "authors", "author_roles",
	"ownership", "format_paper", "format_ebook", "is_read", "copies", "location", "memo", "tags",
	"info_status", "distinct_edition", "version", "created_at", "updated_at",
}

// 取り込みの上限。
const (
	// MaxImportBytes は、取り込む CSV の大きさの上限。1 冊は 200〜500 バイトほどなので、1 万冊でも 5MB に収まる。
	MaxImportBytes = 8 << 20
	// MaxImportRows は、取り込む CSV の行(本)の数の上限。計画は行ごとの中身を持つので、使うメモリーはこれに比例する。
	MaxImportRows = 20_000
)

// listSep は、タグと著者をつなぐ文字(§16.5)。タグの名前には使えない(cleanTag)。
const listSep = ";"

var (
	// ErrBadCSV は、CSV として読めない・列の名前が違う・上限を超えるなど、全体を取り込めないこと。
	ErrBadCSV = errors.New("books: bad CSV")
	// ErrImportChanged は、確かめた後に計画が変わったこと(本が変わった・CSV が違う)。何も反映していない。
	ErrImportChanged = errors.New("books: import plan changed since it was confirmed")
)

// utf8BOM は、Excel が UTF-8 と分かるように頭に付ける印。
const utf8BOM = "\uFEFF"

// formulaStart は、Excel などが式として扱う、セルの先頭の文字(CSV インジェクション)。
func formulaStart(r rune) bool {
	switch r {
	case '=', '+', '-', '@', '＝', '＋', '－', '＠', '\t', '\r':
		return true
	}
	return false
}

// escapeCell は、式として扱われうるセルの頭に "'" を付ける。
// 頭が "'" の並びの後に式の文字が来るセルにも付けるので、unescapeCell で元の値に戻せる。
func escapeCell(s string) string {
	rest := strings.TrimLeft(s, "'")
	if r, _ := utf8.DecodeRuneInString(rest); rest != "" && formulaStart(r) {
		return "'" + s
	}
	return s
}

// unescapeCell は、escapeCell で付けた "'" を 1 つ除く("'" の並びの後に式の文字が来るセルだけ)。
func unescapeCell(s string) string {
	if !strings.HasPrefix(s, "'") {
		return s
	}
	rest := strings.TrimLeft(s, "'")
	if r, _ := utf8.DecodeRuneInString(rest); rest != "" && formulaStart(r) {
		return s[1:]
	}
	return s
}

func boolCell(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// ExportCSV は、全部の本を CSV で w に書く。本を 1 冊ずつ読んで書くので、本の数に比例してメモリーを使わない。
// 著者・タグは、1 冊ごとの問い合わせにせず、同じ問い合わせの中でつなぐ。
// 問い合わせを始めてから書き始めるので、データベースの誤りが先に分かれば w には何も書かない。
func (s *Store) ExportCSV(ctx context.Context, w io.Writer) error {
	rows, err := s.db.QueryContext(ctx, `SELECT b.id, COALESCE(b.isbn, ''), b.title, b.title_reading, b.subtitle,
    b.series, b.volume, b.edition_name, b.publisher, COALESCE(b.release_date, ''), b.language,
    COALESCE((SELECT group_concat(a.name, char(31) ORDER BY a.position) FROM book_authors a WHERE a.book_id = b.id), ''),
    COALESCE((SELECT group_concat(a.role, char(31) ORDER BY a.position) FROM book_authors a WHERE a.book_id = b.id), ''),
    b.ownership, b.format_paper, b.format_ebook, b.is_read, b.copies, b.location, b.memo,
    COALESCE((SELECT group_concat(t.name, char(31) ORDER BY t.name) FROM book_tags bt JOIN tags t ON t.id = bt.tag_id
              WHERE bt.book_id = b.id), ''),
    b.info_status, b.distinct_edition, b.version, b.created_at, b.updated_at
FROM books b ORDER BY b.created_at, b.rowid`)
	if err != nil {
		return err
	}
	defer rows.Close()
	if _, err := io.WriteString(w, utf8BOM); err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	cw.UseCRLF = true // Excel の行の終わりに合わせる
	if err := cw.Write(CSVColumns); err != nil {
		return err
	}
	rec := make([]string, len(CSVColumns))
	for rows.Next() {
		var (
			paper, ebook, read, distinct bool
			copies, version              int
			authors, roles, tags         string
		)
		if err := rows.Scan(&rec[0], &rec[1], &rec[2], &rec[3], &rec[4], &rec[5], &rec[6], &rec[7], &rec[8],
			&rec[9], &rec[10], &authors, &roles, &rec[13], &paper, &ebook, &read, &copies, &rec[18], &rec[19],
			&tags, &rec[21], &distinct, &version, &rec[24], &rec[25]); err != nil {
			return err
		}
		rec[11] = strings.ReplaceAll(authors, "\x1f", listSep)
		// 役割がどれも空なら、列も空にする。
		if strings.Trim(roles, "\x1f") == "" {
			roles = ""
		}
		rec[12] = strings.ReplaceAll(roles, "\x1f", listSep)
		rec[14], rec[15], rec[16], rec[22] = boolCell(paper), boolCell(ebook), boolCell(read), boolCell(distinct)
		rec[17], rec[23] = strconv.Itoa(copies), strconv.Itoa(version)
		rec[20] = strings.ReplaceAll(tags, "\x1f", listSep)
		out := make([]string, len(rec))
		for i, v := range rec {
			out[i] = escapeCell(v)
		}
		if err := cw.Write(out); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	cw.Flush()
	return cw.Error()
}

// ---- 取り込み ----

// FieldChange は、更新で変わる 1 つの項目(列の名前と、前と後の値。CSV に書く形)。
type FieldChange struct {
	Field string
	Old   string
	New   string
}

// ImportAdd は、追加する本。
type ImportAdd struct {
	// Line は、CSV の行の番号(1 から。見出しの行が 1)。
	Line  int
	ID    string // CSV の ID。空なら新しく作る
	ISBN  string
	Title string
	// Note は、確かめの画面に添える知らせ(消した本の ID なので新しい ID にする、など)。
	Note string

	in       Input
	status   InfoStatus
	distinct bool
	manual   bool
}

// ImportUpdate は、更新する本。
type ImportUpdate struct {
	Line  int
	ID    string
	Title string
	// BaseVersion は、計画を作ったときの本の版。反映のときに比べる。
	BaseVersion int
	Changes     []FieldChange

	patch   Patch
	tags    []string
	setTags bool
}

// ImportIssue は、取り込まない行と、そのわけ。
type ImportIssue struct {
	Line    int
	ID      string
	Title   string
	Message string
}

// ImportPlan は、取り込みの計画。
type ImportPlan struct {
	// Rows は、CSV の本の行の数。
	Rows    int
	Adds    []ImportAdd
	Updates []ImportUpdate
	// Unchanged は、既にある本と中身が同じ行の数。
	Unchanged int
	// Conflicts は、書き出した後に本が変わっていた(version が違う)行。取り込まない。
	Conflicts []ImportIssue
	// Errors は、値の誤りなどで取り込まない行。
	Errors []ImportIssue
	// Fingerprint は、CSV の中身と計画のハッシュ。確かめた計画と反映のときの計画が同じかを比べる。
	Fingerprint string
}

// ImportResult は、反映した数。
type ImportResult struct {
	Added   int
	Updated int
}

// PlanImport は、CSV data の取り込みの計画を作る(まだ何も書かない)。
// 全体を読めないとき(形・列の名前・上限)は ErrBadCSV。行ごとの誤りは計画の Errors に入れる。
func (s *Store) PlanImport(ctx context.Context, data []byte) (*ImportPlan, error) {
	return s.plan(ctx, s.db, data)
}

// ApplyImport は、CSV data をもう一度読んで計画を作り、それが確かめた計画(fingerprint)と同じなら、
// 1 つの取引で全部を反映する。違えば何もせず、新しい計画と ErrImportChanged を返す(確かめ直してもらう)。
// 取り込まない行(Conflicts・Errors)は飛ばす。
//
// 取り込みで変えた・入れた書誌の項目には、手で直した印を付ける(本の編集の画面と同じ。毎日の引き直しで書き換えない)。
func (s *Store) ApplyImport(ctx context.Context, data []byte, fingerprint string) (*ImportResult, *ImportPlan, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	p, err := s.plan(ctx, tx, data)
	if err != nil {
		return nil, nil, err
	}
	if p.Fingerprint != fingerprint {
		return nil, p, ErrImportChanged
	}
	res := &ImportResult{}
	for _, a := range p.Adds {
		b, tags, err := buildBook(a.in, a.status)
		if err != nil {
			return nil, nil, fmt.Errorf("line %d: %w", a.Line, err)
		}
		b.ID, b.DistinctEdition = a.ID, a.distinct
		if _, err := s.insertTx(ctx, tx, b, tags, a.manual); err != nil {
			return nil, nil, fmt.Errorf("line %d: %w", a.Line, err)
		}
		res.Added++
	}
	for _, u := range p.Updates {
		before, err := getBook(ctx, tx, u.ID)
		if err != nil {
			return nil, nil, err
		}
		after, err := s.updateTx(ctx, tx, u.ID, u.BaseVersion, u.patch)
		if err != nil {
			return nil, nil, fmt.Errorf("line %d: %w", u.Line, err)
		}
		if u.setTags {
			changed, err := setTagsTx(ctx, tx, u.ID, u.tags, s.stamp())
			if err != nil {
				return nil, nil, fmt.Errorf("line %d: %w", u.Line, err)
			}
			// タグだけが変わったときも版を増やす(AddTag・RemoveTag と同じ)。
			if changed && after.Version == before.Version {
				if _, err := tx.ExecContext(ctx, `UPDATE books SET version = version + 1, updated_at = ? WHERE id = ?`,
					s.stamp(), u.ID); err != nil {
					return nil, nil, err
				}
			}
		}
		res.Updated++
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return res, p, nil
}

// setTagsTx は、本 id のタグを tags にそろえる。変わったら true。
func setTagsTx(ctx context.Context, tx *sql.Tx, id string, tags []string, now string) (bool, error) {
	cur, err := bookTags(ctx, tx, id)
	if err != nil {
		return false, err
	}
	changed := false
	for _, t := range cur {
		if !slices.Contains(tags, t) {
			if _, err := tx.ExecContext(ctx,
				`DELETE FROM book_tags WHERE book_id = ? AND tag_id = (SELECT id FROM tags WHERE name = ?)`, id, t); err != nil {
				return false, err
			}
			changed = true
		}
	}
	for _, t := range tags {
		added, err := addTag(ctx, tx, id, t, now)
		if err != nil {
			return false, err
		}
		changed = changed || added
	}
	return changed, nil
}

func bookTags(ctx context.Context, q querier, id string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT t.name FROM book_tags bt JOIN tags t ON t.id = bt.tag_id WHERE bt.book_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// csvRow は、CSV の 1 行(列の名前 → 値。"'" の手当ては戻してある)。無い列は入らない。
type csvRow map[string]string

func (r csvRow) has(col string) bool { _, ok := r[col]; return ok }

func badf(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrBadCSV}, args...)...)
}

// plan は、PlanImport と ApplyImport の中身。q は *sql.DB か *sql.Tx。
func (s *Store) plan(ctx context.Context, q querier, data []byte) (*ImportPlan, error) {
	if len(data) > MaxImportBytes {
		return nil, badf("file is larger than %d bytes", MaxImportBytes)
	}
	body := bytes.TrimPrefix(data, []byte(utf8BOM))
	if !utf8.Valid(body) {
		return nil, badf("not UTF-8 (save the file as UTF-8 CSV)")
	}
	cr := csv.NewReader(bytes.NewReader(body))
	cr.ReuseRecord = true
	header, err := cr.Read()
	if errors.Is(err, io.EOF) {
		return nil, badf("empty file")
	}
	if err != nil {
		return nil, badf("%v", err)
	}
	cols := make([]string, len(header))
	for i, h := range header {
		h = strings.ToLower(strings.TrimSpace(h))
		if !slices.Contains(CSVColumns, h) {
			return nil, badf("unknown column %q", h)
		}
		if slices.Contains(cols[:i], h) {
			return nil, badf("column %q appears twice", h)
		}
		cols[i] = h
	}
	if !slices.Contains(cols, "id") && !slices.Contains(cols, "isbn") && !slices.Contains(cols, "title") {
		return nil, badf("need an id, isbn or title column")
	}

	p := &ImportPlan{}
	seen := map[string]int{} // 本の ID → 先に出た行
	h := sha256.New()
	h.Write(data)
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, badf("%v", err)
		}
		p.Rows++
		if p.Rows > MaxImportRows {
			return nil, badf("more than %d rows", MaxImportRows)
		}
		line, _ := cr.FieldPos(0)
		row := csvRow{}
		for i, v := range rec {
			row[cols[i]] = unescapeCell(v)
		}
		if err := s.planRow(ctx, q, p, seen, line, row); err != nil {
			return nil, err
		}
	}
	// 計画のうち、データベースで決まる部分(追加か更新か・元の版・前の値)をハッシュに入れる。
	for _, a := range p.Adds {
		fmt.Fprintf(h, "\x00add\x00%d\x00%s", a.Line, a.ID)
	}
	for _, u := range p.Updates {
		fmt.Fprintf(h, "\x00upd\x00%d\x00%s\x00%d", u.Line, u.ID, u.BaseVersion)
		for _, c := range u.Changes {
			fmt.Fprintf(h, "\x00%s\x00%s\x00%s", c.Field, c.Old, c.New)
		}
	}
	for _, is := range slices.Concat(p.Conflicts, p.Errors) {
		fmt.Fprintf(h, "\x00skip\x00%d\x00%s", is.Line, is.Message)
	}
	fmt.Fprintf(h, "\x00same\x00%d", p.Unchanged)
	p.Fingerprint = hex.EncodeToString(h.Sum(nil))
	return p, nil
}

// planRow は、1 行を突き合わせ、計画に足す。返す error はデータベースの誤りだけ。
func (s *Store) planRow(ctx context.Context, q querier, p *ImportPlan, seen map[string]int, line int, row csvRow) error {
	issue := func(list *[]ImportIssue, id, msg string) {
		*list = append(*list, ImportIssue{Line: line, ID: id, Title: strings.TrimSpace(row["title"]), Message: msg})
	}
	id := strings.ToLower(strings.TrimSpace(row["id"]))
	code := strings.TrimSpace(row["isbn"])
	if code != "" {
		c, err := isbn.Parse(code)
		if err != nil {
			issue(&p.Errors, id, "ISBN が正しくありません: "+err.Error())
			return nil
		}
		code = c
	}
	if id != "" && !uuidRe.MatchString(id) {
		issue(&p.Errors, id, "ID の形が正しくありません")
		return nil
	}

	// 突き合わせ: ID → ISBN の順。
	var cur *Book
	if id != "" {
		b, err := getBook(ctx, q, id)
		switch {
		case err == nil:
			cur = b
		case !errors.Is(err, ErrNotFound):
			return err
		}
	}
	if cur == nil && code != "" {
		bs, err := queryBooks(ctx, q, `SELECT `+bookColumns+` FROM books b WHERE b.isbn = ? LIMIT 2`, code)
		if err != nil {
			return err
		}
		switch len(bs) {
		case 0:
		case 1:
			cur = bs[0]
		default:
			issue(&p.Errors, id, "同じ ISBN の本が 2 冊以上あるので、どれか決められません(ID の列を入れてください)")
			return nil
		}
	}
	key := id
	if cur != nil {
		key = cur.ID
	}
	if key != "" {
		if prev, ok := seen[key]; ok {
			issue(&p.Errors, key, fmt.Sprintf("%d 行目と同じ本です", prev))
			return nil
		}
		seen[key] = line
	}

	if cur == nil {
		note := ""
		if id != "" {
			// 消した本の ID で入れ直すと、APK の写しが「消された」と「ある」を取り違えるので、新しい ID にする。
			var one int
			err := q.QueryRowContext(ctx, `SELECT 1 FROM book_tombstones WHERE id = ?`, id).Scan(&one)
			switch {
			case err == nil:
				id, note = "", "消した本の ID なので、新しい ID で追加します"
			case !errors.Is(err, sql.ErrNoRows):
				return err
			}
		}
		a, msg := planAdd(row, id, code)
		if msg != "" {
			issue(&p.Errors, id, msg)
			return nil
		}
		a.Line, a.Note = line, note
		p.Adds = append(p.Adds, *a)
		return nil
	}

	if v := strings.TrimSpace(row["version"]); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			issue(&p.Errors, cur.ID, "version が数字ではありません")
			return nil
		}
		if n != cur.Version {
			issue(&p.Conflicts, cur.ID, fmt.Sprintf("書き出した後に本が変わっています(CSV の版 %d・今の版 %d)", n, cur.Version))
			return nil
		}
	}
	u, msg := planUpdate(row, cur, code)
	if msg != "" {
		issue(&p.Errors, cur.ID, msg)
		return nil
	}
	if len(u.Changes) == 0 {
		p.Unchanged++
		return nil
	}
	u.Line = line
	p.Updates = append(p.Updates, *u)
	return nil
}

// parseBool は、"1"・"0"(と "true"・"false")を読む。
func parseBool(s string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true":
		return true, true
	case "0", "false":
		return false, true
	}
	return false, false
}

// splitList は、";" でつないだ値を分ける(前後の空白を除く)。空なら nil。
func splitList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, listSep)
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// parseAuthors は、authors と author_roles の列から著者の並びを作る。
func parseAuthors(names, roles string) ([]Author, string) {
	ns, rs := splitList(names), splitList(roles)
	if len(rs) > 0 && len(rs) != len(ns) {
		return nil, "authors と author_roles の数が合いません"
	}
	var out []Author
	for i, n := range ns {
		a := Author{Name: n}
		if len(rs) > 0 {
			a.Role = rs[i]
		}
		if a.Name == "" && a.Role == "" {
			continue
		}
		out = append(out, a)
	}
	return out, ""
}

// planAdd は、追加する行を読む。誤りがあれば、そのわけを返す。
func planAdd(row csvRow, id, code string) (*ImportAdd, string) {
	in := Input{
		ISBN: code, Title: row["title"], TitleReading: row["title_reading"], Subtitle: row["subtitle"],
		Series: row["series"], Volume: row["volume"], EditionName: row["edition_name"],
		Publisher: row["publisher"], ReleaseDate: row["release_date"], Language: row["language"],
		Ownership: Ownership(strings.TrimSpace(row["ownership"])), Location: row["location"], Memo: row["memo"],
	}
	authors, msg := parseAuthors(row["authors"], row["author_roles"])
	if msg != "" {
		return nil, msg
	}
	in.Authors = authors
	in.Tags = splitList(row["tags"])
	for col, dst := range map[string]*bool{"format_paper": &in.FormatPaper, "format_ebook": &in.FormatEbook, "is_read": &in.IsRead} {
		if v := row[col]; strings.TrimSpace(v) != "" {
			b, ok := parseBool(v)
			if !ok {
				return nil, col + " は 1 か 0 にしてください"
			}
			*dst = b
		}
	}
	// 形の列があって、どちらも 0 のときは誤り(空のときだけ紙にする)。
	if row.has("format_paper") && row.has("format_ebook") && strings.TrimSpace(row["format_paper"]) != "" &&
		strings.TrimSpace(row["format_ebook"]) != "" && !in.FormatPaper && !in.FormatEbook {
		return nil, "形は紙か電子のどちらかを 1 にしてください"
	}
	if v := strings.TrimSpace(row["copies"]); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return nil, "冊数は 1 以上の数字にしてください"
		}
		in.Copies = n
	}
	distinct := false
	if v := strings.TrimSpace(row["distinct_edition"]); v != "" {
		b, ok := parseBool(v)
		if !ok {
			return nil, "distinct_edition は 1 か 0 にしてください"
		}
		distinct = b
	}
	if strings.TrimSpace(in.Title) == "" && code == "" {
		return nil, "タイトルか ISBN が要ります"
	}
	// 状態: 列があればその値。無ければ、タイトルがあれば「確定」、ISBN だけなら「情報待ち」。
	status := Confirmed
	if strings.TrimSpace(in.Title) == "" {
		status = Pending
	}
	if v := strings.TrimSpace(row["info_status"]); v != "" {
		status = InfoStatus(v)
	}
	b, _, err := buildBook(in, status)
	if err != nil {
		return nil, errText(err)
	}
	return &ImportAdd{ID: id, ISBN: b.ISBN, Title: b.Title, in: in, status: status, distinct: distinct,
		manual: strings.TrimSpace(in.Title) != ""}, ""
}

// errText は、books の誤りを画面に出す短い文にする。
func errText(err error) string {
	return strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": ")
}

// planUpdate は、既にある本 cur を CSV の行で変える計画を作る。CSV に無い列は変えない。
func planUpdate(row csvRow, cur *Book, code string) (*ImportUpdate, string) {
	u := &ImportUpdate{ID: cur.ID, Title: cur.Title, BaseVersion: cur.Version}
	add := func(field, old, nw string) {
		u.Changes = append(u.Changes, FieldChange{Field: field, Old: old, New: nw})
	}
	text := func(col, old string, set func(*Patch, *string)) {
		if !row.has(col) {
			return
		}
		v := strings.TrimSpace(row[col])
		if col == "memo" {
			v = row[col] // メモは前後の空白も残す(本の編集の画面と同じ)
		}
		if v != old {
			set(&u.patch, &v)
			add(col, old, v)
		}
	}
	if row.has("isbn") && code != cur.ISBN {
		u.patch.ISBN = &code
		add("isbn", cur.ISBN, code)
	}
	text("title", cur.Title, func(p *Patch, v *string) { p.Title = v })
	text("title_reading", cur.TitleReading, func(p *Patch, v *string) { p.TitleReading = v })
	text("subtitle", cur.Subtitle, func(p *Patch, v *string) { p.Subtitle = v })
	text("series", cur.Series, func(p *Patch, v *string) { p.Series = v })
	text("volume", cur.Volume, func(p *Patch, v *string) { p.Volume = v })
	text("edition_name", cur.EditionName, func(p *Patch, v *string) { p.EditionName = v })
	text("publisher", cur.Publisher, func(p *Patch, v *string) { p.Publisher = v })
	text("release_date", cur.ReleaseDate, func(p *Patch, v *string) { p.ReleaseDate = v })
	text("language", cur.Language, func(p *Patch, v *string) { p.Language = v })
	text("location", cur.Location, func(p *Patch, v *string) { p.Location = v })
	text("memo", cur.Memo, func(p *Patch, v *string) { p.Memo = v })

	if row.has("authors") || row.has("author_roles") {
		names, roles := row["authors"], row["author_roles"]
		if !row.has("authors") {
			names = joinAuthors(cur.Authors, false)
		}
		if !row.has("author_roles") {
			roles = joinAuthors(cur.Authors, true)
		}
		authors, msg := parseAuthors(names, roles)
		if msg != "" {
			return nil, msg
		}
		if !slices.Equal(authors, cur.Authors) {
			u.patch.Authors = &authors
			add("authors", joinAuthorsDisplay(cur.Authors), joinAuthorsDisplay(authors))
		}
	}
	// 選ぶ値・1 か 0・数の列は、空なら変えない(文字の列は、空にすると項目を空にする)。
	filled := func(col string) bool { return strings.TrimSpace(row[col]) != "" }
	if filled("ownership") {
		o := Ownership(strings.TrimSpace(row["ownership"]))
		if o != cur.Ownership {
			u.patch.Ownership = &o
			add("ownership", string(cur.Ownership), string(o))
		}
	}
	for _, f := range []struct {
		col string
		old bool
		set func(*bool)
	}{
		{"format_paper", cur.FormatPaper, func(v *bool) { u.patch.FormatPaper = v }},
		{"format_ebook", cur.FormatEbook, func(v *bool) { u.patch.FormatEbook = v }},
		{"is_read", cur.IsRead, func(v *bool) { u.patch.IsRead = v }},
		{"distinct_edition", cur.DistinctEdition, func(v *bool) { u.patch.DistinctEdition = v }},
	} {
		if !filled(f.col) {
			continue
		}
		b, ok := parseBool(row[f.col])
		if !ok {
			return nil, f.col + " は 1 か 0 にしてください"
		}
		if b != f.old {
			f.set(&b)
			add(f.col, boolCell(f.old), boolCell(b))
		}
	}
	if filled("copies") {
		n, err := strconv.Atoi(strings.TrimSpace(row["copies"]))
		if err != nil || n < 1 {
			return nil, "冊数は 1 以上の数字にしてください"
		}
		if n != cur.Copies {
			u.patch.Copies = &n
			add("copies", strconv.Itoa(cur.Copies), strconv.Itoa(n))
		}
	}
	if filled("info_status") {
		st := InfoStatus(strings.TrimSpace(row["info_status"]))
		if st != cur.InfoStatus {
			u.patch.InfoStatus = &st
			add("info_status", string(cur.InfoStatus), string(st))
		}
	}
	if row.has("tags") {
		tags, err := cleanTags(splitList(row["tags"]))
		if err != nil {
			return nil, errText(err)
		}
		slices.Sort(tags)
		old := slices.Sorted(slices.Values(cur.Tags))
		if !slices.Equal(tags, old) {
			u.tags, u.setTags = tags, true
			add("tags", strings.Join(old, listSep), strings.Join(tags, listSep))
		}
	}
	// 変えた後の本が決まりに合うかを、書く前に確かめる(反映と同じ applyPatch・prepare)。
	nb := *cur
	nb.Authors = slices.Clone(cur.Authors)
	if err := applyPatch(&nb, u.patch); err != nil {
		return nil, errText(err)
	}
	if err := prepare(&nb); err != nil {
		return nil, errText(err)
	}
	return u, ""
}

func joinAuthors(as []Author, roles bool) string {
	parts := make([]string, len(as))
	for i, a := range as {
		parts[i] = a.Name
		if roles {
			parts[i] = a.Role
		}
	}
	return strings.Join(parts, listSep)
}

// joinAuthorsDisplay は、確かめの画面に出す著者の並び("名前(役割)" を ";" でつなぐ)。
func joinAuthorsDisplay(as []Author) string {
	parts := make([]string, len(as))
	for i, a := range as {
		parts[i] = a.Name
		if a.Role != "" {
			parts[i] += "(" + a.Role + ")"
		}
	}
	return strings.Join(parts, listSep)
}

package books

import (
	"bytes"
	"encoding/csv"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestCSVCellEscape(t *testing.T) {
	for _, tc := range []struct{ in, out string }{
		{"", ""},
		{"本の題", "本の題"},
		{"=1+1", "'=1+1"},
		{"+81", "'+81"},
		{"-メモ", "'-メモ"},
		{"@名前", "'@名前"},
		{"＝全角", "'＝全角"},
		{"＠全角", "'＠全角"},
		{"\tタブ", "'\tタブ"},
		{"'=もとから", "''=もとから"},
		{"''=二つ", "'''=二つ"},
		{"'ふつう", "'ふつう"},
		{"a=b", "a=b"},
	} {
		if got := escapeCell(tc.in); got != tc.out {
			t.Errorf("escapeCell(%q) = %q, want %q", tc.in, got, tc.out)
		}
		if got := unescapeCell(tc.out); got != tc.in {
			t.Errorf("unescapeCell(%q) = %q, want %q", tc.out, got, tc.in)
		}
	}
}

// csvRecords は、書き出した CSV を読む(BOM を確かめて除く)。
func csvRecords(t *testing.T, data []byte) [][]string {
	t.Helper()
	body, ok := bytes.CutPrefix(data, []byte(utf8BOM))
	if !ok {
		t.Fatal("no BOM")
	}
	recs, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

func exportCSV(t *testing.T, s *Store) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := s.ExportCSV(ctx, &buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// csvText は、列の名前と行から CSV を作る。
func csvText(cols []string, rows ...[]string) []byte {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	w.Write(cols)
	for _, r := range rows {
		w.Write(r)
	}
	w.Flush()
	return buf.Bytes()
}

func TestExportCSV(t *testing.T) {
	s := newStore(t)
	a := mustAdd(t, s, Input{ISBN: code(t, "978406000001"), Title: "本の題 1", Series: "本の題", Volume: "1",
		Authors: []Author{{Name: "作者 一", Role: "作"}, {Name: "絵描き 二", Role: "画"}},
		Memo:    "=SUM(A1)", Location: "棚 1", Tags: []string{"漫画", "あとで"}})
	b := mustAdd(t, s, Input{Title: "ISBN の無い本", Authors: []Author{{Name: "名前"}}, FormatEbook: true, IsRead: true, Copies: 2})

	recs := csvRecords(t, exportCSV(t, s))
	if !slices.Equal(recs[0], CSVColumns) {
		t.Fatalf("header = %v", recs[0])
	}
	if len(recs) != 3 {
		t.Fatalf("rows = %d", len(recs))
	}
	col := func(r []string, name string) string { return r[slices.Index(CSVColumns, name)] }
	r := recs[1]
	for name, want := range map[string]string{
		"id": a.ID, "isbn": a.ISBN, "title": "本の題 1", "series": "本の題", "volume": "1",
		"authors": "作者 一;絵描き 二", "author_roles": "作;画", "memo": "'=SUM(A1)", "location": "棚 1",
		"tags": "あとで;漫画", "ownership": "owned", "format_paper": "1", "format_ebook": "0", "copies": "1",
		"version": strconv.Itoa(a.Version),
	} {
		if got := col(r, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	r = recs[2]
	for name, want := range map[string]string{
		"id": b.ID, "isbn": "", "authors": "名前", "author_roles": "", "format_paper": "0", "format_ebook": "1",
		"is_read": "1", "copies": "2",
	} {
		if got := col(r, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

// 書き出した CSV をそのまま取り込むと、何も変わらない。空のデータベースに取り込むと、同じ ID で全部が入る。
func TestImportRoundTrip(t *testing.T) {
	s := newStore(t)
	mustAdd(t, s, Input{ISBN: code(t, "978406000001"), Title: "本の題 1", Authors: []Author{{Name: "作者", Role: "作"}, {Name: "絵", Role: ""}},
		Memo: "-メモ\n2 行目", Tags: []string{"漫画"}})
	mustAdd(t, s, Input{Title: "ISBN の無い本", Ownership: Wanted})
	mustAdd(t, s, Input{ISBN: code(t, "978406000002")}) // 情報待ち
	data := exportCSV(t, s)

	p, err := s.PlanImport(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	if p.Rows != 3 || p.Unchanged != 3 || len(p.Adds)+len(p.Updates)+len(p.Errors)+len(p.Conflicts) != 0 {
		t.Fatalf("same store: %+v", p)
	}

	s2 := newStore(t)
	p, err = s2.PlanImport(ctx, data)
	if err != nil || len(p.Adds) != 3 {
		t.Fatalf("empty store: %+v, %v", p, err)
	}
	res, _, err := s2.ApplyImport(ctx, data, p.Fingerprint)
	if err != nil || res.Added != 3 {
		t.Fatalf("apply: %+v, %v", res, err)
	}
	p, err = s2.PlanImport(ctx, data)
	if err != nil || p.Unchanged != 3 {
		t.Fatalf("after apply: %+v, %v", p, err)
	}
	// 書誌の項目・持ち方・状態も同じ(version・時刻は除く)。
	strip := func(recs [][]string) [][]string {
		for _, r := range recs {
			for _, c := range []string{"version", "created_at", "updated_at"} {
				r[slices.Index(CSVColumns, c)] = ""
			}
		}
		return recs
	}
	if a, b := strip(csvRecords(t, data)), strip(csvRecords(t, exportCSV(t, s2))); !slices.EqualFunc(a, b, slices.Equal) {
		t.Errorf("exports differ:\n%v\n%v", a, b)
	}
}

func TestImportPlanAndApply(t *testing.T) {
	s := newStore(t)
	a := mustAdd(t, s, Input{ISBN: code(t, "978406000001"), Title: "本の題 1", Tags: []string{"古いタグ"}})
	b := mustAdd(t, s, Input{ISBN: code(t, "978406000002"), Title: "本の題 2"})
	c := mustAdd(t, s, Input{Title: "三冊目"})
	if _, err := s.Update(ctx, c.ID, 0, Patch{Memo: ptr("変えた")}); err != nil {
		t.Fatal(err)
	}
	newISBN := code(t, "978406000003")
	cols := []string{"id", "isbn", "title", "tags", "is_read", "copies", "version"}
	data := csvText(cols,
		// ID で突き合わせ: タイトルとタグと読んだを変える。
		[]string{a.ID, a.ISBN, "本の題 一", "新しいタグ;漫画", "1", "", strconv.Itoa(a.Version)},
		// ISBN で突き合わせ(ID なし・version なし): 変わらない。
		[]string{"", b.ISBN, "本の題 2", "", "0", "1", ""},
		// 書き出した後に変わった本(version が古い)。
		[]string{c.ID, "", "三冊目の新しい題", "", "", "", strconv.Itoa(c.Version)},
		// 追加: ISBN だけ。
		[]string{"", newISBN, "", "", "", "", ""},
		// 誤り: ISBN が読めない・冊数が 0・同じ本が 2 度。
		[]string{"", "978-0000000000", "壊れた ISBN", "", "", "", ""},
		[]string{"", "", "冊数が 0", "", "", "0", ""},
		[]string{a.ID, "", "同じ本", "", "", "", ""},
	)
	p, err := s.PlanImport(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	if p.Rows != 7 || len(p.Adds) != 1 || len(p.Updates) != 1 || p.Unchanged != 1 || len(p.Conflicts) != 1 || len(p.Errors) != 3 {
		t.Fatalf("plan: rows %d adds %d updates %d same %d conflicts %+v errors %+v",
			p.Rows, len(p.Adds), len(p.Updates), p.Unchanged, p.Conflicts, p.Errors)
	}
	if p.Adds[0].Line != 5 || p.Adds[0].ISBN != newISBN {
		t.Errorf("add = %+v", p.Adds[0])
	}
	u := p.Updates[0]
	wantChanges := []FieldChange{{"title", "本の題 1", "本の題 一"}, {"is_read", "0", "1"}, {"tags", "古いタグ", "新しいタグ;漫画"}}
	if u.ID != a.ID || u.Line != 2 || !slices.Equal(u.Changes, wantChanges) {
		t.Errorf("update = %+v", u)
	}
	if p.Conflicts[0].Line != 4 || p.Errors[2].Line != 8 {
		t.Errorf("issues = %+v %+v", p.Conflicts, p.Errors)
	}

	res, _, err := s.ApplyImport(ctx, data, p.Fingerprint)
	if err != nil || res.Added != 1 || res.Updated != 1 {
		t.Fatalf("apply: %+v, %v", res, err)
	}
	got, _ := s.Get(ctx, a.ID)
	if got.Title != "本の題 一" || !got.IsRead || !slices.Equal(got.Tags, []string{"新しいタグ", "漫画"}) || got.Version != a.Version+1 {
		t.Errorf("updated = %+v", got)
	}
	// 取り込みで変えた書誌の項目には、手で直した印が付く。
	if mf, _ := s.ManualFields(ctx, a.ID); !slices.Contains(mf, "title") {
		t.Errorf("manual fields = %v", mf)
	}
	if got, _ := s.Get(ctx, c.ID); got.Title != "三冊目" {
		t.Errorf("conflicting row was applied: %+v", got)
	}
	added, err := s.queryOne(newISBN)
	if err != nil || added.InfoStatus != Pending || added.Title != "" {
		t.Errorf("added = %+v, %v", added, err)
	}
}

func (s *Store) queryOne(code string) (*Book, error) {
	bs, err := queryBooks(ctx, s.db, `SELECT `+bookColumns+` FROM books b WHERE b.isbn = ?`, code)
	if err != nil || len(bs) != 1 {
		return nil, errors.Join(err, errors.New("not one book"))
	}
	return bs[0], nil
}

// タグだけが変わる更新でも版が増える。
func TestImportTagsOnly(t *testing.T) {
	s := newStore(t)
	a := mustAdd(t, s, Input{Title: "本"})
	data := csvText([]string{"id", "tags"}, []string{a.ID, "タグ"})
	p, err := s.PlanImport(ctx, data)
	if err != nil || len(p.Updates) != 1 {
		t.Fatalf("%+v, %v", p, err)
	}
	if _, _, err := s.ApplyImport(ctx, data, p.Fingerprint); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx, a.ID)
	if got.Version != a.Version+1 || !slices.Equal(got.Tags, []string{"タグ"}) {
		t.Errorf("got %+v", got)
	}
}

// 確かめた後に本が変わったら、何も反映せず、新しい計画を返す。
func TestImportChangedAfterConfirm(t *testing.T) {
	s := newStore(t)
	a := mustAdd(t, s, Input{Title: "本の題"})
	data := csvText([]string{"id", "title"}, []string{a.ID, "新しい題"}, []string{"", "追加する本"})
	p, err := s.PlanImport(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, a.ID, 0, Patch{Title: ptr("別の端末で変えた題")}); err != nil {
		t.Fatal(err)
	}
	res, np, err := s.ApplyImport(ctx, data, p.Fingerprint)
	if !errors.Is(err, ErrImportChanged) || res != nil || np == nil || np.Fingerprint == p.Fingerprint {
		t.Fatalf("apply: %+v %+v %v", res, np, err)
	}
	if np.Updates[0].Changes[0].Old != "別の端末で変えた題" {
		t.Errorf("new plan = %+v", np.Updates)
	}
	if got, _ := s.Get(ctx, a.ID); got.Title != "別の端末で変えた題" {
		t.Errorf("applied: %+v", got)
	}
	if n := countBooks(t, s); n != 1 {
		t.Errorf("books = %d", n)
	}
	// 違う CSV と指紋の組も断る。
	if _, _, err := s.ApplyImport(ctx, append(data, "\n"...), np.Fingerprint); !errors.Is(err, ErrImportChanged) {
		t.Errorf("other data: %v", err)
	}
}

// 消した本の ID で取り込むと、新しい ID で追加する。
func TestImportTombstonedID(t *testing.T) {
	s := newStore(t)
	a := mustAdd(t, s, Input{Title: "消す本"})
	if err := s.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	data := csvText([]string{"id", "title"}, []string{a.ID, "消す本"})
	p, err := s.PlanImport(ctx, data)
	if err != nil || len(p.Adds) != 1 || p.Adds[0].ID != "" || p.Adds[0].Note == "" {
		t.Fatalf("%+v, %v", p, err)
	}
	if _, _, err := s.ApplyImport(ctx, data, p.Fingerprint); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("old id came back: %v", err)
	}
}

func TestImportBadCSV(t *testing.T) {
	s := newStore(t)
	var many strings.Builder
	many.WriteString("title\n")
	for i := 0; i <= MaxImportRows; i++ {
		many.WriteString("t\n")
	}
	for name, data := range map[string][]byte{
		"empty":     nil,
		"unknown":   []byte("title,price\nx,1\n"),
		"twice":     []byte("title,title\nx,y\n"),
		"no key":    []byte("memo\nx\n"),
		"not utf-8": []byte("title\n\x82\xa0\n"),
		"quotes":    []byte("title\n\"x\n"),
		"too large": bytes.Repeat([]byte("a"), MaxImportBytes+1),
		"too many":  []byte(many.String()),
	} {
		if _, err := s.PlanImport(ctx, data); !errors.Is(err, ErrBadCSV) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// BOM 付き・列の名前の大文字は受け付ける。
	if p, err := s.PlanImport(ctx, []byte(utf8BOM+"Title\r\nx\r\n")); err != nil || len(p.Adds) != 1 {
		t.Errorf("bom: %+v, %v", p, err)
	}
}

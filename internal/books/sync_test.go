package books

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// opID は、テスト用の op_id(n ごとに違う UUID の形)。
func opID(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

// readAll は、from から続きが無くなるまで limit ずつ取り、本・消す本・最後の変更番号を返す。
func readAll(t *testing.T, s *Store, from Cursor, limit int) ([]CopyBook, []string, int64) {
	t.Helper()
	var bs []CopyBook
	var removed []string
	for range 1000 {
		ch, err := s.Changes(ctx, from, limit)
		if err != nil {
			t.Fatal(err)
		}
		if len(ch.Books)+len(ch.Removed) > limit {
			t.Fatalf("page has %d items, limit %d", len(ch.Books)+len(ch.Removed), limit)
		}
		bs = append(bs, ch.Books...)
		removed = append(removed, ch.Removed...)
		if !ch.HasMore {
			if ch.ChangeSeq == nil || ch.Next != "" {
				t.Fatalf("last page: change_seq %v next %q", ch.ChangeSeq, ch.Next)
			}
			return bs, removed, *ch.ChangeSeq
		}
		if ch.ChangeSeq != nil {
			t.Fatal("change_seq on a page with more")
		}
		if from, err = ParseCursor(ch.Next); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("too many pages")
	return nil, nil, 0
}

func ids(bs []CopyBook) []string {
	var out []string
	for _, b := range bs {
		out = append(out, b.ID)
	}
	slices.Sort(out)
	return out
}

func sorted(s []string) []string { s = slices.Clone(s); slices.Sort(s); return s }

func TestChangesFullAndDelta(t *testing.T) {
	s := newStore(t)
	a := mustAdd(t, s, Input{Title: "ＮＯＲＡ ガミ Ⅰ", Series: "ＮＯＲＡ ガミ", Volume: "1", Tags: []string{"漫画"}})
	b := mustAdd(t, s, Input{ISBN: code(t, "978400000001"), Ownership: Released})
	mustAdd(t, s, Input{Title: "買う予定", Ownership: Wanted})

	bs, removed, seq := readAll(t, s, StartCursor(0), DefaultChangesLimit)
	if got, want := ids(bs), sorted([]string{a.ID, b.ID}); !slices.Equal(got, want) {
		t.Fatalf("full books = %v, want %v (wanted books are not copied)", got, want)
	}
	if len(removed) != 0 {
		t.Fatalf("full fetch returned removals %v", removed)
	}
	for _, c := range bs {
		if c.ID == a.ID {
			// 表示用の title・series は、整える前の書き方のまま。
			if c.Title != "ＮＯＲＡ ガミ Ⅰ" || c.Series != "ＮＯＲＡ ガミ" || c.TitleNorm == c.Title ||
				c.TitleNorm != a.TitleNorm || c.SeriesNorm != a.SeriesKey || c.Volume != "1" ||
				c.Ownership != Owned || !c.FormatPaper || c.Version != a.Version || !slices.Equal(c.Tags, []string{"漫画"}) {
				t.Fatalf("copy of a = %+v", c)
			}
		}
		if c.ID == b.ID && (c.ISBN != b.ISBN || c.Tags == nil) {
			t.Fatalf("copy of b = %+v", c)
		}
	}

	// 何も変わらなければ、空で同じ番号。
	bs, removed, seq2 := readAll(t, s, StartCursor(seq), DefaultChangesLimit)
	if len(bs)+len(removed) != 0 || seq2 != seq {
		t.Fatalf("no change: %v %v %d (was %d)", bs, removed, seq2, seq)
	}

	// 読んだに変える・買う予定に変える・消す。
	if _, err := s.Update(ctx, a.ID, 0, Patch{IsRead: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	c := mustAdd(t, s, Input{Title: "消す本"})
	if _, err := s.Update(ctx, b.ID, 0, Patch{Ownership: ptr(Wanted)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	bs, removed, seq3 := readAll(t, s, StartCursor(seq), DefaultChangesLimit)
	if len(bs) != 1 || bs[0].ID != a.ID || !bs[0].IsRead {
		t.Fatalf("delta books = %+v", bs)
	}
	if got, want := sorted(removed), sorted([]string{b.ID, c.ID}); !slices.Equal(got, want) {
		t.Fatalf("delta removed = %v, want %v", got, want)
	}
	if seq3 <= seq {
		t.Fatalf("change_seq did not advance: %d -> %d", seq, seq3)
	}
}

// 1 つの文で変わった本(同じ変更番号)が、ページの区切りをまたいでも、抜けも重なりもしない。
func TestChangesPagesSplitSameSeq(t *testing.T) {
	s := newStore(t)
	var want []string
	for i := range 7 {
		b := mustAdd(t, s, Input{Title: fmt.Sprintf("本 %d", i), Tags: []string{"古い名前"}})
		want = append(want, b.ID)
	}
	_, _, seq := readAll(t, s, StartCursor(0), DefaultChangesLimit)
	// タグの名前を変えると、7 冊が同じ変更番号になる。
	if err := s.RenameTag(ctx, "古い名前", "新しい名前"); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []int{1, 2, 3, 7, 8} {
		bs, removed, _ := readAll(t, s, StartCursor(seq), limit)
		if got := ids(bs); !slices.Equal(got, sorted(want)) || len(removed) != 0 {
			t.Fatalf("limit %d: got %v, want %v", limit, got, sorted(want))
		}
		for _, b := range bs {
			if !slices.Equal(b.Tags, []string{"新しい名前"}) {
				t.Fatalf("tags = %v", b.Tags)
			}
		}
	}
	// 最初の 1 回の取り直しも、区切って取れる。
	bs, _, _ := readAll(t, s, StartCursor(0), 2)
	if got := ids(bs); !slices.Equal(got, sorted(want)) {
		t.Fatalf("full in pages: %v", got)
	}
}

func TestChangesLimitDefault(t *testing.T) {
	s := newStore(t)
	for _, n := range []int{0, -1, MaxChangesLimit + 1} {
		if _, err := s.Changes(ctx, StartCursor(0), n); err != nil {
			t.Fatalf("limit %d: %v", n, err)
		}
	}
}

func TestCursor(t *testing.T) {
	for _, c := range []Cursor{
		{Full: true},
		{Seq: 12},
		{Full: true, Seq: 3, ID: opID(1)},
	} {
		got, err := ParseCursor(c.String())
		if err != nil || got != c {
			t.Fatalf("ParseCursor(%q) = %+v, %v", c.String(), got, err)
		}
	}
	for _, bad := range []string{"", "f", "f.1", "x.1.", "d.-1.", "d.a.", "d.1.zzz", "d.1." + opID(1) + "x"} {
		if _, err := ParseCursor(bad); !errors.Is(err, ErrBadCursor) {
			t.Fatalf("ParseCursor(%q) err = %v", bad, err)
		}
	}
}

func mustApply(t *testing.T, s *Store, op Operation) *OpResult {
	t.Helper()
	res, err := s.ApplyOperation(ctx, op)
	if err != nil {
		t.Fatalf("apply %+v: %v", op, err)
	}
	return res
}

func countBooks(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM books`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestApplyAddOnce(t *testing.T) {
	s := newStore(t)
	isbn13 := code(t, "978400000002")
	op := Operation{OpID: opID(1), Kind: OpAddISBN, Book: &OpBook{ISBN: isbn13, Tags: []string{"漫画"}}}
	res := mustApply(t, s, op)
	if res.Status != OpApplied || res.Book == nil || res.Book.ISBN != isbn13 || res.OpID != op.OpID || res.Replayed {
		t.Fatalf("first = %+v", res)
	}
	b, err := s.Get(ctx, res.BookID)
	if err != nil || b.InfoStatus != Pending || !slices.Equal(b.Tags, []string{"漫画"}) {
		t.Fatalf("book = %+v, %v", b, err)
	}

	// 同じ ID の 2 回目は、反映せずに 1 回目の結果を返す(大文字で送っても同じ ID)。
	op2 := op
	op2.OpID = "00000000-0000-4000-8000-000000000001"
	again := mustApply(t, s, op2)
	if !again.Replayed || again.BookID != res.BookID || again.Status != OpApplied {
		t.Fatalf("replay = %+v", again)
	}
	if n := countBooks(t, s); n != 1 {
		t.Fatalf("books = %d after replay", n)
	}

	// 同じ ID を別の種類に使うのは形の誤り。
	if _, err := s.ApplyOperation(ctx, Operation{OpID: opID(1), Kind: OpDelete, BookID: res.BookID, BaseVersion: 1}); !errors.Is(err, ErrBadOperation) {
		t.Fatalf("reused op_id: %v", err)
	}
}

func TestApplyAddDuplicate(t *testing.T) {
	s := newStore(t)
	isbn13 := code(t, "978400000003")
	web := mustAdd(t, s, Input{ISBN: isbn13})

	res := mustApply(t, s, Operation{OpID: opID(1), Kind: OpAddManual, Book: &OpBook{ISBN: isbn13, Title: "端末で入れた"}})
	if res.Status != OpDuplicate || len(res.Existing) != 1 || res.Existing[0].ID != web.ID || res.Book != nil {
		t.Fatalf("duplicate = %+v", res)
	}
	if n := countBooks(t, s); n != 1 {
		t.Fatalf("books = %d after duplicate", n)
	}
	// 「2 冊目として登録」は、新しい op_id と allow_duplicate で送り直す。
	res = mustApply(t, s, Operation{OpID: opID(2), Kind: OpAddManual, AllowDuplicate: true,
		Book: &OpBook{ISBN: isbn13, Title: "端末で入れた"}})
	if res.Status != OpApplied || res.BookID == web.ID {
		t.Fatalf("allow duplicate = %+v", res)
	}
	got, err := s.ManualFields(ctx, res.BookID)
	if err != nil || !slices.Equal(got, []string{"title"}) {
		t.Fatalf("manual fields = %v, %v", got, err)
	}
}

// ISBN の無い手入力の追加は、整えたタイトルと巻が同じ本を、既に登録していた本とみなす(§17.5)。
func TestApplyAddDuplicateByTitle(t *testing.T) {
	s := newStore(t)
	web := mustAdd(t, s, Input{Title: "月の船", Volume: "2"})
	mustAdd(t, s, Input{Title: "月の船", Volume: "3"})                    // 巻が違う
	mustAdd(t, s, Input{Title: "月の船", Volume: "2", Ownership: Wanted}) // 買う予定は重なりにしない

	add := func(n int, title, volume string, allow bool) *OpResult {
		return mustApply(t, s, Operation{OpID: opID(n), Kind: OpAddManual, AllowDuplicate: allow,
			Book: &OpBook{Title: title, Volume: volume}})
	}
	// 全角・空白の違いは整えて比べる。巻は番号で比べる。
	res := add(1, "月の船　", "２", false)
	if res.Status != OpDuplicate || len(res.Existing) != 1 || res.Existing[0].ID != web.ID {
		t.Fatalf("duplicate = %+v", res)
	}
	if res := add(2, "月の船", "4", false); res.Status != OpApplied {
		t.Fatalf("other volume = %+v", res)
	}
	if res := add(3, "別の本", "2", false); res.Status != OpApplied {
		t.Fatalf("other title = %+v", res)
	}
	if res := add(4, "月の船", "2", true); res.Status != OpApplied {
		t.Fatalf("allow duplicate = %+v", res)
	}
}

func TestApplyAddMovesWanted(t *testing.T) {
	s := newStore(t)
	isbn13 := code(t, "978400000004")
	w := mustAdd(t, s, Input{ISBN: isbn13, Ownership: Wanted})
	res := mustApply(t, s, Operation{OpID: opID(1), Kind: OpAddISBN, Book: &OpBook{ISBN: isbn13}})
	if res.Status != OpApplied || !res.MovedFromWanted || res.BookID != w.ID || res.Book.Ownership != Owned {
		t.Fatalf("move = %+v", res)
	}
}

func TestApplyChanges(t *testing.T) {
	s := newStore(t)
	b := mustAdd(t, s, Input{Title: "本"})

	res := mustApply(t, s, Operation{OpID: opID(1), Kind: OpSetRead, BookID: b.ID, BaseVersion: b.Version, IsRead: ptr(true)})
	if res.Status != OpApplied || !res.Book.IsRead || res.Book.Version != b.Version+1 {
		t.Fatalf("set read = %+v", res)
	}
	// 端末が古い版を知っているまま送ったら、食い違い。サーバーの今の値を返し、何も変えない。
	res = mustApply(t, s, Operation{OpID: opID(2), Kind: OpSetOwnership, BookID: b.ID, BaseVersion: b.Version, Ownership: Released})
	if res.Status != OpChanged || res.Book == nil || res.Book.Ownership != Owned || !res.Book.IsRead || res.Book.Version != b.Version+1 {
		t.Fatalf("stale = %+v", res)
	}
	// 今の版で送り直せば反映する(§17.5 で端末の値を残すとき)。
	res = mustApply(t, s, Operation{OpID: opID(3), Kind: OpSetOwnership, BookID: b.ID, BaseVersion: b.Version + 1, Ownership: Released})
	if res.Status != OpApplied || res.Book.Ownership != Released {
		t.Fatalf("retry = %+v", res)
	}
	// 削除も版を比べる。
	res = mustApply(t, s, Operation{OpID: opID(4), Kind: OpDelete, BookID: b.ID, BaseVersion: b.Version})
	if res.Status != OpChanged {
		t.Fatalf("stale delete = %+v", res)
	}
	res = mustApply(t, s, Operation{OpID: opID(5), Kind: OpDelete, BookID: b.ID, BaseVersion: b.Version + 2})
	if res.Status != OpApplied || countBooks(t, s) != 0 {
		t.Fatalf("delete = %+v", res)
	}
	// 消えた本への変更は deleted。消えた本の削除は、望んだ形なので applied。
	res = mustApply(t, s, Operation{OpID: opID(6), Kind: OpSetRead, BookID: b.ID, BaseVersion: 3, IsRead: ptr(false)})
	if res.Status != OpDeleted || res.BookID != b.ID || res.Book != nil {
		t.Fatalf("change deleted = %+v", res)
	}
	res = mustApply(t, s, Operation{OpID: opID(7), Kind: OpDelete, BookID: b.ID, BaseVersion: 3})
	if res.Status != OpApplied {
		t.Fatalf("delete deleted = %+v", res)
	}
}

func TestApplyRejectedIsRecorded(t *testing.T) {
	s := newStore(t)
	for i, op := range []Operation{
		{Kind: OpAddISBN, Book: &OpBook{ISBN: "9784000000000x"}},
		{Kind: OpAddManual, Book: &OpBook{Title: "  "}},
		{Kind: OpAddManual, Book: &OpBook{Title: "本", ReleaseDate: "2026-13"}},
		{Kind: OpAddManual, Book: &OpBook{Title: "本", Tags: []string{"a;b"}}},
	} {
		op.OpID = opID(i + 1)
		res := mustApply(t, s, op)
		if res.Status != OpRejected || res.Error == "" {
			t.Fatalf("%d: %+v", i, res)
		}
		if again := mustApply(t, s, op); !again.Replayed || again.Status != OpRejected {
			t.Fatalf("%d replay: %+v", i, again)
		}
	}
	b := mustAdd(t, s, Input{Title: "本"})
	res := mustApply(t, s, Operation{OpID: opID(10), Kind: OpSetOwnership, BookID: b.ID, BaseVersion: b.Version, Ownership: "lost"})
	if res.Status != OpRejected {
		t.Fatalf("bad ownership: %+v", res)
	}
	if n := countBooks(t, s); n != 1 {
		t.Fatalf("books = %d", n)
	}
}

func TestApplyBadOperations(t *testing.T) {
	s := newStore(t)
	id := opID(99)
	tr := true
	for i, op := range []Operation{
		{OpID: "not-a-uuid", Kind: OpAddISBN, Book: &OpBook{ISBN: "9784000000001"}},
		{OpID: id, Kind: "rename"},
		{OpID: id, Kind: OpAddISBN},
		{OpID: id, Kind: OpAddISBN, Book: &OpBook{}},
		{OpID: id, Kind: OpAddISBN, Book: &OpBook{ISBN: "9784000000001", Title: "x"}},
		{OpID: id, Kind: OpAddISBN, Book: &OpBook{ISBN: "9784000000001"}, BookID: id},
		{OpID: id, Kind: OpAddManual, Book: &OpBook{Title: "x"}, Ownership: Owned},
		{OpID: id, Kind: OpSetRead, BookID: id, IsRead: &tr},
		{OpID: id, Kind: OpSetRead, BookID: "x", BaseVersion: 1, IsRead: &tr},
		{OpID: id, Kind: OpSetRead, BookID: id, BaseVersion: 1},
		{OpID: id, Kind: OpSetRead, BookID: id, BaseVersion: 1, IsRead: &tr, Ownership: Owned},
		{OpID: id, Kind: OpSetOwnership, BookID: id, BaseVersion: 1},
		{OpID: id, Kind: OpDelete, BookID: id, BaseVersion: 1, AllowDuplicate: true},
		{OpID: id, Kind: OpDelete, BookID: id, BaseVersion: 1, Book: &OpBook{}},
	} {
		if _, err := s.ApplyOperation(ctx, op); !errors.Is(err, ErrBadOperation) {
			t.Fatalf("%d: %+v: err = %v", i, op, err)
		}
	}
	// 表紙は JSON の操作では受け取らない(ApplyCover で受け取る)。
	if _, err := s.ApplyOperation(ctx, Operation{OpID: id, Kind: OpCover}); !errors.Is(err, ErrBadOperation) {
		t.Fatalf("cover: %v", err)
	}
	// 形の誤りは記録しない。
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM applied_operations`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("applied_operations = %d, %v", n, err)
	}
}

// 写しの title・series は CopyTextMaxRunes 文字で切る(差分の取り直しと、操作の結果の両方)。
func TestCopyTextClipped(t *testing.T) {
	s := newStore(t)
	long := strings.Repeat("長", CopyTextMaxRunes+10)
	b := mustAdd(t, s, Input{Title: long, Series: long})
	bs, _, _ := readAll(t, s, StartCursor(0), DefaultChangesLimit)
	if len(bs) != 1 || utf8.RuneCountInString(bs[0].Title) != CopyTextMaxRunes || bs[0].Series != bs[0].Title {
		t.Fatalf("changes: %d runes", utf8.RuneCountInString(bs[0].Title))
	}
	res := mustApply(t, s, Operation{OpID: opID(1), Kind: OpSetRead, BookID: b.ID, BaseVersion: b.Version, IsRead: ptr(true)})
	if utf8.RuneCountInString(res.Book.Title) != CopyTextMaxRunes {
		t.Fatalf("op result: %d runes", utf8.RuneCountInString(res.Book.Title))
	}
	if got, _ := s.Get(ctx, b.ID); got.Title != long {
		t.Fatal("server book was cut")
	}
}

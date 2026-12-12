package books

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	"kuchiyose/internal/db"
	"kuchiyose/internal/isbn"
)

// newStore は、一時フォルダーの SQLite の上の Store を返す。時計は呼ぶたびに 1 秒進む。
func newStore(t *testing.T) *Store {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), db.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	s := New(d)
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time {
		clock = clock.Add(time.Second)
		return clock
	}
	return s
}

// code は、12 桁から、チェックディジットの合う ISBN-13 を作る(テスト用の、実在を問わない番号)。
func code(t *testing.T, d12 string) string {
	t.Helper()
	for c := '0'; c <= '9'; c++ {
		if s := d12 + string(c); isbn.ValidEAN13(s) {
			return s
		}
	}
	t.Fatalf("no check digit for %q", d12)
	return ""
}

func ptr[T any](v T) *T { return &v }

var ctx = context.Background()

func mustAdd(t *testing.T, s *Store, in Input) *Book {
	t.Helper()
	var r *AddResult
	var err error
	if in.Title == "" {
		r, err = s.AddByISBN(ctx, in)
	} else {
		r, err = s.AddManual(ctx, in)
	}
	if err != nil {
		t.Fatalf("add %+v: %v", in, err)
	}
	return r.Book
}

var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestNewID(t *testing.T) {
	seen := map[string]bool{}
	for range 1000 {
		id := newID()
		if !uuidV4.MatchString(id) {
			t.Fatalf("newID() = %q, not a UUID v4", id)
		}
		if seen[id] {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = true
	}
}

func TestAddManual(t *testing.T) {
	s := newStore(t)

	if _, err := s.AddManual(ctx, Input{Title: "  "}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty title: err = %v, want ErrInvalid", err)
	}

	r, err := s.AddManual(ctx, Input{
		Title:        "ＳＴＡＲ　図書館",
		TitleReading: "スター トショカン",
		Series:       "星の図書館（新装版）",
		Volume:       "第２巻",
		Publisher:    "例の出版社",
		Authors:      []Author{{Name: "山田 太郎", Role: "著"}, {Name: " ", Role: ""}},
		Tags:         []string{"漫画", " 漫画 ", "棚A"},
		Location:     " 寝室の本棚 2 段目 ",
	})
	if err != nil {
		t.Fatal(err)
	}
	b := r.Book
	if r.MovedFromWanted {
		t.Error("MovedFromWanted = true")
	}
	if !uuidV4.MatchString(b.ID) {
		t.Errorf("ID = %q", b.ID)
	}
	if b.Version != 1 || b.ChangeSeq == 0 {
		t.Errorf("version = %d, change_seq = %d", b.Version, b.ChangeSeq)
	}
	if b.InfoStatus != Confirmed {
		t.Errorf("info status = %q, want confirmed (no ISBN)", b.InfoStatus)
	}
	if b.Ownership != Owned || !b.FormatPaper || b.FormatEbook || b.Copies != 1 {
		t.Errorf("defaults: %q paper=%v ebook=%v copies=%d", b.Ownership, b.FormatPaper, b.FormatEbook, b.Copies)
	}
	if b.TitleNorm != "star 図書館" || b.TitleReadingNorm != "すたー としょかん" || b.SeriesKey != "星の図書館" {
		t.Errorf("norms = %q / %q / %q", b.TitleNorm, b.TitleReadingNorm, b.SeriesKey)
	}
	if b.VolumeNumber == nil || *b.VolumeNumber != 2 {
		t.Errorf("volume number = %v", b.VolumeNumber)
	}
	if !slices.Equal(b.Authors, []Author{{Name: "山田 太郎", Role: "著"}}) {
		t.Errorf("authors = %v", b.Authors)
	}
	if !slices.Equal(b.Tags, []string{"棚A", "漫画"}) {
		t.Errorf("tags = %v", b.Tags)
	}
	if b.Location != "寝室の本棚 2 段目" {
		t.Errorf("location = %q", b.Location)
	}
	got, _ := s.ManualFields(ctx, b.ID)
	want := []string{"authors", "publisher", "series", "title", "title_reading", "volume"}
	if !slices.Equal(got, want) {
		t.Errorf("manual fields = %v, want %v", got, want)
	}

	// ISBN つきの手入力は、空の項目を引き直しで埋めるため「情報待ち」。
	b2 := mustAdd(t, s, Input{Title: "別の本", ISBN: "978-4-" + code(t, "978499999990")[4:]})
	if b2.InfoStatus != Pending {
		t.Errorf("manual with ISBN: info status = %q, want pending", b2.InfoStatus)
	}

	for _, in := range []Input{
		{Title: "x", ReleaseDate: "2026-13"},
		{Title: "x", ReleaseDate: "26-01-01"},
		{Title: "x", Ownership: "lent"},
		{Title: "x", Copies: -1},
		{Title: "x", Tags: []string{"a;b"}},
		{Title: "x", Authors: []Author{{Name: "", Role: "画"}}},
		{Title: "x", ISBN: "4910000000008"},
	} {
		if _, err := s.AddManual(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("AddManual(%+v): err = %v, want ErrInvalid", in, err)
		}
	}
	for _, d := range []string{"2026", "2026-12", "2026-12-31"} {
		if _, err := s.AddManual(ctx, Input{Title: "x", ReleaseDate: d}); err != nil {
			t.Errorf("release date %q: %v", d, err)
		}
	}
}

func TestAddByISBN(t *testing.T) {
	s := newStore(t)

	if _, err := s.AddByISBN(ctx, Input{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no ISBN: err = %v", err)
	}
	_, err := s.AddByISBN(ctx, Input{ISBN: "4910000000008"})
	if !errors.Is(err, ErrInvalid) || !errors.Is(err, isbn.ErrMagazine) {
		t.Fatalf("magazine: err = %v", err)
	}
	if _, err := s.AddByISBN(ctx, Input{ISBN: "1920000000000"}); !errors.Is(err, isbn.ErrSecondRow) {
		t.Fatalf("second row: err = %v", err)
	}

	// ISBN-10 は ISBN-13 に直して入れる。
	b := mustAdd(t, s, Input{ISBN: "0-306-40615-2", FormatEbook: true})
	if b.ISBN != "9780306406157" {
		t.Errorf("ISBN = %q", b.ISBN)
	}
	if b.InfoStatus != Pending || b.Title != "" {
		t.Errorf("info status = %q, title = %q", b.InfoStatus, b.Title)
	}
	if b.FormatPaper || !b.FormatEbook {
		t.Errorf("format paper=%v ebook=%v", b.FormatPaper, b.FormatEbook)
	}
	if fs, _ := s.ManualFields(ctx, b.ID); len(fs) != 0 {
		t.Errorf("manual fields = %v, want none", fs)
	}
}

func TestWantedMovesToOwned(t *testing.T) {
	s := newStore(t)
	c := code(t, "978400000001")

	wanted := mustAdd(t, s, Input{ISBN: c, Ownership: Wanted, Tags: []string{"欲しい"}})

	// 同じ ISBN を「持っている」で登録すると、新しい本は作らずに買う予定の本を移す。
	r, err := s.AddByISBN(ctx, Input{ISBN: c, FormatPaper: true, FormatEbook: true, Location: "居間", Tags: []string{"買った"}})
	if err != nil {
		t.Fatal(err)
	}
	if !r.MovedFromWanted || r.Book.ID != wanted.ID {
		t.Fatalf("moved = %v, id = %q (want %q)", r.MovedFromWanted, r.Book.ID, wanted.ID)
	}
	b := r.Book
	if b.Ownership != Owned || !b.FormatPaper || !b.FormatEbook || b.Location != "居間" || b.Version != 2 {
		t.Errorf("moved book = %+v", b)
	}
	if !slices.Equal(b.Tags, []string{"欲しい", "買った"}) {
		t.Errorf("tags = %v", b.Tags)
	}
	if p, _ := s.List(ctx, Query{}); p.Total != 1 {
		t.Errorf("books = %d, want 1", p.Total)
	}

	// もう持っている本を登録すると、2 冊目として作る(§17.5)。
	r2, err := s.AddByISBN(ctx, Input{ISBN: c})
	if err != nil {
		t.Fatal(err)
	}
	if r2.MovedFromWanted || r2.Book.ID == wanted.ID {
		t.Errorf("second copy: moved = %v", r2.MovedFromWanted)
	}

	// 買う予定で登録しても、移さない。
	c2 := code(t, "978400000002")
	mustAdd(t, s, Input{ISBN: c2, Ownership: Wanted})
	r3, err := s.AddByISBN(ctx, Input{ISBN: c2, Ownership: Wanted})
	if err != nil || r3.MovedFromWanted {
		t.Errorf("wanted again: moved = %v, err = %v", r3.MovedFromWanted, err)
	}
}

func TestUpdate(t *testing.T) {
	s := newStore(t)
	c := code(t, "978400000003")
	b := mustAdd(t, s, Input{ISBN: c})
	seq := b.ChangeSeq

	b2, err := s.Update(ctx, b.ID, 1, Patch{Title: ptr("夜の庭"), Volume: ptr("３"), Authors: &[]Author{{Name: "佐藤 花子", Role: "作"}}})
	if err != nil {
		t.Fatal(err)
	}
	if b2.Version != 2 || b2.ChangeSeq <= seq || b2.Title != "夜の庭" || b2.TitleNorm != "夜の庭" {
		t.Errorf("after update: %+v", b2)
	}
	if b2.VolumeNumber == nil || *b2.VolumeNumber != 3 {
		t.Errorf("volume number = %v", b2.VolumeNumber)
	}
	if fs, _ := s.ManualFields(ctx, b.ID); !slices.Equal(fs, []string{"authors", "title", "volume"}) {
		t.Errorf("manual fields = %v", fs)
	}

	// 値の変わらない変更では、版を増やさない。
	b3, err := s.Update(ctx, b.ID, 2, Patch{Title: ptr(" 夜の庭 "), Authors: &[]Author{{Name: "佐藤 花子", Role: "作"}}})
	if err != nil || b3.Version != 2 {
		t.Errorf("no-op update: version = %d, err = %v", b3.Version, err)
	}

	// 古い版での変更は食い違い(§17.5)。
	if _, err := s.Update(ctx, b.ID, 1, Patch{IsRead: ptr(true)}); !errors.Is(err, ErrConflict) {
		t.Errorf("stale version: err = %v", err)
	}

	// 持ち方・読んだは版を増やすが、手で直した印は付けない。手放した本は消さずに残る。
	b4, err := s.Update(ctx, b.ID, 0, Patch{Ownership: ptr(Released), IsRead: ptr(true), Copies: ptr(2)})
	if err != nil {
		t.Fatal(err)
	}
	if b4.Version != 3 || b4.Ownership != Released || !b4.IsRead || b4.Copies != 2 {
		t.Errorf("after release: %+v", b4)
	}
	if fs, _ := s.ManualFields(ctx, b.ID); !slices.Equal(fs, []string{"authors", "title", "volume"}) {
		t.Errorf("manual fields after release = %v", fs)
	}

	for name, p := range map[string]Patch{
		"no format":         {FormatPaper: ptr(false)},
		"zero copies":       {Copies: ptr(0)},
		"bad isbn":          {ISBN: ptr("9784000000001")},
		"bad ownership":     {Ownership: ptr(Ownership("x"))},
		"bad release":       {ReleaseDate: ptr("2026-02-30x")},
		"no title, no isbn": {ISBN: ptr(""), Title: ptr("")},
	} {
		if _, err := s.Update(ctx, b.ID, 0, p); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := s.Update(ctx, "00000000-0000-4000-8000-000000000000", 0, Patch{IsRead: ptr(true)}); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing book: err = %v", err)
	}

	// 電子だけにできる。ISBN を消せる(タイトルがあるので)。
	b5, err := s.Update(ctx, b.ID, 0, Patch{FormatPaper: ptr(false), FormatEbook: ptr(true), ISBN: ptr("")})
	if err != nil || b5.FormatPaper || !b5.FormatEbook || b5.ISBN != "" {
		t.Errorf("ebook only: %+v, %v", b5, err)
	}
}

func TestDelete(t *testing.T) {
	s := newStore(t)
	b := mustAdd(t, s, Input{Title: "消す本", Tags: []string{"t"}, Authors: []Author{{Name: "a"}}})
	if err := s.Delete(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, b.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get after delete: err = %v", err)
	}
	if err := s.Delete(ctx, b.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice: err = %v", err)
	}
	var n int
	s.db.QueryRow(`SELECT count(*) FROM book_tombstones WHERE id = ?`, b.ID).Scan(&n)
	if n != 1 {
		t.Errorf("tombstones = %d, want 1", n)
	}
	s.db.QueryRow(`SELECT count(*) FROM book_authors`).Scan(&n)
	if n != 0 {
		t.Errorf("authors left = %d", n)
	}
}

func TestTags(t *testing.T) {
	s := newStore(t)
	b := mustAdd(t, s, Input{Title: "本"})

	if err := s.AddTag(ctx, b.ID, " 小説 "); err != nil {
		t.Fatal(err)
	}
	if err := s.AddTag(ctx, b.ID, "小説"); err != nil { // 二度目は何もしない
		t.Fatal(err)
	}
	got, _ := s.Get(ctx, b.ID)
	if !slices.Equal(got.Tags, []string{"小説"}) || got.Version != 2 {
		t.Errorf("after add: tags = %v, version = %d", got.Tags, got.Version)
	}
	if err := s.AddTag(ctx, b.ID, "a;b"); !errors.Is(err, ErrInvalid) {
		t.Errorf("';' in tag: err = %v", err)
	}
	if err := s.AddTag(ctx, "00000000-0000-4000-8000-000000000000", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing book: err = %v", err)
	}

	b2 := mustAdd(t, s, Input{Title: "本 2", Tags: []string{"小説", "SF"}})
	if err := s.RenameTag(ctx, "小説", "読み物"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get(ctx, b.ID)
	if !slices.Equal(got.Tags, []string{"読み物"}) || got.Version != 2 {
		t.Errorf("after rename: tags = %v, version = %d (rename does not bump version)", got.Tags, got.Version)
	}
	if err := s.RenameTag(ctx, "読み物", "SF"); !errors.Is(err, ErrExists) {
		t.Errorf("rename to existing: err = %v", err)
	}
	if err := s.RenameTag(ctx, "無いタグ", "新しい"); !errors.Is(err, ErrNotFound) {
		t.Errorf("rename missing: err = %v", err)
	}

	if err := s.RemoveTag(ctx, b2.ID, "読み物"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get(ctx, b2.ID)
	if !slices.Equal(got.Tags, []string{"SF"}) || got.Version != 2 {
		t.Errorf("after remove: tags = %v, version = %d", got.Tags, got.Version)
	}
	if err := s.RemoveTag(ctx, b2.ID, "読み物"); err != nil { // 付いていなければ何もしない
		t.Fatal(err)
	}
	got, _ = s.Get(ctx, b2.ID)
	if got.Version != 2 {
		t.Errorf("removing an absent tag bumped the version to %d", got.Version)
	}

	tags, err := s.Tags(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []Tag{{Name: "SF", Books: 1}, {Name: "読み物", Books: 1}}
	if len(tags) != len(want) {
		t.Fatalf("tags = %+v", tags)
	}
	for i := range want {
		if tags[i].Name != want[i].Name || tags[i].Books != want[i].Books {
			t.Errorf("tags[%d] = %+v, want %+v", i, tags[i], want[i])
		}
	}
}

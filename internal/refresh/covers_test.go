package refresh

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"kuchiyose/internal/books"
	"kuchiyose/internal/covers"
	"kuchiyose/internal/db"
	"kuchiyose/internal/sources"
)

// fakeCovers は、URL ごとに決めた結果を返す表紙の取り先。取った URL を覚える。
type fakeCovers struct {
	mu    sync.Mutex
	got   []string
	byURL map[string][]byte // 無い URL は covers.ErrNotFound
}

func (f *fakeCovers) Fetch(_ context.Context, u string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, u)
	if d, ok := f.byURL[u]; ok {
		return d, nil
	}
	return nil, covers.ErrNotFound
}

func (f *fakeCovers) fetched() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got)
}

const (
	openBDCover = "https://cover.openbd.jp/x.jpg"
	olCover     = "https://covers.openlibrary.org/b/isbn/x-L.jpg?default=false"
)

func setupCovers(t *testing.T) (*books.Store, *fakeSource, *fakeCovers, *Refresher) {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), db.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	store := books.New(d).WithCoverDir(t.TempDir())
	src := &fakeSource{byISBN: map[string]func(context.Context) (*sources.ISBNLookup, error){}, series: map[string]sources.Result{}}
	fc := &fakeCovers{byURL: map[string][]byte{}}
	r := New(Options{Store: store, Source: src, Covers: fc, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Location: jst})
	return store, src, fc, r
}

// withCovers は、見つかった結果に表紙の候補を付ける。
func withCovers(fn func(context.Context) (*sources.ISBNLookup, error), urls ...string) func(context.Context) (*sources.ISBNLookup, error) {
	return func(ctx context.Context) (*sources.ISBNLookup, error) {
		l, err := fn(ctx)
		if l != nil {
			l.CoverURLs = urls
		}
		return l, err
	}
}

func TestRunOnceFetchesCovers(t *testing.T) {
	store, src, fc, r := setupCovers(t)
	c1, c2 := code(t, "978400000911"), code(t, "978400000912")
	b1 := add(t, store, books.Input{ISBN: c1})
	b2 := add(t, store, books.Input{ISBN: c2})
	// 確定した本で、表紙だけが無い本(表紙の無い本も引き直しの対象になる)。
	b3 := add(t, store, books.Input{ISBN: code(t, "978400000913"), Title: "確定した本"})
	if _, err := store.Update(ctx, b3.ID, 0, books.Patch{InfoStatus: new(books.Confirmed)}); err != nil {
		t.Fatal(err)
	}
	src.byISBN[c1] = withCovers(found(c1, sources.Record{Source: sources.NDL, Title: "本 1"}), openBDCover, olCover)
	// b2 は書誌がどこにも無いが、表紙の候補(Open Library)はある。
	src.byISBN[c2] = withCovers(func(context.Context) (*sources.ISBNLookup, error) {
		return &sources.ISBNLookup{ISBN: c2, Results: []sources.Result{{Source: sources.NDL, QueryKind: "isbn", Query: c2, Outcome: sources.NotFound}}}, nil
	}, olCover)
	fc.byURL[olCover] = []byte("ol-jpeg")

	if _, err := r.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{b1.ID, b2.ID} {
		b, _ := store.Get(ctx, id)
		if b.CoverSource != sources.OpenLibrary || books.CoverURL(b) == "" {
			t.Fatalf("book %s cover source %q", id, b.CoverSource)
		}
	}
	if !slices.Contains(src.lookups, b3.ISBN) {
		t.Fatalf("no-cover book not refreshed: %v", src.lookups)
	}
	// openBD(無かった)→ Open Library の順に試した。
	if got := fc.fetched(); !slices.Equal(got[:2], []string{openBDCover, olCover}) {
		t.Fatalf("fetched = %v", got)
	}

	// 表紙のある本は、次の実行で表紙を取りに行かない。
	before := len(fc.fetched())
	if _, err := r.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	for _, u := range fc.fetched()[before:] {
		t.Fatalf("fetched again: %s", u)
	}
}

func TestOwnCoverIsKept(t *testing.T) {
	store, src, fc, r := setupCovers(t)
	c := code(t, "978400000921")
	b := add(t, store, books.Input{ISBN: c})
	if _, err := store.SetCover(ctx, b.ID, []byte("own"), books.OwnCover); err != nil {
		t.Fatal(err)
	}
	src.byISBN[c] = withCovers(found(c, sources.Record{Source: sources.NDL, Title: "本"}), openBDCover)
	fc.byURL[openBDCover] = []byte("auto")
	if _, _, err := r.RefreshBook(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	r.fetchCover(ctx, b.ID, []string{openBDCover})
	if got, _ := store.Get(ctx, b.ID); got.CoverSource != books.OwnCover {
		t.Fatalf("own cover replaced by %q", got.CoverSource)
	}
	if len(fc.fetched()) != 0 {
		t.Fatalf("fetched for a book with own cover: %v", fc.fetched())
	}
}

// 登録のときに頼んだ表紙は、Run の中のゴルーチンが取る。Run は ctx が終われば、それを待って返る。
func TestQueueCover(t *testing.T) {
	store, _, fc, r := setupCovers(t)
	b := add(t, store, books.Input{Title: "本"})
	fc.byURL[openBDCover] = []byte("queued")
	c, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { r.Run(c); close(done) }()
	r.QueueCover(b.ID, []string{openBDCover})
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, _ := store.Get(ctx, b.ID)
		if got.CoverSource == sources.OpenBD {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("queued cover not fetched")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return")
	}
	// あふれた分は捨てる(待たない)。
	for range coverQueueSize + 10 {
		r.QueueCover(b.ID, []string{openBDCover})
	}
}

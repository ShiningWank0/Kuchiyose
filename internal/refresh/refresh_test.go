package refresh

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"kuchiyose/internal/books"
	"kuchiyose/internal/db"
	"kuchiyose/internal/isbn"
	"kuchiyose/internal/sources"
)

var jst = time.FixedZone("JST", 9*60*60)

// code は、12 桁から、チェックディジットの合う ISBN-13 を作る(テスト用の番号)。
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

// fakeSource は、決めた結果を返す情報源。問い合わせを覚える。
type fakeSource struct {
	mu      sync.Mutex
	lookups []string
	titles  []string
	byISBN  map[string]func(ctx context.Context) (*sources.ISBNLookup, error)
	series  map[string]sources.Result
}

func (f *fakeSource) LookupISBN(ctx context.Context, c string) (*sources.ISBNLookup, error) {
	f.mu.Lock()
	f.lookups = append(f.lookups, c)
	fn := f.byISBN[c]
	f.mu.Unlock()
	if fn == nil {
		return &sources.ISBNLookup{ISBN: c, Results: []sources.Result{{Source: sources.NDL, QueryKind: "isbn", Query: c, Outcome: sources.NotFound}}}, nil
	}
	return fn(ctx)
}

func (f *fakeSource) SearchNewVolumes(ctx context.Context, title string, fromYear int) sources.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.titles = append(f.titles, title)
	if r, ok := f.series[title]; ok {
		return r
	}
	return sources.Result{Source: sources.NDL, QueryKind: "title", Query: title, Outcome: sources.NotFound}
}

func found(c string, rec sources.Record) func(context.Context) (*sources.ISBNLookup, error) {
	return func(context.Context) (*sources.ISBNLookup, error) {
		rec.ISBN = c
		return &sources.ISBNLookup{ISBN: c, Record: &rec,
			Results: []sources.Result{{Source: rec.Source, QueryKind: "isbn", Query: c, Outcome: sources.Found, Payload: []byte("x")}}}, nil
	}
}

func setup(t *testing.T, now func() time.Time) (*books.Store, *fakeSource, *Refresher) {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), db.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	store := books.New(d)
	src := &fakeSource{byISBN: map[string]func(context.Context) (*sources.ISBNLookup, error){}, series: map[string]sources.Result{}}
	r := New(Options{Store: store, Source: src, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: now, Location: jst})
	return store, src, r
}

var ctx = context.Background()

func add(t *testing.T, s *books.Store, in books.Input) *books.Book {
	t.Helper()
	var res *books.AddResult
	var err error
	if in.Title == "" {
		res, err = s.AddByISBN(ctx, in)
	} else {
		res, err = s.AddManual(ctx, in)
	}
	if err != nil {
		t.Fatal(err)
	}
	return res.Book
}

func TestRunOnce(t *testing.T) {
	store, src, r := setup(t, nil)
	cFound, cMissing, cFail := code(t, "978400000901"), code(t, "978400000902"), code(t, "978400000903")
	bFound := add(t, store, books.Input{ISBN: cFound})
	bMissing := add(t, store, books.Input{ISBN: cMissing})
	bFail := add(t, store, books.Input{ISBN: cFail})
	add(t, store, books.Input{Title: "月の船 2", Series: "月の船", Volume: "2"})

	src.byISBN[cFound] = found(cFound, sources.Record{Source: sources.NDL, Title: "見つかった本", Publisher: "出版社"})
	src.byISBN[cFail] = func(context.Context) (*sources.ISBNLookup, error) {
		return &sources.ISBNLookup{ISBN: cFail, Results: []sources.Result{
			{Source: sources.NDL, QueryKind: "isbn", Query: cFail, Outcome: sources.Failed, Err: errors.New("HTTP 500")},
			{Source: sources.OpenBD, QueryKind: "isbn", Query: cFail, Outcome: sources.Failed, Err: errors.New("timeout")},
		}}, nil
	}
	newVol := code(t, "978400000904")
	src.series["月の船"] = sources.Result{Source: sources.NDL, QueryKind: "title", Query: "月の船", Outcome: sources.Found, Records: []sources.Record{
		{Title: "月の船", Series: "月の船", Volume: "1"},                                          // 持っている最大の巻より前
		{Title: "月の船", Series: "月の船", Volume: "3", ISBN: newVol, ReleaseDate: "2027-01-15"}, // 新刊
		{Title: "月の船 4", Series: "月の船", Volume: "4"},                                        // 新刊(ISBN なし)
		{Title: "月の船ガイド", Series: "月の船ガイド", Volume: "5"},                                    // 別のシリーズ
		{Title: "月の船 外伝"},                                                                   // 巻が無い
	}}

	rep, err := r.RunOnce(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Books != 3 || rep.Found != 1 || rep.NotFound != 1 || rep.Failed != 1 ||
		rep.Series != 1 || rep.SeriesFailed != 0 || rep.NewReleases != 2 || rep.Stopped || rep.Finished.Before(rep.Started) {
		t.Errorf("report = %+v", rep)
	}

	b, _ := store.Get(ctx, bFound.ID)
	if b.InfoStatus != books.Confirmed || b.Title != "見つかった本" || b.Publisher != "出版社" {
		t.Errorf("found book = %+v", b)
	}
	if res, err := store.SourceResult(ctx, sources.NDL, "isbn", cFound); err != nil || res.Outcome != sources.Found {
		t.Errorf("source result = %+v, %v", res, err)
	}
	for id, want := range map[string]sources.Outcome{bFound.ID: sources.Found, bMissing.ID: sources.NotFound, bFail.ID: sources.Failed} {
		rec, err := store.LastRefresh(ctx, id)
		if err != nil || rec.Outcome != want {
			t.Errorf("refresh record of %s = %+v, %v; want %s", id, rec, err, want)
		}
		if want == sources.Failed && (rec.Error == "" || !strings.Contains(rec.Error, "HTTP 500") || !strings.Contains(rec.Error, "timeout")) {
			t.Errorf("failure text = %q", rec.Error)
		}
	}
	sr, _ := store.SeriesByKey(ctx, "月の船")
	if sr.KnownLatest != 4 {
		t.Errorf("known latest = %d", sr.KnownLatest)
	}

	// 2 回目: 新刊は 2 回入れない。見つかった本はもう対象でない。
	rep, err = r.RunOnce(ctx)
	if err != nil || rep.NewReleases != 0 || rep.Books != 2 {
		t.Errorf("second run = %+v, %v", rep, err)
	}
}

func TestRunOnceExclusiveAndCancel(t *testing.T) {
	store, src, r := setup(t, nil)
	c1, c2 := code(t, "978400001001"), code(t, "978400001002")
	b1 := add(t, store, books.Input{ISBN: c1})
	add(t, store, books.Input{ISBN: c2})

	entered := make(chan struct{})
	src.byISBN[c1] = func(ctx context.Context) (*sources.ISBNLookup, error) {
		close(entered)
		<-ctx.Done() // 止められるまで返らない問い合わせ
		return nil, ctx.Err()
	}
	runCtx, cancel := context.WithCancel(ctx)
	type result struct {
		rep *Report
		err error
	}
	done := make(chan result, 1)
	go func() {
		rep, err := r.RunOnce(runCtx)
		done <- result{rep, err}
	}()
	<-entered

	// 同時に 2 つは走らない。
	if _, err := r.RunOnce(ctx); !errors.Is(err, ErrRunning) {
		t.Errorf("second run: err = %v, want ErrRunning", err)
	}

	cancel()
	select {
	case res := <-done:
		if !errors.Is(res.err, context.Canceled) || !res.rep.Stopped || res.rep.Books != 0 {
			t.Errorf("cancelled run = %+v, %v", res.rep, res.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunOnce did not stop after cancel")
	}
	// 止めた本は試した記録を残さない(次の実行で、また先に引く)。2 冊目は問い合わせていない。
	if _, err := store.LastRefresh(ctx, b1.ID); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("record after cancel: err = %v", err)
	}
	if len(src.lookups) != 1 {
		t.Errorf("lookups = %v", src.lookups)
	}

	// 終われば、また走れる。
	src.byISBN[c1] = nil
	if _, err := r.RunOnce(ctx); err != nil {
		t.Errorf("run after cancel: %v", err)
	}
}

func TestRefreshBook(t *testing.T) {
	// 時計を 1 年先にして、情報待ちの日数を過ぎた本にする。
	store, src, r := setup(t, func() time.Time { return time.Now().AddDate(1, 0, 0) })
	c := code(t, "978400001101")
	b := add(t, store, books.Input{ISBN: c})
	manual := add(t, store, books.Input{Title: "ISBN の無い本"})

	// 毎日の実行では引かない(止めた本)。
	if rep, _ := r.RunOnce(ctx); rep.Books != 0 {
		t.Errorf("daily run refreshed an expired book: %+v", rep)
	}
	// 今すぐ引き直すなら引ける。
	src.byISBN[c] = found(c, sources.Record{Source: sources.NDL, Title: "引き直した本"})
	got, outcome, err := r.RefreshBook(ctx, b.ID)
	if err != nil || outcome != sources.Found || got.Title != "引き直した本" || got.InfoStatus != books.Confirmed {
		t.Errorf("refresh = %+v, %q, %v", got, outcome, err)
	}

	src.byISBN[c] = func(context.Context) (*sources.ISBNLookup, error) { return nil, errors.New("broken") }
	if _, outcome, err := r.RefreshBook(ctx, b.ID); outcome != sources.Failed || err == nil {
		t.Errorf("failure: %q, %v", outcome, err)
	}
	if _, _, err := r.RefreshBook(ctx, manual.ID); !errors.Is(err, ErrNoISBN) {
		t.Errorf("no ISBN: err = %v", err)
	}
	if _, _, err := r.RefreshBook(ctx, "00000000-0000-4000-8000-000000000000"); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("missing: err = %v", err)
	}
}

func TestTimeSetting(t *testing.T) {
	store, _, r := setup(t, nil)
	if v, err := r.Time(ctx); v != DefaultTime || err != nil {
		t.Errorf("default = %q, %v", v, err)
	}
	if err := r.SetTime(ctx, "5:30"); err != nil {
		t.Fatal(err)
	}
	if v, _ := r.Time(ctx); v != "05:30" {
		t.Errorf("after set = %q", v)
	}
	if len(r.wake) != 1 {
		t.Error("SetTime did not wake the scheduler")
	}
	for _, bad := range []string{"24:00", "12:60", "1230", "12:3", "", "aa:bb"} {
		if err := r.SetTime(ctx, bad); !errors.Is(err, books.ErrInvalid) {
			t.Errorf("SetTime(%q): err = %v", bad, err)
		}
	}
	// 読めない値が入っていれば既定の時刻。
	store.SetSetting(ctx, SettingTime, "later")
	if v, err := r.Time(ctx); v != DefaultTime || err != nil {
		t.Errorf("bad stored value = %q, %v", v, err)
	}
}

func TestNextRun(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, jst)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, tc := range []struct{ now, want string }{
		{"2026-12-13 03:59", "2026-12-13 04:00"},
		{"2026-12-13 04:00", "2026-12-14 04:00"}, // ちょうどの時刻なら次の日
		{"2026-12-13 23:00", "2026-12-14 04:00"},
		{"2026-12-31 05:00", "2027-01-01 04:00"},
	} {
		if got := NextRun(at(tc.now), 4, 0, jst); !got.Equal(at(tc.want)) {
			t.Errorf("NextRun(%s) = %v, want %s", tc.now, got, tc.want)
		}
	}
	// 時刻帯の違う時計でも、設定の時刻帯で読む。
	if got := NextRun(at("2026-12-13 03:00").UTC(), 4, 0, jst); !got.Equal(at("2026-12-13 04:00")) {
		t.Errorf("UTC now: %v", got)
	}
}

func TestRunSchedule(t *testing.T) {
	// 時計は偽物。タイマーを作ると、その時間だけ時計を進めてすぐ鳴らす。
	var mu sync.Mutex
	now := time.Date(2026, 12, 13, 3, 0, 0, 0, jst)
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	store, src, r := setup(t, clock)
	r.newTimer = func(d time.Duration) (<-chan time.Time, func() bool) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
		c := make(chan time.Time, 1)
		c <- now
		return c, func() bool { return true }
	}
	// 情報待ちのまま見つからない本: 実行のたびに 1 回問い合わせる。
	c := code(t, "978400001201")
	add(t, store, books.Input{ISBN: c})

	runCtx, cancel := context.WithCancel(ctx)
	var runs []time.Time
	src.byISBN[c] = func(context.Context) (*sources.ISBNLookup, error) {
		runs = append(runs, clock())
		if len(runs) == 2 {
			cancel()
		}
		return &sources.ISBNLookup{ISBN: c, Results: []sources.Result{{Source: sources.NDL, QueryKind: "isbn", Query: c, Outcome: sources.NotFound}}}, nil
	}
	done := make(chan struct{})
	go func() { r.Run(runCtx); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("Run did not stop")
	}
	want := []time.Time{time.Date(2026, 12, 13, 4, 0, 0, 0, jst), time.Date(2026, 12, 14, 4, 0, 0, 0, jst)}
	if len(runs) != 2 || !runs[0].Equal(want[0]) || !runs[1].Equal(want[1]) {
		t.Errorf("runs at %v, want %v", runs, want)
	}
}

// 毎日の引き直しで、180 日たった送受信の記録を消す(§17.6)。
func TestRunOncePurgesSyncRecords(t *testing.T) {
	// 消した本の印の時刻はデータベースの時計で付くので、引き直しの時計を 181 日先にする。
	later := time.Now().Add(books.SyncRetention + 24*time.Hour)
	store, _, r := setup(t, func() time.Time { return later })
	b := add(t, store, books.Input{Title: "消す本"})
	if err := store.Delete(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	rep, err := r.RunOnce(ctx)
	if err != nil || rep.PurgedTombstones != 1 {
		t.Fatalf("report = %+v, %v", rep, err)
	}
	ch, err := store.Changes(ctx, books.StartCursor(1), books.DefaultChangesLimit)
	if err != nil || !ch.Reset {
		t.Fatalf("changes = %+v, %v", ch, err)
	}
}

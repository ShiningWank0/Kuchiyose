package books

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"kuchiyose/internal/sources"
)

func targetIDs(ts []RefreshTarget) []string {
	var out []string
	for _, t := range ts {
		out = append(out, string(t.Reason)+":"+t.ID)
	}
	return out
}

func TestRefreshTargets(t *testing.T) {
	s := newStore(t) // 登録の時刻は 2026-01-01 から 1 秒ずつ進む
	confirmed := func(isbn12, release string) *Book {
		b := mustAdd(t, s, Input{ISBN: code(t, isbn12)})
		got, err := s.Update(ctx, b.ID, 0, Patch{Title: ptr("本 " + isbn12), ReleaseDate: ptr(release), InfoStatus: ptr(Confirmed)})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	pending := mustAdd(t, s, Input{ISBN: code(t, "978400000601")})
	mustAdd(t, s, Input{Title: "ISBN の無い本"}) // 引けないので入れない
	future := confirmed("978400000602", "2026-03")
	recent := confirmed("978400000603", "2026-01-15")
	confirmed("978400000604", "2025-11-01") // 発売から 30 日を過ぎた
	confirmed("978400000605", "2025")       // 年だけ: 2025 年末を発売日とみなす
	thisYear := confirmed("978400000606", "2026")
	noDate := confirmed("978400000607", "")

	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	ts, err := s.RefreshTargets(ctx, now, TargetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"pending:" + pending.ID, "release:" + future.ID, "release:" + recent.ID, "release:" + thisYear.ID}
	if got := targetIDs(ts); !slices.Equal(got, want) {
		t.Errorf("targets = %v\nwant      %v", got, want)
	}

	// 表紙の無い本も対象にすると、他の対象の後に入る。
	ts, _ = s.RefreshTargets(ctx, now, TargetOptions{IncludeNoCover: true})
	if len(ts) != 7 || ts[len(ts)-1].Reason != ReasonNoCover {
		t.Errorf("with no cover: %v", targetIDs(ts))
	}
	if !slices.ContainsFunc(ts, func(x RefreshTarget) bool { return x.ID == noDate.ID }) {
		t.Errorf("book without a release date is missing: %v", targetIDs(ts))
	}

	// 試した本は、同じわけの中で後に回る。上限で切る。
	if err := s.RecordRefresh(ctx, future.ID, sources.NotFound, ""); err != nil {
		t.Fatal(err)
	}
	ts, _ = s.RefreshTargets(ctx, now, TargetOptions{Limit: 3})
	want = []string{"pending:" + pending.ID, "release:" + recent.ID, "release:" + thisYear.ID}
	if got := targetIDs(ts); !slices.Equal(got, want) {
		t.Errorf("after record, limit 3 = %v\nwant %v", got, want)
	}

	// 情報待ちのまま 90 日を過ぎた本は対象から外れ、止めたと分かる。
	later := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	ts, _ = s.RefreshTargets(ctx, later, TargetOptions{})
	if slices.ContainsFunc(ts, func(x RefreshTarget) bool { return x.ID == pending.ID }) {
		t.Errorf("expired pending book is still a target: %v", targetIDs(ts))
	}
	if !PendingExpired(pending, later) || PendingExpired(pending, now) || PendingExpired(recent, later) {
		t.Error("PendingExpired")
	}
}

func TestRefreshRecords(t *testing.T) {
	s := newStore(t)
	b := mustAdd(t, s, Input{ISBN: code(t, "978400000701")})
	if _, err := s.LastRefresh(ctx, b.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no record: err = %v", err)
	}
	long := strings.Repeat("あ", 400) // 1200 バイト
	if err := s.RecordRefresh(ctx, b.ID, sources.Failed, long); err != nil {
		t.Fatal(err)
	}
	r, err := s.LastRefresh(ctx, b.ID)
	if err != nil || r.Outcome != sources.Failed || len(r.Error) > maxErrorText || !strings.HasPrefix(long, r.Error) || r.AttemptedAt.IsZero() {
		t.Errorf("record = %+v (%d bytes), %v", r, len(r.Error), err)
	}
	if err := s.RecordRefresh(ctx, b.ID, "maybe", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad outcome: err = %v", err)
	}
	// 本を消すと記録も消える。
	s.Delete(ctx, b.ID)
	if _, err := s.LastRefresh(ctx, b.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: err = %v", err)
	}
}

func TestSeriesToSearch(t *testing.T) {
	s := newStore(t)
	add := func(series, vol string, own Ownership) {
		mustAdd(t, s, Input{Title: series + vol, Series: series, Volume: vol, Ownership: own})
	}
	add("月の船", "3", Owned)
	add("風の門", "1", Owned)
	add("外伝だけ", "外伝", Owned)  // 数字の巻が無いので探さない
	add("欲しいだけ", "1", Wanted) // 持っていないので探さない

	got, err := s.SeriesToSearch(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Key != "月の船" || got[0].OwnedMax != 3 || got[1].Key != "風の門" {
		t.Fatalf("series = %+v", got)
	}
	// 探したシリーズは後に回る。
	if err := s.RecordSeriesSearch(ctx, "月の船", sources.NotFound, ""); err != nil {
		t.Fatal(err)
	}
	got, _ = s.SeriesToSearch(ctx, 1)
	if len(got) != 1 || got[0].Key != "風の門" {
		t.Errorf("limit 1 after search = %+v", got)
	}
	if err := s.RecordSeriesSearch(ctx, "", sources.Found, ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty key: err = %v", err)
	}
}

func TestAddNewRelease(t *testing.T) {
	s := newStore(t)
	mustAdd(t, s, Input{Title: "月の船 3", Series: "月の船", Volume: "3"})
	owned := mustAdd(t, s, Input{ISBN: code(t, "978400000801")})

	ok, err := s.AddNewRelease(ctx, NewRelease{Title: "月の船 4", Series: "月の船", Volume: "4", ReleaseDate: "2027-01-15"})
	if err != nil || !ok {
		t.Fatalf("add: %v, %v", ok, err)
	}
	for name, nr := range map[string]NewRelease{
		"same series and volume":        {Series: "月の船（新装版）", Volume: "第４巻"},
		"same volume, ISBN found later": {Series: "月の船", Volume: "4", ISBN: code(t, "978400000802")},
		"owned volume":                  {Series: "月の船", Volume: "3"},
		"registered ISBN":               {ISBN: owned.ISBN, Series: "別", Volume: "1"},
		"ISBN already in the list":      {ISBN: code(t, "978400000802"), Series: "月の船", Volume: "4"},
	} {
		if ok, err := s.AddNewRelease(ctx, nr); ok || err != nil {
			t.Errorf("%s: added = %v, err = %v", name, ok, err)
		}
	}

	// ISBN だけの新刊。答えた後も、もう一度は入らない。
	isbnOnly := NewRelease{ISBN: code(t, "978400000803"), Title: "巻の分からない本"}
	if ok, err := s.AddNewRelease(ctx, isbnOnly); !ok || err != nil {
		t.Fatalf("isbn only: %v, %v", ok, err)
	}
	s.db.Exec(`UPDATE new_releases SET answer = 'declined', answered_at = '2026-01-01T00:00:00.000Z'`)
	if ok, _ := s.AddNewRelease(ctx, isbnOnly); ok {
		t.Error("answered release added again")
	}

	var n int
	s.db.QueryRow(`SELECT count(*) FROM new_releases`).Scan(&n)
	if n != 2 {
		t.Errorf("rows = %d, want 2", n)
	}
	// 抜けた巻(§12)は新刊の一覧の巻まで数える。
	sr, _ := s.SeriesByKey(ctx, "月の船")
	if sr.KnownLatest != 4 {
		t.Errorf("known latest = %d", sr.KnownLatest)
	}

	for _, nr := range []NewRelease{
		{Title: "巻も ISBN も無い"},
		{Series: "月の船", Volume: "上"},
		{ISBN: "4910000000008"},
		{Series: "月の船", Volume: "9", ReleaseDate: "2027/01"},
	} {
		if _, err := s.AddNewRelease(ctx, nr); !errors.Is(err, ErrInvalid) {
			t.Errorf("AddNewRelease(%+v): err = %v", nr, err)
		}
	}
}

func TestSettings(t *testing.T) {
	s := newStore(t)
	if v, ok, err := s.Setting(ctx, "k"); v != "" || ok || err != nil {
		t.Fatalf("missing: %q %v %v", v, ok, err)
	}
	s.SetSetting(ctx, "k", "1")
	s.SetSetting(ctx, "k", "2")
	if v, ok, err := s.Setting(ctx, "k"); v != "2" || !ok || err != nil {
		t.Errorf("setting = %q %v %v", v, ok, err)
	}
	if err := s.SetSetting(ctx, "", "x"); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty key: err = %v", err)
	}
}

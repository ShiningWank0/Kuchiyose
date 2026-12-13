package books

import (
	"slices"
	"testing"

	"kuchiyose/internal/normalize"
)

func titles(bs []*Book) []string {
	var out []string
	for _, b := range bs {
		out = append(out, b.Title)
	}
	return out
}

func TestList(t *testing.T) {
	s := newStore(t)
	cA := code(t, "978400000101")
	mustAdd(t, s, Input{Title: "アオい海", TitleReading: "アオイウミ", Authors: []Author{{Name: "Ｓｕｚｕｋｉ"}},
		Series: "海の本", Volume: "1", ReleaseDate: "2020-05", Location: "寝室の本棚", Tags: []string{"小説"}, ISBN: cA})
	mustAdd(t, s, Input{Title: "いちょう並木", TitleReading: "いちょうなみき", Authors: []Author{{Name: "Abe"}},
		ReleaseDate: "2024", IsRead: true, FormatEbook: true, Tags: []string{"小説", "エッセイ"}})
	mustAdd(t, s, Input{Title: "ウサギの家", Authors: []Author{{Name: "Chiba"}}, Ownership: Wanted,
		ReleaseDate: "2027-01-15"})
	mustAdd(t, s, Input{Title: "えのぐ箱", TitleReading: "エノグバコ", Ownership: Released,
		FormatPaper: true, FormatEbook: true, Location: "物置"})

	for _, tc := range []struct {
		name string
		q    Query
		want []string
	}{
		{"all, title reading order", Query{}, []string{"アオい海", "いちょう並木", "ウサギの家", "えのぐ箱"}},
		{"desc", Query{Desc: true}, []string{"えのぐ箱", "ウサギの家", "いちょう並木", "アオい海"}},
		{"title, kana folded", Query{Text: "あおい"}, []string{"アオい海"}},
		{"title, half-width kana", Query{Text: "ｳｻｷﾞ"}, []string{"ウサギの家"}},
		{"reading", Query{Text: "なみき"}, []string{"いちょう並木"}},
		{"author, full-width", Query{Text: "suzuki"}, []string{"アオい海"}},
		{"author, upper case", Query{Text: "ABE"}, []string{"いちょう並木"}},
		{"series", Query{Text: "海の本"}, []string{"アオい海"}},
		{"isbn with hyphens", Query{Text: cA[:3] + "-" + cA[3:4] + "-" + cA[4:]}, []string{"アオい海"}},
		{"isbn part", Query{Text: cA[5:]}, []string{"アオい海"}},
		{"location", Query{Text: "物置"}, []string{"えのぐ箱"}},
		{"like wildcards are literal", Query{Text: "%"}, nil},
		{"ownership", Query{Ownership: Owned}, []string{"アオい海", "いちょう並木"}},
		{"released", Query{Ownership: Released}, []string{"えのぐ箱"}},
		{"ebook", Query{Format: FormatEbook}, []string{"いちょう並木", "えのぐ箱"}},
		{"paper", Query{Format: FormatPaper}, []string{"アオい海", "ウサギの家", "えのぐ箱"}},
		{"unread", Query{Read: ptr(false)}, []string{"アオい海", "ウサギの家", "えのぐ箱"}},
		{"read", Query{Read: ptr(true)}, []string{"いちょう並木"}},
		{"one tag", Query{Tags: []string{"小説"}}, []string{"アオい海", "いちょう並木"}},
		{"two tags", Query{Tags: []string{"小説", "エッセイ"}}, []string{"いちょう並木"}},
		{"text and filter", Query{Text: "い", Ownership: Owned, Read: ptr(false)}, []string{"アオい海"}},
		{"author sort", Query{Sort: SortAuthor}, []string{"いちょう並木", "ウサギの家", "アオい海", "えのぐ箱"}},
		{"created sort", Query{Sort: SortCreated, Desc: true}, []string{"えのぐ箱", "ウサギの家", "いちょう並木", "アオい海"}},
		{"release sort", Query{Sort: SortReleased}, []string{"アオい海", "いちょう並木", "ウサギの家", "えのぐ箱"}},
		{"release sort desc, unknown last", Query{Sort: SortReleased, Desc: true}, []string{"ウサギの家", "いちょう並木", "アオい海", "えのぐ箱"}},
	} {
		p, err := s.List(ctx, tc.q)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if got := titles(p.Books); !slices.Equal(got, tc.want) || p.Total != len(tc.want) {
			t.Errorf("%s: got %v (total %d), want %v", tc.name, got, p.Total, tc.want)
		}
	}

	for _, q := range []Query{{Sort: "x"}, {Format: "x"}, {Ownership: "x"}} {
		if _, err := s.List(ctx, q); err == nil {
			t.Errorf("List(%+v): no error", q)
		}
	}
}

func TestListPaging(t *testing.T) {
	s := newStore(t)
	for i := range MaxLimit + 5 {
		mustAdd(t, s, Input{Title: "本", Volume: string(rune('0' + i%10))})
	}
	p, err := s.List(ctx, Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Books) != DefaultLimit || p.Total != MaxLimit+5 {
		t.Errorf("default: %d books, total %d", len(p.Books), p.Total)
	}
	p, _ = s.List(ctx, Query{Limit: 10000})
	if len(p.Books) != MaxLimit {
		t.Errorf("limit is not capped: %d", len(p.Books))
	}
	// 同じタイトルでも、ページをまたいで重ならない。
	seen := map[string]bool{}
	for off := 0; off < p.Total; off += 30 {
		pg, err := s.List(ctx, Query{Limit: 30, Offset: off})
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range pg.Books {
			if seen[b.ID] {
				t.Fatalf("book %s appears twice", b.ID)
			}
			seen[b.ID] = true
		}
	}
	if len(seen) != p.Total {
		t.Errorf("paged %d books, want %d", len(seen), p.Total)
	}
}

func addRelease(t *testing.T, s *Store, key, series, volume string) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO new_releases (dedupe_key, series, volume, found_at) VALUES (?, ?, ?, ?)`,
		key, series, volume, s.stamp()); err != nil {
		t.Fatal(err)
	}
}

func TestSeries(t *testing.T) {
	s := newStore(t)
	add := func(vol string, own Ownership, series string) {
		mustAdd(t, s, Input{Title: "月の船 " + vol, Series: series, Volume: vol, Ownership: own})
	}
	add("1", Owned, "月の船")
	add("２", Owned, "月の船（新装版）") // 整えると同じシリーズ
	add("第4巻", Owned, "月の船")
	add("外伝", Owned, "月の船")
	add("3", Wanted, "月の船")   // 買う予定は持っていない
	add("5", Released, "月の船") // 手放した本も持っていない
	mustAdd(t, s, Input{Title: "別のシリーズ", Series: "風の門", Volume: "2"})
	mustAdd(t, s, Input{Title: "シリーズ無し"})

	sr, err := s.SeriesByKey(ctx, "月の船")
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(sr.Books); !slices.Equal(got, []string{"月の船 1", "月の船 ２", "月の船 第4巻", "月の船 外伝"}) {
		t.Errorf("books = %v", got)
	}
	if sr.OwnedMax != 4 || sr.KnownLatest != 0 || !slices.Equal(sr.Missing, []int{3}) {
		t.Errorf("owned max %d, known %d, missing %v", sr.OwnedMax, sr.KnownLatest, sr.Missing)
	}

	// 新刊の一覧で 7 巻を知っていれば、7 巻までの抜けを出す。
	addRelease(t, s, "series:月の船:7", "月の船", "7")
	addRelease(t, s, "series:月の船:6", "月の船 新装版", "6")
	addRelease(t, s, "series:月の船:sp", "月の船", "特別編") // 数字でない巻は入れない
	sr, _ = s.SeriesByKey(ctx, "月の船")
	if sr.KnownLatest != 7 || !slices.Equal(sr.Missing, []int{3, 5, 6, 7}) {
		t.Errorf("with releases: known %d, missing %v", sr.KnownLatest, sr.Missing)
	}

	all, err := s.AllSeries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("series = %+v", all)
	}
	byKey := map[string]SeriesSummary{}
	for _, x := range all {
		byKey[x.Key] = x
	}
	m := byKey["月の船"]
	if m.Owned != 4 || m.OwnedMax != 4 || m.KnownLatest != 7 || !slices.Equal(m.Missing, []int{3, 5, 6, 7}) {
		t.Errorf("summary = %+v", m)
	}
	w := byKey["風の門"]
	if w.Owned != 1 || !slices.Equal(w.Missing, []int{1}) {
		t.Errorf("summary = %+v", w)
	}

	if _, err := s.SeriesByKey(ctx, "無いシリーズ"); err != ErrNotFound {
		t.Errorf("missing series: err = %v", err)
	}
}

func TestSeriesLimits(t *testing.T) {
	s := newStore(t)
	add := func(series, vol string) {
		mustAdd(t, s, Input{Title: series + " " + vol, Series: series, Volume: vol})
	}
	// 上限(MaxVolumeNumber)を超える巻は数字でない巻として並べ、抜けの計算に入れない。
	add("誤りの巻", "1")
	add("誤りの巻", "100000")
	addRelease(t, s, "series:誤りの巻:big", "誤りの巻", "100000")
	sr, err := s.SeriesByKey(ctx, "誤りの巻")
	if err != nil {
		t.Fatal(err)
	}
	if len(sr.Books) != 2 || sr.Books[1].VolumeNumber != nil {
		t.Errorf("books = %v", titles(sr.Books))
	}
	if sr.OwnedMax != 1 || sr.KnownLatest != 0 || len(sr.Missing) != 0 || sr.MissingMore != 0 {
		t.Errorf("owned max %d, known %d, missing %d + %d", sr.OwnedMax, sr.KnownLatest, len(sr.Missing), sr.MissingMore)
	}

	// 上限ちょうどの巻でも、並びは MaxMissing 個で止まり、残りは数だけ返す。
	add("長いシリーズ", "1")
	add("長いシリーズ", "9999")
	add("長いシリーズ2", "2")
	addRelease(t, s, "series:長いシリーズ2:9999", "長いシリーズ2", "9999")
	sr, _ = s.SeriesByKey(ctx, normalize.SeriesKey("長いシリーズ"))
	if len(sr.Missing) != MaxMissing || sr.Missing[0] != 2 || sr.Missing[MaxMissing-1] != MaxMissing+1 ||
		sr.MissingMore != 9997-MaxMissing {
		t.Errorf("missing %d (first %d), more %d", len(sr.Missing), sr.Missing[0], sr.MissingMore)
	}
	all, err := s.AllSeries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, x := range all {
		if len(x.Missing) > MaxMissing {
			t.Errorf("%s: %d missing volumes listed", x.Key, len(x.Missing))
		}
		if x.Key == normalize.SeriesKey("長いシリーズ2") {
			found = true
			if x.KnownLatest != 9999 || len(x.Missing) != MaxMissing || x.Missing[0] != 1 || x.MissingMore != 9998-MaxMissing {
				t.Errorf("summary = known %d, missing %d, more %d", x.KnownLatest, len(x.Missing), x.MissingMore)
			}
		}
	}
	if !found {
		t.Error("series with a known volume 9999 is not listed")
	}
}

func TestEditions(t *testing.T) {
	s := newStore(t)
	base := mustAdd(t, s, Input{Title: "砂の城 3", Series: "砂の城", Volume: "3", ISBN: code(t, "978400000201"),
		TitleReading: "スナノシロ", Authors: []Author{{Name: "田中 一"}}})

	// (a) 整えたシリーズ名と巻が同じ。
	deluxe := mustAdd(t, s, Input{Title: "砂の城 新装版 3", Series: "砂の城 新装版", Volume: "第３巻",
		EditionName: "新装版", ISBN: code(t, "978400000202")})
	// 巻が違う。
	mustAdd(t, s, Input{Title: "砂の城 4", Series: "砂の城", Volume: "4", ISBN: code(t, "978400000203"),
		TitleReading: "スナノシロ", Authors: []Author{{Name: "田中 一"}}})
	// (b) 読み(ひらがな)と最初の著者(空白なし)が同じ、シリーズ・巻は空(別のレーベルの版)。
	bunko := mustAdd(t, s, Input{Title: "砂の城", TitleReading: "すなのしろ", Authors: []Author{{Name: "田中一"}, {Name: "x"}},
		EditionName: "文庫版", ISBN: code(t, "978400000204")})
	// 読みは同じだが著者が違う。
	mustAdd(t, s, Input{Title: "砂の城(別の人)", TitleReading: "スナノシロ", Authors: []Author{{Name: "別の人"}},
		ISBN: code(t, "978400000205")})
	// 同じ ISBN(2 冊目)は別の版ではない。
	mustAdd(t, s, Input{ISBN: base.ISBN})
	// 「別の本として扱う」の印。
	marked := mustAdd(t, s, Input{Title: "砂の城 3 特装版", Series: "砂の城", Volume: "3", ISBN: code(t, "978400000206")})
	if _, err := s.Update(ctx, marked.ID, 0, Patch{DistinctEdition: ptr(true)}); err != nil {
		t.Fatal(err)
	}

	eds, err := s.Editions(ctx, base.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(eds); !slices.Equal(got, []string{deluxe.Title, bunko.Title}) {
		t.Errorf("editions = %v", got)
	}

	// 印の付いた本からは、何も比べない。
	if eds, _ := s.Editions(ctx, marked.ID); len(eds) != 0 {
		t.Errorf("editions of a marked book = %v", titles(eds))
	}

	// シリーズと巻が空の本は (a) で比べない。
	a1 := mustAdd(t, s, Input{Title: "題名だけ", ISBN: code(t, "978400000207")})
	mustAdd(t, s, Input{Title: "題名だけ", ISBN: code(t, "978400000208")})
	if eds, _ := s.Editions(ctx, a1.ID); len(eds) != 0 {
		t.Errorf("editions without series = %v", titles(eds))
	}
}

func TestCheck(t *testing.T) {
	s := newStore(t)
	paper := code(t, "978400000301")
	ebook := code(t, "978400000302")
	released := code(t, "978400000303")
	wanted := code(t, "978400000304")
	deluxe := code(t, "978400000305")
	unknown := code(t, "978400000306")
	both := code(t, "978400000307")

	mustAdd(t, s, Input{ISBN: paper, Title: "紙の本", Series: "雲の道", Volume: "1"})
	mustAdd(t, s, Input{ISBN: ebook, Title: "デンシの本", FormatEbook: true})
	mustAdd(t, s, Input{ISBN: released, Title: "手放した本", Series: "雲の道", Volume: "2", Ownership: Released})
	mustAdd(t, s, Input{ISBN: wanted, Title: "買う予定の本", Series: "雲の道", Volume: "3", Ownership: Wanted})
	mustAdd(t, s, Input{ISBN: both, Title: "両方の本", FormatPaper: true, FormatEbook: true})
	// 2 巻の別の版を持っている(手放した 2 巻より優先する)。
	mustAdd(t, s, Input{ISBN: deluxe, Title: "雲の道 2 愛蔵版", Series: "雲の道 愛蔵版", Volume: "2", EditionName: "愛蔵版"})

	for _, tc := range []struct {
		name  string
		p     Probe
		want  Status
		names []string
	}{
		{"paper", Probe{ISBN: paper}, StatusOwnedPaper, nil},
		{"isbn with hyphens", Probe{ISBN: paper[:3] + "-" + paper[3:]}, StatusOwnedPaper, nil},
		{"paper and ebook", Probe{ISBN: both}, StatusOwnedPaper, nil},
		{"ebook", Probe{ISBN: ebook}, StatusOwnedEbook, nil},
		{"other edition beats released", Probe{ISBN: released}, StatusOtherEdition, []string{"愛蔵版"}},
		{"wanted is not shown", Probe{ISBN: wanted}, StatusNotOwned, nil},
		{"unknown", Probe{ISBN: unknown}, StatusNotOwned, nil},
		{"unknown isbn, info from source", Probe{ISBN: unknown, Series: "雲の道", Volume: "1"}, StatusOtherEdition, nil},
		{"by title", Probe{Title: "でんしの本"}, StatusOwnedEbook, nil},
		{"by title, not owned", Probe{Title: "無い本"}, StatusNotOwned, nil},
	} {
		r, err := s.Check(ctx, tc.p)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if r.Status != tc.want || !slices.Equal(r.EditionNames, tc.names) {
			t.Errorf("%s: status %q, names %v; want %q, %v", tc.name, r.Status, r.EditionNames, tc.want, tc.names)
		}
		if (r.Status == StatusNotOwned) != (len(r.Books) == 0) {
			t.Errorf("%s: books = %v", tc.name, titles(r.Books))
		}
	}

	// 別の版が無ければ、手放した本は「前に持っていました」。
	gone := code(t, "978400000308")
	mustAdd(t, s, Input{ISBN: gone, Title: "売った本", Ownership: Released})
	if r, _ := s.Check(ctx, Probe{ISBN: gone}); r.Status != StatusPreviouslyOwned {
		t.Errorf("released: %q", r.Status)
	}

	// 別の版が「別の本として扱う」なら、手放した本の結果になる。
	p, _ := s.List(ctx, Query{Text: "愛蔵版"})
	if _, err := s.Update(ctx, p.Books[0].ID, 0, Patch{DistinctEdition: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Check(ctx, Probe{ISBN: released}); r.Status != StatusPreviouslyOwned {
		t.Errorf("after marking distinct: %q", r.Status)
	}

	for _, p := range []Probe{{}, {ISBN: "4910000000008"}, {ISBN: "9784000000001"}} {
		if _, err := s.Check(ctx, p); err == nil {
			t.Errorf("Check(%+v): no error", p)
		}
	}
}

func TestCountByOwnership(t *testing.T) {
	s := newStore(t)
	got, err := s.CountByOwnership(t.Context())
	if err != nil || got[Owned] != 0 || got[Wanted] != 0 || got[Released] != 0 {
		t.Fatalf("empty: %v %v", got, err)
	}
	mustAdd(t, s, Input{Title: "一"})
	mustAdd(t, s, Input{Title: "二"})
	mustAdd(t, s, Input{Title: "三", Ownership: Wanted})
	got, err = s.CountByOwnership(t.Context())
	if err != nil || got[Owned] != 2 || got[Wanted] != 1 || got[Released] != 0 {
		t.Fatalf("got %v %v", got, err)
	}
}

// KnownLatestBySeries は、持っている本のあるシリーズだけを、AllSeries の KnownLatest と同じ値で返す。
func TestKnownLatestBySeries(t *testing.T) {
	s := newStore(t)
	if got, err := s.KnownLatestBySeries(ctx); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty = %v, %v", got, err)
	}
	mustAdd(t, s, Input{Title: "月の船 1", Series: "月の船", Volume: "1"})
	mustAdd(t, s, Input{Title: "風の門 2", Series: "風の門", Volume: "2"})
	mustAdd(t, s, Input{Title: "手放した 1", Series: "手放したシリーズ", Volume: "1", Ownership: Released})
	mustAdd(t, s, Input{Title: "買う 1", Series: "買う予定のシリーズ", Volume: "1", Ownership: Wanted})
	addRelease(t, s, "series:月の船:7", "月の船", "7")
	addRelease(t, s, "series:月の船:6", "月の船（新装版）", "6")  // 整えると同じシリーズ。大きいほう
	addRelease(t, s, "series:月の船:sp", "月の船", "特別編")    // 数字でない巻は入れない
	addRelease(t, s, "series:手放した:3", "手放したシリーズ", "3") // 持っている本が無いシリーズは入れない
	addRelease(t, s, "series:買う:2", "買う予定のシリーズ", "2")
	addRelease(t, s, "series:知らない:5", "知らないシリーズ", "5")

	got, err := s.KnownLatestBySeries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := []SeriesLatest{{Key: "月の船", KnownLatest: 7}}; !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	// Web のシリーズの一覧と同じ値。
	all, err := s.AllSeries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]int{}
	for _, l := range got {
		known[l.Key] = l.KnownLatest
	}
	for _, x := range all {
		if known[x.Key] != x.KnownLatest {
			t.Errorf("%s: api %d, web %d", x.Key, known[x.Key], x.KnownLatest)
		}
	}
}

package books

import (
	"errors"
	"slices"
	"testing"

	"kuchiyose/internal/sources"
)

func TestApplyFetched(t *testing.T) {
	s := newStore(t)
	c := code(t, "978400000401")
	b := mustAdd(t, s, Input{ISBN: c})
	if b.InfoStatus != Pending {
		t.Fatalf("info status = %q", b.InfoStatus)
	}

	rec := sources.Merge(
		&sources.Record{Source: sources.NDL, ISBN: c, Title: "ぼっち・ざ・ろっく!", TitleReading: "ボッチ ザ ロック",
			Series: "ぼっち・ざ・ろっく!", Volume: "1", Language: "ja",
			Authors: []sources.Author{{Name: "はまじあき", Role: "著"}}},
		&sources.Record{Source: sources.OpenBD, ISBN: c, Publisher: "芳文社", ReleaseDate: "2019-02-27"},
	)
	got, err := s.ApplyFetched(ctx, b.ID, rec)
	if err != nil {
		t.Fatal(err)
	}
	if got.InfoStatus != Confirmed || got.Title != "ぼっち・ざ・ろっく!" || got.Publisher != "芳文社" ||
		got.SeriesKey == "" || got.VolumeNumber == nil || *got.VolumeNumber != 1 || got.TitleReadingNorm != "ぼっち ざ ろっく" {
		t.Errorf("after apply: %+v", got)
	}
	if !slices.Equal(got.Authors, []Author{{Name: "はまじあき", Role: "著"}}) {
		t.Errorf("authors = %v", got.Authors)
	}
	// 引き直しでは版を増やさない(変更番号は増える)。
	if got.Version != b.Version || got.ChangeSeq <= b.ChangeSeq {
		t.Errorf("version %d -> %d, change_seq %d -> %d", b.Version, got.Version, b.ChangeSeq, got.ChangeSeq)
	}
	frs, err := s.FieldRecords(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	src := map[string]string{}
	for _, fr := range frs {
		if fr.Manual || fr.FetchedAt.IsZero() {
			t.Errorf("field record = %+v", fr)
		}
		src[fr.Field] = fr.Source
	}
	want := map[string]string{
		"title": "ndl", "title_reading": "ndl", "series": "ndl", "volume": "ndl", "language": "ndl", "authors": "ndl",
		"publisher": "openbd", "release_date": "openbd",
	}
	if len(src) != len(want) {
		t.Errorf("field sources = %v", src)
	}
	for f, w := range want {
		if src[f] != w {
			t.Errorf("source of %s = %q, want %q", f, src[f], w)
		}
	}

	// 手で直した項目は書き換えない。空の項目は消さない。
	if _, err := s.Update(ctx, b.ID, 0, Patch{Title: ptr("手で直した題")}); err != nil {
		t.Fatal(err)
	}
	got, err = s.ApplyFetched(ctx, b.ID, &sources.Record{Source: sources.NDL, ISBN: c,
		Title: "情報源の題", Publisher: "別の出版社"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "手で直した題" || got.Publisher != "別の出版社" || got.TitleReading != "ボッチ ザ ロック" || len(got.Authors) != 1 {
		t.Errorf("after second apply: %+v", got)
	}
	frs, _ = s.FieldRecords(ctx, b.ID)
	for _, fr := range frs {
		if fr.Field == "title" && (!fr.Manual || fr.Source != "ndl") {
			t.Errorf("title record = %+v (manual mark must stay, last fetch source kept)", fr)
		}
		if fr.Field == "publisher" && fr.Source != "ndl" {
			t.Errorf("publisher record = %+v", fr)
		}
	}

	// ISBN の違う結果は書かない。
	if _, err := s.ApplyFetched(ctx, b.ID, &sources.Record{Source: sources.NDL, ISBN: code(t, "978400000402"), Title: "x"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("other ISBN: err = %v", err)
	}
	if _, err := s.ApplyFetched(ctx, "00000000-0000-4000-8000-000000000000", rec); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing book: err = %v", err)
	}
	if _, err := s.ApplyFetched(ctx, b.ID, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("nil record: err = %v", err)
	}

	// タイトルの無い結果では「情報待ち」のまま。
	p := mustAdd(t, s, Input{ISBN: code(t, "978400000403")})
	got, err = s.ApplyFetched(ctx, p.ID, &sources.Record{Source: sources.OpenBD, Publisher: "出版社だけ"})
	if err != nil || got.InfoStatus != Pending || got.Publisher != "出版社だけ" {
		t.Errorf("no title: %+v, %v", got, err)
	}
}

func TestSourceResults(t *testing.T) {
	s := newStore(t)
	c := code(t, "978400000501")
	if _, err := s.SourceResult(ctx, sources.NDL, "isbn", c); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty: err = %v", err)
	}
	found := sources.Result{Source: sources.NDL, QueryKind: "isbn", Query: c, Outcome: sources.Found,
		Payload: []byte("<xml/>"), ContentType: "application/xml"}
	if err := s.SaveSourceResult(ctx, found); err != nil {
		t.Fatal(err)
	}
	r, err := s.SourceResult(ctx, sources.NDL, "isbn", c)
	if err != nil || r.Outcome != sources.Found || string(r.Payload) != "<xml/>" || r.ContentType != "application/xml" || r.FetchedAt.IsZero() {
		t.Errorf("found: %+v, %v", r, err)
	}

	// 同じ問い合わせは置き換える。見つからなかったときは中身を書かない。
	nf := sources.Result{Source: sources.NDL, QueryKind: "isbn", Query: c, Outcome: sources.NotFound, Payload: []byte("ignored")}
	if err := s.SaveSourceResult(ctx, nf); err != nil {
		t.Fatal(err)
	}
	r, _ = s.SourceResult(ctx, sources.NDL, "isbn", c)
	if r.Outcome != sources.NotFound || r.Payload != nil || r.ContentType != "" {
		t.Errorf("replaced: %+v", r)
	}
	var n int
	s.db.QueryRow(`SELECT count(*) FROM source_results`).Scan(&n)
	if n != 1 {
		t.Errorf("rows = %d", n)
	}

	for _, bad := range []sources.Result{
		{Source: "", QueryKind: "isbn", Query: c, Outcome: sources.Found},
		{Source: sources.NDL, QueryKind: "x", Query: c, Outcome: sources.Found},
		{Source: sources.NDL, QueryKind: "isbn", Query: c, Outcome: "maybe"},
	} {
		if err := s.SaveSourceResult(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("SaveSourceResult(%+v): err = %v", bad, err)
		}
	}
}

func TestAddFromSource(t *testing.T) {
	s := newStore(t)
	// ISBN の無い本(電子書籍など)。書誌は情報源から書き、手で直した印は付けない。
	rec := &sources.Record{Source: sources.NDL, Title: "見本の本", Series: "見本", Volume: "2", Publisher: "見本社",
		ReleaseDate: "2026-12", Authors: []sources.Author{{Name: "山田花子", Role: "著"}}}
	res, err := s.AddFromSource(ctx, Input{Title: "使わない", Ownership: Owned, FormatEbook: true}, rec)
	if err != nil {
		t.Fatal(err)
	}
	b := res.Book
	if b.Title != "見本の本" || b.Series != "見本" || b.Volume != "2" || b.ISBN != "" || b.InfoStatus != Confirmed ||
		b.Ownership != Owned || b.FormatPaper || !b.FormatEbook || len(b.Authors) != 1 {
		t.Errorf("book = %+v", b)
	}
	if m, _ := s.ManualFields(ctx, b.ID); len(m) != 0 {
		t.Errorf("manual fields = %v", m)
	}
	frs, err := s.FieldRecords(ctx, b.ID)
	if err != nil || len(frs) == 0 || frs[0].Source != sources.NDL {
		t.Errorf("field records = %+v, %v", frs, err)
	}

	// ISBN のある本は、買う予定の本を「持っている」で入れると移す。
	code := code(t, "978400000951")
	w, err := s.AddFromSource(ctx, Input{Ownership: Wanted}, &sources.Record{Source: sources.NDL, ISBN: code, Title: "買う予定"})
	if err != nil || w.Book.Ownership != Wanted || w.Book.ISBN != code || w.Book.InfoStatus != Confirmed {
		t.Fatalf("wanted = %+v, %v", w, err)
	}
	m, err := s.AddFromSource(ctx, Input{Ownership: Owned}, &sources.Record{Source: sources.NDL, ISBN: code, Title: "別の題"})
	if err != nil || !m.MovedFromWanted || m.Book.ID != w.Book.ID || m.Book.Title != "買う予定" {
		t.Errorf("moved = %+v, %v", m, err)
	}

	if _, err := s.AddFromSource(ctx, Input{}, &sources.Record{Source: sources.NDL}); !errors.Is(err, ErrInvalid) {
		t.Errorf("no title: %v", err)
	}
}

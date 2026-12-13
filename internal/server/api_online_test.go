package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"kuchiyose/internal/books"
)

func (f *fixture) postJSON(target, body string) *httptest.ResponseRecorder {
	return f.do(req{method: http.MethodPost, target: target, body: body, headers: jsonHeader})
}

func wantStatus(t *testing.T, w *httptest.ResponseRecorder, code int) string {
	t.Helper()
	if w.Code != code {
		t.Fatalf("status = %d, want %d: %s", w.Code, code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content type = %q", ct)
	}
	return w.Body.String()
}

func TestAPICheck(t *testing.T) {
	f, fs := newScanFixture(t)
	owned, missing := isbn13("978400000101"), isbn13("978400000102")
	fs.setTitle(owned, "持っている本")
	fs.setTitle(missing, "持っていない本")
	b := f.add(t, books.Input{ISBN: owned, Title: "持っている本"})

	got := decodeAs[apiCheckResponse](t, wantStatus(t, f.do(req{target: "/api/check?isbn=" + owned}), http.StatusOK))
	c := got.Check
	if got.ISBN != owned || got.Record == nil || got.Record.Title != "持っている本" || len(got.Notes) == 0 ||
		c.Status != books.StatusOwnedPaper || c.Label != "所持しています（紙）" || c.BooksTotal != 1 ||
		len(c.Books) != 1 || c.Books[0].ID != b.ID || c.EditionNames == nil {
		t.Fatalf("owned = %+v", got)
	}

	body := wantStatus(t, f.do(req{target: "/api/check?isbn=" + missing}), http.StatusOK)
	got = decodeAs[apiCheckResponse](t, body)
	if got.Check.Status != books.StatusNotOwned || got.Record == nil || !strings.Contains(body, `"books":[]`) {
		t.Fatalf("missing = %s", body)
	}

	// 手放した本は「以前に所持」。
	if _, err := f.srv.books.Update(context.Background(), b.ID, 0, books.Patch{Ownership: ptrTo(books.Released)}); err != nil {
		t.Fatal(err)
	}
	got = decodeAs[apiCheckResponse](t, wantStatus(t, f.do(req{target: "/api/check?isbn=" + owned}), http.StatusOK))
	if got.Check.Status != books.StatusPreviouslyOwned {
		t.Fatalf("released = %+v", got.Check)
	}

	// 本の ISBN でないものは 400 と、わけの符号。
	for raw, code := range map[string]string{
		isbn13("491000000000"): "magazine",
		"9784000000010":        "checksum",
		"12345":                "format",
		"":                     "format",
	} {
		body := wantStatus(t, f.do(req{target: "/api/check?isbn=" + raw}), http.StatusBadRequest)
		if !strings.Contains(body, `"code":"`+code+`"`) {
			t.Errorf("%q: %s", raw, body)
		}
	}
}

func TestAPIBook(t *testing.T) {
	f := newFixture(t, origin)
	b := f.add(t, books.Input{ISBN: isbn13("978400000201"), Title: "本の題", Series: "シリーズ", Volume: "1",
		Publisher: "見本社", ReleaseDate: "2026-12", Authors: []books.Author{{Name: "山田花子", Role: "著"}},
		Location: "棚 1", Memo: "メモ", Tags: []string{"漫画"}})
	body := wantStatus(t, f.do(req{target: "/api/books/" + b.ID}), http.StatusOK)
	got := decodeAs[apiBookResponse](t, body)
	g := got.Book
	if g.ID != b.ID || g.Title != "本の題" || g.Publisher != "見本社" || g.ReleaseDate != "2026-12" ||
		len(g.Authors) != 1 || g.Authors[0].Name != "山田花子" || g.Authors[0].Role != "著" || g.Location != "棚 1" ||
		g.Memo != "メモ" || len(g.Tags) != 1 || g.Version != b.Version || g.CoverURL != "" || len(g.ManualFields) == 0 ||
		g.CreatedAt.IsZero() {
		t.Fatalf("book = %+v", g)
	}
	if !strings.Contains(body, `"editions":[]`) {
		t.Errorf("editions must be []: %s", body)
	}
	// 別の版。
	ed := f.add(t, books.Input{Title: "本の題 新装版", Series: "シリーズ", Volume: "1", EditionName: "新装版"})
	got = decodeAs[apiBookResponse](t, wantStatus(t, f.do(req{target: "/api/books/" + b.ID}), http.StatusOK))
	if len(got.Editions) != 1 || got.Editions[0].ID != ed.ID || got.Editions[0].EditionName != "新装版" {
		t.Fatalf("editions = %+v", got.Editions)
	}
	wantStatus(t, f.do(req{target: "/api/books/00000000-0000-4000-8000-000000000000"}), http.StatusNotFound)
	wantStatus(t, f.do(req{target: "/api/books/x"}), http.StatusNotFound)
}

func TestAPISearchAndAdd(t *testing.T) {
	f, fs := newScanFixture(t)
	wantStatus(t, f.do(req{target: "/api/search"}), http.StatusBadRequest)
	wantStatus(t, f.do(req{target: "/api/search?q=" + strings.Repeat("あ", maxTitleQuery+1)}), http.StatusBadRequest)

	got := decodeAs[apiSearchResponse](t, wantStatus(t, f.do(req{target: "/api/search?q=Example"}), http.StatusOK))
	if len(got.Results) != 2 || got.Results[0].Index != 0 || got.Results[0].Title != "An Example Book" ||
		got.Results[0].ISBN != isbn13("978000000001") || got.Results[0].Authors[0].Name != "Alice Example" ||
		got.Results[0].Check != nil || got.Results[1].ISBN != "" {
		t.Fatalf("search = %+v", got)
	}
	if body := wantStatus(t, f.do(req{target: "/api/search?q=Nothing"}), http.StatusOK); !strings.Contains(body, `"results":[]`) ||
		!strings.Contains(body, "見つかりませんでした") {
		t.Errorf("nothing = %s", body)
	}

	// 既定は買う予定・紙。もう一度は問い合わせない。
	n := fs.count()
	added := decodeAs[apiAddResponse](t, wantStatus(t, f.postJSON("/api/search/add", `{"q":"Example","index":0}`), http.StatusCreated))
	if added.Book.Ownership != books.Wanted || !added.Book.FormatPaper || added.Book.Title != "An Example Book" || added.MovedFromWanted {
		t.Fatalf("added = %+v", added)
	}
	if fs.count() != n {
		t.Errorf("queried on add")
	}
	// 持っている本として入れると、買う予定の本を移す。
	moved := decodeAs[apiAddResponse](t, wantStatus(t, f.postJSON("/api/search/add", `{"q":"Example","index":0,"ownership":"owned"}`), http.StatusCreated))
	if !moved.MovedFromWanted || moved.Book.ID != added.Book.ID || moved.Book.Ownership != books.Owned {
		t.Fatalf("moved = %+v", moved)
	}
	// 結果に、持っている印(本の並びは入れない)。
	got = decodeAs[apiSearchResponse](t, wantStatus(t, f.do(req{target: "/api/search?q=Example"}), http.StatusOK))
	if c := got.Results[0].Check; c == nil || c.Status != books.StatusOwnedPaper || len(c.Books) != 0 {
		t.Fatalf("check = %+v", c)
	}

	for body, code := range map[string]int{
		`{"q":"Example","index":5}`:                        http.StatusConflict, // 範囲の外
		`{"q":"探していない書名","index":0}`:                       http.StatusConflict, // 探していない
		`{"q":"Example"}`:                                  http.StatusBadRequest,
		`{"q":"Example","index":0,"ownership":"released"}`: http.StatusBadRequest,
		`{"q":"Example","index":0,"price":1}`:              http.StatusBadRequest,
		`{"q":"Example","index":0}{}`:                      http.StatusBadRequest,
		`{"q":"` + strings.Repeat("a", apiMaxBody) + `"}`:  http.StatusRequestEntityTooLarge,
	} {
		w := f.postJSON("/api/search/add", body)
		wantStatus(t, w, code)
		if code == http.StatusConflict && !strings.Contains(w.Body.String(), `"code":"search_again"`) {
			t.Errorf("%s: %s", body, w.Body.String())
		}
	}
	// フォームの形では受け付けない。
	w := f.do(req{method: http.MethodPost, target: "/api/search/add", body: "q=Example&index=0",
		headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}})
	wantStatus(t, w, http.StatusUnsupportedMediaType)
	// ほかのサイトからの POST は断る(CSRF)。
	w = f.do(req{method: http.MethodPost, target: "/api/search/add", body: `{"q":"Example","index":1}`,
		headers: map[string]string{"Content-Type": "application/json", "Sec-Fetch-Site": "cross-site"}})
	if w.Code != http.StatusForbidden {
		t.Errorf("cross-site: %d", w.Code)
	}
}

func TestAPISearchWithoutSources(t *testing.T) {
	f := newFixture(t, origin)
	wantStatus(t, f.do(req{target: "/api/search?q=Example"}), http.StatusServiceUnavailable)
}

func TestAPIReleases(t *testing.T) {
	f := newFixture(t, origin)
	ctx := context.Background()
	if body := wantStatus(t, f.do(req{target: "/api/releases"}), http.StatusOK); !strings.Contains(body, `"releases":[]`) ||
		!strings.Contains(body, `"next_offset":null`) {
		t.Fatalf("empty = %s", body)
	}
	for _, nr := range []books.NewRelease{
		{Title: "見本 8", Series: "見本", Volume: "8", ReleaseDate: "2027-01-15", ISBN: isbn13("978400000301")},
		{Title: "見本 9", Series: "見本", Volume: "9"},
		{Title: "見本 10", Series: "見本", Volume: "10"},
	} {
		if _, err := f.srv.books.AddNewRelease(ctx, nr); err != nil {
			t.Fatal(err)
		}
	}
	page := decodeAs[apiReleasesResponse](t, wantStatus(t, f.do(req{target: "/api/releases?limit=2"}), http.StatusOK))
	if page.Total != 3 || len(page.Releases) != 2 || page.NextOffset == nil || *page.NextOffset != 2 {
		t.Fatalf("page = %+v", page)
	}
	r8 := page.Releases[0]
	if r8.Title != "見本 8" || r8.ReleaseDate != "2027-01-15" || r8.Answer != books.Unanswered || r8.AnsweredAt != nil || r8.FoundAt.IsZero() {
		t.Fatalf("release = %+v", r8)
	}
	last := decodeAs[apiReleasesResponse](t, wantStatus(t, f.do(req{target: "/api/releases?limit=2&offset=2"}), http.StatusOK))
	if len(last.Releases) != 1 || last.NextOffset != nil {
		t.Fatalf("last = %+v", last)
	}
	for _, q := range []string{"limit=0", "limit=" + strconv.Itoa(books.MaxLimit+1), "limit=x", "offset=-1"} {
		wantStatus(t, f.do(req{target: "/api/releases?" + q}), http.StatusBadRequest)
	}

	id := func(r apiRelease) string { return strconv.FormatInt(r.ID, 10) }
	added := decodeAs[apiAddResponse](t, wantStatus(t, f.postJSON("/api/releases/"+id(r8)+"/add", ""), http.StatusCreated))
	if added.Book.Ownership != books.Wanted || added.Book.Title != "見本 8" || added.Book.ISBN != r8.ISBN {
		t.Fatalf("added = %+v", added)
	}
	wantStatus(t, f.postJSON("/api/releases/"+id(r8)+"/add", ""), http.StatusConflict)
	r9 := page.Releases[1]
	if body := wantStatus(t, f.postJSON("/api/releases/"+id(r9)+"/decline", ""), http.StatusOK); !strings.Contains(body, `"answer":"declined"`) {
		t.Fatalf("decline = %s", body)
	}
	wantStatus(t, f.postJSON("/api/releases/"+id(r9)+"/decline", ""), http.StatusConflict)
	// 見送った新刊も、買う予定に入れ直せる。
	wantStatus(t, f.postJSON("/api/releases/"+id(r9)+"/add", ""), http.StatusCreated)
	wantStatus(t, f.postJSON("/api/releases/999/add", ""), http.StatusNotFound)
	wantStatus(t, f.postJSON("/api/releases/x/decline", ""), http.StatusNotFound)

	ans := decodeAs[apiReleasesResponse](t, wantStatus(t, f.do(req{target: "/api/releases?answered=1"}), http.StatusOK))
	if ans.Total != 2 || ans.Releases[0].AnsweredAt == nil || ans.Releases[0].Answer != books.ReleaseAdded || ans.Releases[0].BookID == "" {
		t.Fatalf("answered = %+v", ans)
	}
}

func TestAPITags(t *testing.T) {
	f := newFixture(t, origin)
	if body := wantStatus(t, f.do(req{target: "/api/tags"}), http.StatusOK); body != "{\"tags\":[],\"total\":0}\n" {
		t.Fatalf("empty = %q", body)
	}
	f.add(t, books.Input{Title: "一", Tags: []string{"漫画", "あとで"}})
	f.add(t, books.Input{Title: "二", Tags: []string{"漫画"}})
	got := decodeAs[apiTagsResponse](t, wantStatus(t, f.do(req{target: "/api/tags"}), http.StatusOK))
	if got.Total != 2 || len(got.Tags) != 2 || got.Tags[0] != (apiTag{Name: "あとで", Books: 1}) || got.Tags[1] != (apiTag{Name: "漫画", Books: 2}) {
		t.Fatalf("tags = %+v", got)
	}
}

// 認証の層を通らない要求は、どの API も 403。
func TestAPIOnlineNeedsUser(t *testing.T) {
	f := newFixture(t, origin)
	for _, target := range []string{"/api/check?isbn=" + isbn13("978400000101"), "/api/books/x", "/api/search?q=a", "/api/releases", "/api/tags"} {
		if w := f.do(req{target: target, noUser: true}); w.Code != http.StatusForbidden {
			t.Errorf("%s: %d", target, w.Code)
		}
	}
}

func TestAPIBooks(t *testing.T) {
	f := newFixture(t, origin)
	if body := wantStatus(t, f.do(req{target: "/api/books?ownership=wanted"}), http.StatusOK); body != "{\"total\":0,\"books\":[],\"next_offset\":null}\n" {
		t.Fatalf("empty = %q", body)
	}
	c := f.add(t, books.Input{Title: "ちいさな本", TitleReading: "チイサナホン", Ownership: books.Wanted, ReleaseDate: "2027-03", Publisher: "見本社",
		Authors: []books.Author{{Name: "山田花子", Role: "著"}}, Tags: []string{"あとで"}})
	a := f.add(t, books.Input{Title: "あおい本", TitleReading: "アオイホン", Ownership: books.Wanted, FormatEbook: true})
	b := f.add(t, books.Input{Title: "いろの本", TitleReading: "イロノホン", Ownership: books.Wanted, ReleaseDate: "2026-12"})
	f.add(t, books.Input{Title: "持っている本", TitleReading: "アアア"}) // 持っている本は入らない

	ids := func(r apiListResponse) []string {
		var out []string
		for _, b := range r.Books {
			out = append(out, b.ID)
		}
		return out
	}
	// 既定はタイトルの読みの順(画面と同じ)。
	got := decodeAs[apiListResponse](t, wantStatus(t, f.do(req{target: "/api/books?ownership=wanted"}), http.StatusOK))
	if got.Total != 3 || !slices.Equal(ids(got), []string{a.ID, b.ID, c.ID}) || got.NextOffset != nil {
		t.Fatalf("list = %+v", got)
	}
	w := got.Books[2]
	if w.Ownership != books.Wanted || w.ReleaseDate != "2027-03" || len(w.Authors) != 1 || w.Authors[0].Name != "山田花子" ||
		w.Title != "ちいさな本" || w.CoverURL != "" || w.Version != c.Version || !w.FormatPaper || w.Publisher != "見本社" {
		t.Fatalf("item = %+v", w)
	}
	// ownership を省くと持っている本。手放した本も選べる。
	if got := decodeAs[apiListResponse](t, wantStatus(t, f.do(req{target: "/api/books"}), http.StatusOK)); got.Total != 1 || got.Books[0].Ownership != books.Owned {
		t.Fatalf("owned = %+v", got)
	}
	if got := decodeAs[apiListResponse](t, wantStatus(t, f.do(req{target: "/api/books?ownership=released"}), http.StatusOK)); got.Total != 0 {
		t.Fatalf("released = %+v", got)
	}
	// ページ分け。
	p1 := decodeAs[apiListResponse](t, wantStatus(t, f.do(req{target: "/api/books?ownership=wanted&limit=2"}), http.StatusOK))
	if len(p1.Books) != 2 || p1.NextOffset == nil || *p1.NextOffset != 2 {
		t.Fatalf("page 1 = %+v", p1)
	}
	p2 := decodeAs[apiListResponse](t, wantStatus(t, f.do(req{target: "/api/books?ownership=wanted&limit=2&offset=2"}), http.StatusOK))
	if !slices.Equal(ids(p2), []string{c.ID}) || p2.NextOffset != nil {
		t.Fatalf("page 2 = %+v", p2)
	}
	// 絞り込みと並べ方。
	for target, want := range map[string][]string{
		"/api/books?ownership=wanted&sort=released":                        {b.ID, c.ID, a.ID}, // 発売日の分からない本は最後
		"/api/books?ownership=wanted&sort=title&desc=1":                    {c.ID, b.ID, a.ID},
		"/api/books?ownership=wanted&format=ebook":                         {a.ID},
		"/api/books?ownership=wanted&tag=" + "%E3%81%82%E3%81%A8%E3%81%A7": {c.ID}, // あとで
		"/api/books?ownership=wanted&q=%E3%81%84%E3%82%8D":                 {b.ID}, // いろ
		"/api/books?ownership=wanted&read=1":                               nil,
	} {
		if got := decodeAs[apiListResponse](t, wantStatus(t, f.do(req{target: target}), http.StatusOK)); !slices.Equal(ids(got), want) {
			t.Errorf("%s = %v, want %v", target, ids(got), want)
		}
	}
	tooMany := ""
	for i := range apiMaxListTags + 1 {
		tooMany += "&tag=t" + strconv.Itoa(i)
	}
	for _, q := range []string{"format=x", "read=2", "sort=price", "desc=yes", "limit=0", "limit=" + strconv.Itoa(books.MaxLimit+1),
		"offset=-1", "ownership=all", "price=1", "q=" + strings.Repeat("a", maxTitleQuery+1), tooMany[1:]} {
		wantStatus(t, f.do(req{target: "/api/books?ownership=wanted&" + q}), http.StatusBadRequest)
	}
	// ownership のほかの値・同じ引数を 2 回は 400。
	for _, target := range []string{"/api/books?ownership=all", "/api/books?limit=1&limit=2"} {
		wantStatus(t, f.do(req{target: target}), http.StatusBadRequest)
	}
	if w := f.do(req{target: "/api/books?ownership=wanted", noUser: true}); w.Code != http.StatusForbidden {
		t.Errorf("no user: %d", w.Code)
	}
}

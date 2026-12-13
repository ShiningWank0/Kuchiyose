package server

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"kuchiyose/internal/books"
)

func TestReleases(t *testing.T) {
	f, _ := newScanFixture(t)
	ctx := context.Background()
	if strings.Contains(f.do(req{target: "/"}).Body.String(), "nav-badge") {
		t.Error("badge without new releases")
	}
	mustContain(t, f.do(req{target: "/releases"}).Body.String(), "答えていない新刊はありません")

	for _, nr := range []books.NewRelease{
		{Title: "見本 8", Series: "見本", Volume: "8", ReleaseDate: "2027-01-15"},
		{Title: "見本 9", Series: "見本", Volume: "9"},
	} {
		if _, err := f.srv.books.AddNewRelease(ctx, nr); err != nil {
			t.Fatal(err)
		}
	}
	// 答えていない件数は、どの画面でも見出しの帯に出す。
	mustContain(t, f.do(req{target: "/"}).Body.String(), `>新刊<span class="nav-badge num" aria-label="答えていない新刊 2 件">2</span></a>`)

	html := f.do(req{target: "/releases"}).Body.String()
	mustContain(t, html, `<a href="/releases" aria-current="page">新刊`, `<nav class="tabs" aria-label="新刊">`, "見本 8", `<span class="num">2027-01-15</span> 発売`,
		"発売日は分かりません", "買う予定に入れる", "入れない")
	assertNoInline(t, html)
	page, _ := f.srv.books.NewReleases(ctx, false, 0, 0)
	vol8, vol9 := page.Releases[0], page.Releases[1]
	path := func(r books.ListedRelease) string { return "/releases/" + itoa(r.ID) }

	// 買う予定に入れる。
	if loc := location(t, f.post(path(vol8), url.Values{"action": {"add"}})); loc != "/releases?n=releaseadded" {
		t.Errorf("add: location = %q", loc)
	}
	wanted, _ := f.srv.books.List(ctx, books.Query{Ownership: books.Wanted})
	if wanted.Total != 1 || wanted.Books[0].Title != "見本 8" {
		t.Errorf("wanted = %+v", wanted)
	}
	// 入れない。
	if loc := location(t, f.post(path(vol9), url.Values{"action": {"decline"}})); loc != "/releases?n=releasedeclined" {
		t.Errorf("decline: location = %q", loc)
	}
	// 2 回目は「もう答えた」。
	if loc := location(t, f.post(path(vol9), url.Values{"action": {"decline"}})); loc != "/releases?n=releaseanswered" {
		t.Errorf("decline twice: location = %q", loc)
	}
	if strings.Contains(f.do(req{target: "/"}).Body.String(), "nav-badge") {
		t.Error("badge after answering all")
	}

	// 答えた新刊。入れた本は本の画面へ。「入れない」にした本は入れ直せる。
	html = f.do(req{target: "/releases?answered=1"}).Body.String()
	mustContain(t, html, "答えた新刊", "買う予定に入れた", `href="/books/`+wanted.Books[0].ID+`"`, "入れない",
		`<input type="hidden" name="from" value="answered">`)
	if strings.Count(html, `value="add"`) != 1 || strings.Contains(html, `value="decline"`) {
		t.Errorf("answered page buttons:\n%s", html)
	}
	loc := location(t, f.post(path(vol9), url.Values{"action": {"add"}, "from": {"answered"}}))
	if loc != "/releases?answered=1&n=releaseadded" {
		t.Errorf("re-add: location = %q", loc)
	}
	if wanted, _ := f.srv.books.List(ctx, books.Query{Ownership: books.Wanted}); wanted.Total != 2 {
		t.Errorf("wanted after re-add = %d", wanted.Total)
	}

	if w := f.post("/releases/9999", url.Values{"action": {"add"}}); w.Code != http.StatusNotFound {
		t.Errorf("missing: status = %d", w.Code)
	}
	if w := f.post("/releases/x", url.Values{"action": {"add"}}); w.Code != http.StatusNotFound {
		t.Errorf("bad id: status = %d", w.Code)
	}
}

func TestSearchTitle(t *testing.T) {
	f, fs := newScanFixture(t)
	ctx := context.Background()

	// 開いただけでは問い合わせない。
	html := f.do(req{target: "/search"}).Body.String()
	mustContain(t, html, `id="search-q"`, `value="wanted" checked`, `name="paper" value="1" checked`)
	assertNoInline(t, html)
	if fs.count() != 0 {
		t.Fatalf("queried without a search: %d", fs.count())
	}

	html = f.do(req{target: "/search?q=Example&ownership=wanted&paper=1"}).Body.String()
	mustContain(t, html, "An Example Book", "Alice Example", "Example Press", isbn13("978000000001"),
		"An Example Ebook", `name="i" value="1"`, "買う予定・紙として入れます")
	if fs.count() != 1 {
		t.Errorf("queries = %d", fs.count())
	}
	// 少し前に同じ書名で探した結果は使い回す。
	f.do(req{target: "/search?q=Example"})
	if fs.count() != 1 {
		t.Errorf("queried again: %d", fs.count())
	}
	mustContain(t, f.do(req{target: "/search?q=Nothing"}).Body.String(), "見つかりませんでした。")

	// ISBN のある本を買う予定に入れる。もう一度は問い合わせない。
	loc := location(t, f.post("/search/add", url.Values{"q": {"Example"}, "i": {"0"}, "ownership": {"wanted"}, "paper": {"1"}}))
	if !strings.HasSuffix(loc, "?n=added") {
		t.Fatalf("location = %q", loc)
	}
	id := strings.TrimSuffix(strings.TrimPrefix(loc, "/books/"), "?n=added")
	b := f.get(t, id)
	if b.Ownership != books.Wanted || b.ISBN != isbn13("978000000001") || b.Title != "An Example Book" || !b.FormatPaper {
		t.Errorf("added = %+v", b)
	}
	if fs.count() != 2 {
		t.Errorf("queries after add = %d", fs.count())
	}
	// 買う予定の本を、書名から持っている本として入れると移す。
	loc = location(t, f.post("/search/add", url.Values{"q": {"Example"}, "i": {"0"}, "ownership": {"owned"}, "paper": {"1"}}))
	if loc != "/books/"+id+"?n=moved" {
		t.Errorf("move: location = %q", loc)
	}
	// 結果の一覧に、持っている印を出す。
	mustContain(t, f.do(req{target: "/search?q=Example"}).Body.String(), `<p class="hit-mark tone-warning">持っています(紙)</p>`)

	// ISBN の無い電子書籍を、持っている電子の本として入れる。
	loc = location(t, f.post("/search/add", url.Values{"q": {"Example"}, "i": {"1"}, "ownership": {"owned"}, "ebook": {"1"}}))
	eb := f.get(t, strings.TrimSuffix(strings.TrimPrefix(loc, "/books/"), "?n=added"))
	if eb.Ownership != books.Owned || eb.FormatPaper || !eb.FormatEbook || eb.Title != "An Example Ebook" ||
		len(eb.Authors) != 1 || eb.Authors[0].Name != "Bob Example" || eb.ReleaseDate != "2021" {
		t.Errorf("ebook = %+v", eb)
	}
	// 情報源から取った書誌なので、手で直した印は付けない。
	if m, _ := f.srv.books.ManualFields(ctx, eb.ID); len(m) != 0 {
		t.Errorf("manual fields = %v", m)
	}

	// 保存した結果が無い(古い)ときは、もう一度探してもらう。
	loc = location(t, f.post("/search/add", url.Values{"q": {"Other"}, "i": {"0"}}))
	if !strings.Contains(loc, "n=searchagain") || !strings.Contains(loc, "q=Other") {
		t.Errorf("stale: location = %q", loc)
	}
	if n, _ := f.srv.books.List(ctx, books.Query{}); n.Total != 2 {
		t.Errorf("owned = %d", n.Total)
	}
}

func TestSettings(t *testing.T) {
	f, _ := newScanFixture(t)
	html := f.do(req{target: "/settings"}).Body.String()
	mustContain(t, html, `name="time" value="04:00"`, "次は <span class=\"num\">", strings.ReplaceAll(f.srv.Fingerprint(), "+", "&#43;"),
		`href="/settings/tags"`, `href="/settings/about"`, `<a href="/settings" aria-current="page">設定</a>`)
	assertNoInline(t, html)

	if loc := location(t, f.post("/settings/refresh-time", url.Values{"time": {"05:30"}})); loc != "/settings?n=saved" {
		t.Errorf("location = %q", loc)
	}
	mustContain(t, f.do(req{target: "/settings"}).Body.String(), `name="time" value="05:30"`)
	if loc := location(t, f.post("/settings/refresh-time", url.Values{"time": {"25:00"}})); loc != "/settings?n=badtime" {
		t.Errorf("bad time: location = %q", loc)
	}

	// 毎日の引き直しを動かしていなければ、時刻の欄を出さない。
	g := newFixture(t, origin)
	// APK の登録(§19.3)は、公開するアドレスが決めてあるときだけ。
	mustContain(t, html, `<button class="btn btn-primary" type="button" id="pair-create">APK を登録</button>`,
		`<script type="module" src="/static/js/pair.js`)
	if strings.Contains(html, "KUCHIYOSE_PUBLIC_ORIGIN") {
		t.Error("origin hint with origin set")
	}
	noOrigin := newFixture(t, "").do(req{target: "/settings"}).Body.String()
	mustContain(t, noOrigin, "APK を登録できません", "<code>KUCHIYOSE_PUBLIC_ORIGIN</code>", "サーバーの鍵の指紋")
	if strings.Contains(noOrigin, `id="pair-create"`) {
		t.Error("pair button without origin")
	}
	if strings.Contains(g.do(req{target: "/settings"}).Body.String(), `name="time"`) {
		t.Error("refresh time without refresher")
	}
	if w := g.post("/settings/refresh-time", url.Values{"time": {"05:30"}}); w.Code != http.StatusNotFound {
		t.Errorf("without refresher: status = %d", w.Code)
	}
}

func TestTagRename(t *testing.T) {
	f, _ := newScanFixture(t)
	mustContain(t, f.do(req{target: "/settings/tags"}).Body.String(), "タグはまだありません。")
	b := f.add(t, books.Input{Title: "本", Tags: []string{"漫画", "あとで"}})

	html := f.do(req{target: "/settings/tags"}).Body.String()
	mustContain(t, html, `href="/?tag=%E6%BC%AB%E7%94%BB">漫画</a>`, `name="old" value="あとで"`)
	assertNoInline(t, html)

	if loc := location(t, f.post("/settings/tags", url.Values{"old": {"漫画"}, "new": {"コミック"}})); loc != "/settings/tags?n=tagrenamed" {
		t.Errorf("location = %q", loc)
	}
	if got := f.get(t, b.ID).Tags; !slices.Contains(got, "コミック") || slices.Contains(got, "漫画") {
		t.Errorf("tags = %v", got)
	}
	for _, c := range []struct{ old, new, n string }{
		{"コミック", "あとで", "tagexists"},
		{"無いタグ", "新しい", "tagmissing"},
		{"コミック", "a;b", "badtag"},
	} {
		if loc := location(t, f.post("/settings/tags", url.Values{"old": {c.old}, "new": {c.new}})); loc != "/settings/tags?n="+c.n {
			t.Errorf("%s → %s: location = %q", c.old, c.new, loc)
		}
	}
}

func TestNewPagesRejectCrossSite(t *testing.T) {
	f, _ := newScanFixture(t)
	for _, p := range []string{"/releases/1", "/search/add", "/settings/refresh-time", "/settings/tags"} {
		w := f.do(req{method: http.MethodPost, target: p, body: "action=add",
			headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Sec-Fetch-Site": "cross-site"}})
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: status = %d", p, w.Code)
		}
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestReleasesPages(t *testing.T) {
	f, _ := newScanFixture(t)
	ctx := context.Background()
	n := releasesPerPage + 5
	for i := 1; i <= n; i++ {
		v := strconv.Itoa(i)
		if _, err := f.srv.books.AddNewRelease(ctx, books.NewRelease{Title: "見本 " + v, Series: "見本", Volume: v}); err != nil {
			t.Fatal(err)
		}
	}
	// 上限より多くても、1 ページの数だけ出す。見出しの数は全部の数。
	html := f.do(req{target: "/releases"}).Body.String()
	if c := strings.Count(html, `<li class="release-row">`); c != releasesPerPage {
		t.Errorf("rows on page 1 = %d", c)
	}
	mustContain(t, html, `<h1>新刊</h1><span class="large-title-note">`+strconv.Itoa(n)+` 件</span>`,
		`まだ答えていない<small class="tab-count num">`+strconv.Itoa(n)+`</small>`, `href="/releases?page=2" rel="next"`,
		`aria-label="答えていない新刊 `+strconv.Itoa(n)+` 件"`)
	html = f.do(req{target: "/releases?page=2"}).Body.String()
	if c := strings.Count(html, `<li class="release-row">`); c != 5 {
		t.Errorf("rows on page 2 = %d", c)
	}
	mustContain(t, html, `href="/releases" rel="prev"`)
	// 終わりを越えたページは、最後のページへ。
	if loc := location(t, f.do(req{target: "/releases?page=9"})); loc != "/releases?page=2" {
		t.Errorf("location = %q", loc)
	}
}

package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"kuchiyose/internal/books"
	"kuchiyose/internal/web"
)

// isbn13 は、12 桁に検査の数字を付けた ISBN-13 を返す。
func isbn13(d12 string) string {
	sum := 0
	for i, c := range d12 {
		n := int(c - '0')
		if i%2 == 1 {
			n *= 3
		}
		sum += n
	}
	return d12 + strconv.Itoa((10-sum%10)%10)
}

func (f *fixture) add(t *testing.T, in books.Input) *books.Book {
	t.Helper()
	res, err := f.srv.books.AddManual(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return res.Book
}

func (f *fixture) get(t *testing.T, id string) *books.Book {
	t.Helper()
	b, err := f.srv.books.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (f *fixture) post(target string, form url.Values) *httptest.ResponseRecorder {
	return f.do(req{method: http.MethodPost, target: target, body: form.Encode(),
		headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Sec-Fetch-Site": "same-origin"}})
}

func mustContain(t *testing.T, html string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(html, w) {
			t.Errorf("lacks %q", w)
		}
	}
}

func location(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303\n%s", w.Code, w.Body.String())
	}
	return w.Header().Get("Location")
}

// assertNoInline は、CSP(script-src 'self'・style-src 'self')で止められるものが HTML に無いことを確かめる。
func assertNoInline(t *testing.T, html string) {
	t.Helper()
	for _, m := range regexp.MustCompile(`(?s)<script\b([^>]*)>(.*?)</script>`).FindAllStringSubmatch(html, -1) {
		if !strings.Contains(m[1], " src=") || strings.TrimSpace(m[2]) != "" {
			t.Errorf("inline script: %q", m[0])
		}
	}
	for _, re := range []string{`<style`, `\sstyle=`, `\son[a-z]+=`, `javascript:`} {
		if m := regexp.MustCompile(re).FindString(html); m != "" {
			t.Errorf("inline content %q", m)
		}
	}
}

func TestHomeEmptyState(t *testing.T) {
	f := newFixture(t, origin)
	w := f.do(req{target: "/"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	mustContain(t, w.Body.String(),
		`<html lang="ja">`,
		`<a class="tab" href="/" aria-current="page">所持</a>`,
		`<a class="tab" href="/?ownership=wanted">購入予定</a>`,
		`<a class="tab" href="/?ownership=released">手放した</a>`,
		`<section class="empty"`, "登録された本がありません", `href="/scan"`, `href="/books/new"`,
	)
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("HTML cache = %q", cc)
	}
	if w.Header().Get("Content-Security-Policy") != ContentSecurityPolicy {
		t.Error("no CSP on the page")
	}
}

func TestHomeTabs(t *testing.T) {
	f := newFixture(t, origin)
	w := f.do(req{target: "/?ownership=released"})
	html := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(html, `<a class="tab" href="/?ownership=released" aria-current="page">`) ||
		!strings.Contains(html, "手放した本はありません") || strings.Contains(html, `class="tab" href="/" aria-current`) {
		t.Fatalf("status = %d\n%s", w.Code, html)
	}
	// 知らない持ち方はトップへ戻す。
	if w := f.do(req{target: "/?ownership=nope"}); location(t, w) != "/" {
		t.Errorf("unknown: location = %q", w.Header().Get("Location"))
	}
	// タブは、検索の言葉と絞り込みを残す。
	html = f.do(req{target: "/?q=abc&read=0"}).Body.String()
	mustContain(t, html, `<a class="tab" href="/?ownership=wanted&amp;q=abc&amp;read=0">`)
}

func TestListSearchAndFilters(t *testing.T) {
	f := newFixture(t, origin)
	a := f.add(t, books.Input{Title: "あおぞら", Location: "寝室の本棚", IsRead: true, Tags: []string{"漫画"}})
	f.add(t, books.Input{Title: "Blue Sky", FormatEbook: true, Tags: []string{"漫画", "英語"}})
	f.add(t, books.Input{Title: "ほしぞら", Ownership: books.Wanted})

	html := f.do(req{target: "/"}).Body.String()
	mustContain(t, html, "あおぞら", "Blue Sky", `<span class="large-title-note">2冊</span>`, `所持<small class="tab-count num">2</small>`, `購入予定<small class="tab-count num">1</small>`)
	if strings.Contains(html, "ほしぞら") {
		t.Error("wanted book in the owned tab")
	}
	for target, want := range map[string][]string{
		"/?q=" + url.QueryEscape("寝室"):   {"あおぞら"},
		"/?format=ebook":                 {"Blue Sky"},
		"/?read=1":                       {"あおぞら"},
		"/?read=0":                       {"Blue Sky"},
		"/?tag=" + url.QueryEscape("英語"): {"Blue Sky"},
		"/?ownership=wanted":             {"ほしぞら"},
	} {
		html := f.do(req{target: target}).Body.String()
		if got := strings.Count(html, `class="book-card-title"`); got != len(want) {
			t.Errorf("%s: %d rows", target, got)
		}
		mustContain(t, html, want...)
	}
	// 絞り込んで 0 冊なら、条件を外すボタン。
	html = f.do(req{target: "/?q=zzz"}).Body.String()
	mustContain(t, html, "条件に一致する本がありません", `href="/">絞り込みを解除`)
	// 選んだタグは印が付く。
	mustContain(t, f.do(req{target: "/?tag=" + url.QueryEscape("漫画")}).Body.String(),
		`<input type="checkbox" name="tag" value="漫画" checked>`)
	// 本の行は本の画面へ。
	mustContain(t, html+f.do(req{target: "/"}).Body.String(), `href="/books/`+a.ID+`"`)
}

func TestListSortAndPaging(t *testing.T) {
	f := newFixture(t, origin)
	for i := range books.DefaultLimit + 5 {
		f.add(t, books.Input{Title: fmt.Sprintf("本 %03d", i)})
	}
	html := f.do(req{target: "/"}).Body.String()
	mustContain(t, html, `<span class="large-title-note">55冊</span>`, `<span class="num">1</span>〜<span class="num">50</span>冊目`,
		`href="/?page=2" rel="next"`, "本 000")
	if strings.Contains(html, `rel="prev"`) {
		t.Error("prev on the first page")
	}
	html = f.do(req{target: "/?page=2"}).Body.String()
	mustContain(t, html, `<span class="num">51</span>〜<span class="num">55</span>`, `href="/" rel="prev"`, "本 054")
	// 逆の順。
	html = f.do(req{target: "/?desc=1"}).Body.String()
	if i, j := strings.Index(html, "本 054"), strings.Index(html, "本 010"); i < 0 || j < 0 || i > j {
		t.Error("desc order")
	}
	// 終わりを越えたページは最後のページへ。
	if loc := location(t, f.do(req{target: "/?page=9"})); loc != "/?page=2" {
		t.Errorf("location = %q", loc)
	}
}

func TestBookPage(t *testing.T) {
	f := newFixture(t, origin)
	b := f.add(t, books.Input{ISBN: isbn13("978400000001"), Title: "北の町", Series: "町の話", Volume: "2",
		Authors: []books.Author{{Name: "山田花子", Role: "著"}}, Location: "居間", Memo: "1 行目\n2 行目", Tags: []string{"旅"}})
	w := f.do(req{target: "/books/" + b.ID})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	html := w.Body.String()
	mustContain(t, html, `<h1 class="book-title">北の町</h1>`, "山田花子(著)", "居間", "旅", `href="/series?key=`,
		`<span class="manual-mark"`, "所持", "既読にする", `value="release"`)
	assertNoInline(t, html)
	if strings.Contains(html, "別の版が登録されています") {
		t.Error("editions warning without editions")
	}

	// 同じシリーズ・同じ巻で ISBN の違う本 → 版違いの警告。
	other := f.add(t, books.Input{ISBN: isbn13("978400000002"), Title: "北の町 特装版", Series: "町の話", Volume: "2", EditionName: "特装版"})
	html = f.do(req{target: "/books/" + b.ID}).Body.String()
	mustContain(t, html, "別の版が登録されています", `href="/books/`+other.ID+`"`, `value="distinct"`)

	// 「別の本として扱う」で警告が消える。
	loc := location(t, f.post("/books/"+b.ID+"/quick", url.Values{"action": {"distinct"}, "version": {strconv.Itoa(f.get(t, b.ID).Version)}}))
	if loc != "/books/"+b.ID+"?n=saved" {
		t.Errorf("location = %q", loc)
	}
	html = f.do(req{target: loc}).Body.String()
	mustContain(t, html, "保存しました。", "別の本として扱っているため", `value="same"`)
	if strings.Contains(html, "別の版が登録されています") {
		t.Error("warning after distinct")
	}

	if w := f.do(req{target: "/books/00000000-0000-0000-0000-000000000000"}); w.Code != http.StatusNotFound ||
		!strings.Contains(w.Body.String(), "見つかりません") {
		t.Errorf("missing book: status = %d", w.Code)
	}
}

func TestWantedBookShowsCheck(t *testing.T) {
	f := newFixture(t, origin)
	f.add(t, books.Input{ISBN: isbn13("978400000011"), Title: "海の本", Series: "海", Volume: "1"})
	w := f.add(t, books.Input{ISBN: isbn13("978400000012"), Title: "海の本 新装版", Series: "海", Volume: "1", Ownership: books.Wanted})
	html := f.do(req{target: "/books/" + w.ID}).Body.String()
	mustContain(t, html, "所持状況の確認", `check-result tone-primary`, "別の版を所持しています", "所持へ移す")
}

func TestEditAndConflict(t *testing.T) {
	f := newFixture(t, origin)
	b := f.add(t, books.Input{Title: "古い題", Location: "棚"})
	html := f.do(req{target: "/books/" + b.ID + "/edit"}).Body.String()
	mustContain(t, html, `value="古い題"`, `name="version" value="`+strconv.Itoa(b.Version)+`"`, `action="/books/`+b.ID+`"`)
	assertNoInline(t, html)

	form := func(title, version string) url.Values {
		return url.Values{"title": {title}, "ownership": {"owned"}, "format_paper": {"1"}, "copies": {"1"},
			"location": {"棚"}, "authors": {"山田(画)\n鈴木"}, "version": {version}}
	}
	loc := location(t, f.post("/books/"+b.ID, form("新しい題", strconv.Itoa(b.Version))))
	if loc != "/books/"+b.ID+"?n=saved" {
		t.Errorf("location = %q", loc)
	}
	got := f.get(t, b.ID)
	if got.Title != "新しい題" || len(got.Authors) != 2 || got.Authors[0] != (books.Author{Name: "山田", Role: "画"}) {
		t.Fatalf("book = %+v", got)
	}

	// 古い版で送ると、変えずに 409 で知らせる。入れた値は残し、今の値を並べ、版は今のものにする。
	w := f.post("/books/"+b.ID, form("ほかの題", strconv.Itoa(b.Version)))
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d", w.Code)
	}
	html = w.Body.String()
	mustContain(t, html, "別の端末で先に変更されています", `value="ほかの題"`, "<dd>新しい題</dd>",
		`name="version" value="`+strconv.Itoa(got.Version)+`"`)
	if f.get(t, b.ID).Title != "新しい題" {
		t.Error("conflicting update was applied")
	}

	// 入力の誤り。
	bad := form("新しい題", strconv.Itoa(got.Version))
	bad.Set("release_date", "12/2026")
	w = f.post("/books/"+b.ID, bad)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "発売日は") {
		t.Errorf("bad date: status = %d", w.Code)
	}
	bad = form("新しい題", strconv.Itoa(got.Version))
	bad.Del("format_paper")
	if w := f.post("/books/"+b.ID, bad); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "紙か電子") {
		t.Errorf("no format: status = %d", w.Code)
	}
	if w := f.post("/books/"+b.ID, form("新しい題", "x")); w.Code != http.StatusBadRequest {
		t.Errorf("bad version: status = %d", w.Code)
	}
}

func TestQuickActions(t *testing.T) {
	f := newFixture(t, origin)
	b := f.add(t, books.Input{Title: "本"})
	v := func() string { return strconv.Itoa(f.get(t, b.ID).Version) }
	location(t, f.post("/books/"+b.ID+"/quick", url.Values{"action": {"read"}, "version": {v()}}))
	if !f.get(t, b.ID).IsRead {
		t.Error("not read")
	}
	location(t, f.post("/books/"+b.ID+"/quick", url.Values{"action": {"release"}, "version": {v()}}))
	if f.get(t, b.ID).Ownership != books.Released {
		t.Error("not released")
	}
	// 古い版なら変えずに知らせる。
	loc := location(t, f.post("/books/"+b.ID+"/quick", url.Values{"action": {"own"}, "version": {"1"}}))
	if loc != "/books/"+b.ID+"?n=conflict" || f.get(t, b.ID).Ownership != books.Released {
		t.Errorf("location = %q", loc)
	}
	mustContain(t, f.do(req{target: loc}).Body.String(), "別の端末で先に変更されていた")
	if w := f.post("/books/"+b.ID+"/quick", url.Values{"action": {"delete"}, "version": {v()}}); w.Code != http.StatusBadRequest {
		t.Errorf("unknown action: status = %d", w.Code)
	}
}

func TestTags(t *testing.T) {
	f := newFixture(t, origin)
	b := f.add(t, books.Input{Title: "本"})
	location(t, f.post("/books/"+b.ID+"/tags", url.Values{"action": {"add"}, "name": {"旅"}}))
	if got := f.get(t, b.ID).Tags; len(got) != 1 || got[0] != "旅" {
		t.Fatalf("tags = %v", got)
	}
	mustContain(t, f.do(req{target: "/books/" + b.ID}).Body.String(), `aria-label="旅を削除"`, `<option value="旅">`)
	if loc := location(t, f.post("/books/"+b.ID+"/tags", url.Values{"action": {"add"}, "name": {"a;b"}})); !strings.Contains(loc, "n=badtag") {
		t.Errorf("location = %q", loc)
	}
	location(t, f.post("/books/"+b.ID+"/tags", url.Values{"action": {"remove"}, "name": {"旅"}}))
	if got := f.get(t, b.ID).Tags; len(got) != 0 {
		t.Fatalf("tags = %v", got)
	}
}

func TestManualAdd(t *testing.T) {
	f := newFixture(t, origin)
	html := f.do(req{target: "/books/new"}).Body.String()
	mustContain(t, html, `action="/books"`, `name="title"`, "required", `<option value="owned" selected>`)
	assertNoInline(t, html)
	mustContain(t, f.do(req{target: "/books/new?ownership=wanted"}).Body.String(), `<option value="wanted" selected>`)

	// タイトルだけで登録できる。
	loc := location(t, f.post("/books", url.Values{"title": {"題だけ"}, "ownership": {"owned"}, "format_paper": {"1"}}))
	if !strings.HasSuffix(loc, "?n=added") {
		t.Fatalf("location = %q", loc)
	}
	mustContain(t, f.do(req{target: loc}).Body.String(), "登録しました。", `<h1 class="book-title">題だけ</h1>`)

	// タイトルが無ければ 400。
	if w := f.post("/books", url.Values{"title": {" "}, "ownership": {"owned"}}); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "タイトルを入力してください") {
		t.Errorf("no title: status = %d", w.Code)
	}
	// 手放した本としては登録しない。
	if w := f.post("/books", url.Values{"title": {"x"}, "ownership": {"released"}}); w.Code != http.StatusBadRequest {
		t.Errorf("released: status = %d", w.Code)
	}
	// ISBN の誤り。
	if w := f.post("/books", url.Values{"title": {"x"}, "ownership": {"owned"}, "isbn": {"9784000000001"}}); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "ISBNが正しくありません") {
		t.Errorf("bad isbn: status = %d", w.Code)
	}
}

func TestManualAddChecksFirst(t *testing.T) {
	f := newFixture(t, origin)
	code := isbn13("978400000021")
	f.add(t, books.Input{ISBN: code, Title: "持っている本"})

	form := url.Values{"title": {"持っている本"}, "isbn": {code}, "ownership": {"owned"}, "format_paper": {"1"}}
	w := f.post("/books", form)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	html := w.Body.String()
	mustContain(t, html, "check-result tone-warning", "所持しています（紙）", `name="confirm" value="1"`, "このまま登録する")
	assertNoInline(t, html)
	page, _ := f.srv.books.List(context.Background(), books.Query{})
	if page.Total != 1 {
		t.Fatalf("registered before confirming: %d", page.Total)
	}
	form.Set("confirm", "1")
	location(t, f.post("/books", form))
	if page, _ := f.srv.books.List(context.Background(), books.Query{}); page.Total != 2 {
		t.Fatalf("total = %d", page.Total)
	}
}

func TestManualAddMovesWanted(t *testing.T) {
	f := newFixture(t, origin)
	code := isbn13("978400000031")
	wanted := f.add(t, books.Input{ISBN: code, Title: "欲しい本", Ownership: books.Wanted})
	loc := location(t, f.post("/books", url.Values{"title": {"欲しい本"}, "isbn": {code}, "ownership": {"owned"}, "format_paper": {"1"}}))
	if loc != "/books/"+wanted.ID+"?n=moved" {
		t.Fatalf("location = %q", loc)
	}
	mustContain(t, f.do(req{target: loc}).Body.String(), "購入予定から所持へ移動しました。")
	if f.get(t, wanted.ID).Ownership != books.Owned {
		t.Error("not moved")
	}
}

func TestSeriesPages(t *testing.T) {
	f := newFixture(t, origin)
	html := f.do(req{target: "/series"}).Body.String()
	mustContain(t, html, "シリーズはまだありません")

	f.add(t, books.Input{Title: "星 1", Series: "星の話", Volume: "1"})
	f.add(t, books.Input{Title: "星 4", Series: "星の話", Volume: "4"})
	f.add(t, books.Input{Title: "星 外伝", Series: "星の話", Volume: "外伝"})
	f.add(t, books.Input{Title: "長い 400", Series: "長い話", Volume: "400"})

	html = f.do(req{target: "/series"}).Body.String()
	mustContain(t, html, "星の話", `<span class="num">3</span>冊`, `未所持: <span class="num">2・3</span>`,
		"長い話", `ほか<span class="num">99</span>巻`)
	assertNoInline(t, html)

	key := regexp.MustCompile(`href="(/series\?key=[^"]+)">\s*<span class="series-name">星の話`).FindStringSubmatch(html)
	if key == nil {
		t.Fatal("no series link")
	}
	html = f.do(req{target: strings.ReplaceAll(key[1], "&amp;", "&")}).Body.String()
	mustContain(t, html, "<h1 class=\"page-title\">星の話</h1>", "未所持の巻", `<span class="num">2・3</span>`, "星 外伝", "星 4")
	if w := f.do(req{target: "/series?key=nope"}); w.Code != http.StatusNotFound {
		t.Errorf("unknown series: status = %d", w.Code)
	}
}

func TestFormsRejectCrossSite(t *testing.T) {
	f := newFixture(t, origin)
	b := f.add(t, books.Input{Title: "本"})
	for _, target := range []string{"/books", "/books/" + b.ID, "/books/" + b.ID + "/quick", "/books/" + b.ID + "/tags", "/books/" + b.ID + "/delete"} {
		w := f.do(req{method: http.MethodPost, target: target, body: "title=x",
			headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Sec-Fetch-Site": "cross-site"}})
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: status = %d", target, w.Code)
		}
	}
	if w := f.do(req{method: http.MethodPost, target: "/books", body: "title=x", noUser: true}); w.Code != http.StatusForbidden {
		t.Errorf("no user: status = %d", w.Code)
	}
}

func TestPagesNeedAuth(t *testing.T) {
	f := newFixture(t, origin)
	for _, target := range []string{"/", "/static/css/app.css", "/books/new", "/series"} {
		if w := f.do(req{target: target, noUser: true}); w.Code != http.StatusForbidden {
			t.Errorf("%s without user: status = %d", target, w.Code)
		}
		if w := f.do(req{target: target, remote: "192.0.2.10:1234"}); w.Code != http.StatusForbidden {
			t.Errorf("%s from an untrusted address: status = %d", target, w.Code)
		}
	}
}

// トップの HTML が指す静的ファイルを、そのまま取れること(gzip・長いキャッシュ・CSP)。
func TestStaticThroughServer(t *testing.T) {
	f := newFixture(t, origin)
	html := f.do(req{target: "/"}).Body.String()
	urls := regexp.MustCompile(`(?:href|src)="(/static/[^"]+)"`).FindAllStringSubmatch(html, -1)
	if len(urls) < 3 {
		t.Fatalf("static urls = %v", urls)
	}
	for _, m := range urls {
		u := strings.ReplaceAll(m[1], "&amp;", "&")
		w := f.do(req{target: u, headers: map[string]string{"Accept-Encoding": "gzip"}})
		if w.Code != http.StatusOK {
			t.Errorf("%s: status = %d", u, w.Code)
			continue
		}
		h := w.Header()
		if h.Get("Content-Encoding") != "gzip" || h.Get("Cache-Control") != web.ImmutableCacheControl {
			t.Errorf("%s: headers = %v", u, h)
		}
		if h.Get("Content-Security-Policy") != ContentSecurityPolicy || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: no security headers", u)
		}
	}
	if w := f.do(req{method: http.MethodHead, target: urls[0][1]}); w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Errorf("HEAD: status = %d, body = %d", w.Code, w.Body.Len())
	}
	if w := f.do(req{method: http.MethodPost, target: urls[0][1]}); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status = %d", w.Code)
	}
}

func TestParseAuthors(t *testing.T) {
	got := parseAuthors("山田花子(著)\n\n Smith (訳) \n鈴木")
	want := []books.Author{{Name: "山田花子", Role: "著"}, {Name: "Smith", Role: "訳"}, {Name: "鈴木"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v", got)
	}
	if s := formatAuthors(want, "、"); s != "山田花子(著)、Smith(訳)、鈴木" {
		t.Errorf("format = %q", s)
	}
}

func TestSplitTags(t *testing.T) {
	if got := fmt.Sprint(splitTags("旅、 漫画,英語，,")); got != "[旅 漫画 英語]" {
		t.Errorf("got %s", got)
	}
}

func TestFormatMissing(t *testing.T) {
	for in, want := range map[string]string{
		"":          "",
		"2":         "2",
		"2 3":       "2・3",
		"2 3 4 7 9": "2〜4・7・9",
	} {
		var ns []int
		for f := range strings.FieldsSeq(in) {
			n, _ := strconv.Atoi(f)
			ns = append(ns, n)
		}
		if got := formatMissing(ns); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

// 本の画面のボタン: 主 1 つ(いちばん使う動き)+ 控えめ 2 つ(編集・表紙を撮る)+ 残りは「…」(DESIGN.md の 4)。
func TestBookPageActions(t *testing.T) {
	f := newFixture(t, origin)
	primary := func(html string) []string {
		return regexp.MustCompile(`class="btn btn-primary btn-block" type="submit" name="action" value="([a-z]+)"`).FindAllString(html, -1)
	}
	menu := func(html string) string {
		i := strings.Index(html, `<details class="popover more-menu">`)
		if i < 0 {
			return ""
		}
		return html[i : i+strings.Index(html[i:], "</details>")]
	}

	unread := f.add(t, books.Input{Title: "まだの本"})
	html := f.do(req{target: "/books/" + unread.ID}).Body.String()
	if p := primary(html); len(p) != 1 || !strings.Contains(p[0], `value="read"`) {
		t.Errorf("unread: primary = %v", p)
	}
	if m := menu(html); !strings.Contains(m, `value="release"`) || strings.Contains(m, `value="read"`) {
		t.Errorf("unread: menu = %q", m)
	}
	mustContain(t, html, `href="/books/`+unread.ID+`/edit">`, `href="/books/`+unread.ID+`/cover">`,
		`<p class="state"><b>所持</b>`, "未読")

	read := f.add(t, books.Input{Title: "読んだ本", IsRead: true})
	html = f.do(req{target: "/books/" + read.ID}).Body.String()
	if p := primary(html); len(p) != 0 {
		t.Errorf("read: primary = %v", p)
	}
	if m := menu(html); !strings.Contains(m, `value="unread"`) || !strings.Contains(m, `value="release"`) {
		t.Errorf("read: menu = %q", m)
	}

	wanted := f.add(t, books.Input{Title: "欲しい本", Ownership: books.Wanted})
	html = f.do(req{target: "/books/" + wanted.ID}).Body.String()
	if p := primary(html); len(p) != 1 || !strings.Contains(p[0], `value="own"`) {
		t.Errorf("wanted: primary = %v", p)
	}
	// 削除はどの本にもあるので、ほかの動きが無くても「…」のメニューを出す。
	if m := menu(html); strings.Contains(m, `name="action"`) || !strings.Contains(m, `href="/books/`+wanted.ID+`/delete">削除</a>`) {
		t.Errorf("wanted: menu = %q", m)
	}
}

// 洋書の題名には lang を付け、布装の表紙を横組み・ゴシックにする。日本語は lang なし(明朝・縦組み)。
func TestForeignTitles(t *testing.T) {
	for in, want := range map[string]string{"": "", "ja": "", "jpn": "", "ja-JP": "", "en": "en", "eng": "eng", "zh-Hant": "zh-hant", "??": "und"} {
		if got := foreignLang(in); got != want {
			t.Errorf("foreignLang(%q) = %q, want %q", in, got, want)
		}
	}
	if clothOf("a") != clothOf("a") || !slices.Contains(clothColors, clothOf("b")) {
		t.Error("cloth color is not stable")
	}
	f := newFixture(t, origin)
	en := f.add(t, books.Input{Title: "Pride and Prejudice", Language: "en"})
	ja := f.add(t, books.Input{Title: "吾輩は猫である", Language: "ja"})
	html := f.do(req{target: "/"}).Body.String()
	mustContain(t, html,
		`<span class="cover cover-cloth cloth-`+clothOf(en.ID)+`" lang="en" aria-hidden="true">`,
		`<span class="book-card-title" lang="en">Pride and Prejudice</span>`,
		`<span class="cover cover-cloth cloth-`+clothOf(ja.ID)+`" aria-hidden="true">`,
		`<span class="book-card-title">吾輩は猫である</span>`)
	mustContain(t, f.do(req{target: "/books/" + en.ID}).Body.String(), `<h1 class="book-title" lang="en">Pride and Prejudice</h1>`)
}

// 本の画面の「言語」は、符号ではなく言語の名前で出す。表に無い符号はそのまま。
func TestLanguageNames(t *testing.T) {
	for in, want := range map[string]string{"ja": "日本語", "jpn": "日本語", "ja-JP": "日本語", " EN ": "英語", "eng": "英語",
		"zh-Hant": "中国語", "kor": "韓国語", "fre": "フランス語", "xx": "xx", "": ""} {
		if got := languageName(in); got != want {
			t.Errorf("languageName(%q) = %q, want %q", in, got, want)
		}
	}
	f := newFixture(t, origin)
	ja := f.add(t, books.Input{Title: "吾輩は猫である", Language: "ja"})
	html := f.do(req{target: "/books/" + ja.ID}).Body.String()
	mustContain(t, html, "<dd>日本語</dd>")
	if strings.Contains(html, "<dd>ja</dd>") {
		t.Error("raw language code on the book page")
	}
}

// 一覧の検索欄に「探す」ボタンは無く、絞り込みと並べ替えはアイコンのボタンの <details> から開く。
func TestListSearchControls(t *testing.T) {
	f := newFixture(t, origin)
	f.add(t, books.Input{Title: "本"})
	html := f.do(req{target: "/"}).Body.String()
	mustContain(t, html, `<details class="popover filter-menu">`, `<summary class="icon-btn" aria-label="絞り込み・並び替え">`,
		`<p class="sort-line">タイトル（昇順）</p>`)
	if strings.Contains(html, `>探す</button>`) {
		t.Error("search button on the list")
	}
	html = f.do(req{target: "/?format=ebook&read=0&sort=released&desc=1"}).Body.String()
	mustContain(t, html, `<summary class="icon-btn is-on"`, `<p class="sort-line">発売日（降順）・電子・未読</p>`, `>条件を解除</a>`)
}

// 布装の表紙の縦組みの題名で、1〜2 桁の数字と「!」を縦中横にする。題名の文字(カード・本の画面の見出し)はそのまま。
func TestClothTitleUpright(t *testing.T) {
	f := newFixture(t, origin)
	b := f.add(t, books.Input{Title: "なりたい! 12 と 345"})
	want := `<span class="cover-cloth-title">なりたい<span class="tcy">!</span> <span class="tcy">12</span> と 345</span>`
	mustContain(t, f.do(req{target: "/"}).Body.String(), want, `<span class="book-card-title">なりたい! 12 と 345</span>`)
	mustContain(t, f.do(req{target: "/books/" + b.ID}).Body.String(), want, `<h1 class="book-title">なりたい! 12 と 345</h1>`)
}

// バーコード・書名検索・手動登録の 3 つの画面の上に、共通の見出しと下線のタブを出す。
func TestAddMethodTabs(t *testing.T) {
	f := newFixture(t, origin)
	for target, current := range map[string]string{"/scan": "/scan", "/search": "/search", "/books/new": "/books/new"} {
		html := f.do(req{target: target}).Body.String()
		mustContain(t, html, `<div class="large-title"><h1>本の登録</h1></div>`, `<nav class="tabs" aria-label="登録方法">`,
			`<a class="tab" href="`+current+`" aria-current="page">`)
		for _, l := range []string{`>バーコード</a>`, `>書名検索</a>`, `>手動登録</a>`} {
			mustContain(t, html, l)
		}
		if strings.Contains(html, "scan-other") {
			t.Errorf("%s: old link row", target)
		}
		assertNoInline(t, html)
	}
	// 編集の画面には出さない。
	b := f.add(t, books.Input{Title: "本"})
	if html := f.do(req{target: "/books/" + b.ID + "/edit"}).Body.String(); strings.Contains(html, `aria-label="登録方法"`) {
		t.Error("add tabs on the edit page")
	}
}

// 「…」のメニューの「手放す」は危険の色で区切る。設定のフィンガープリントは折りたたむ。
func TestDangerMenuAndFingerprintFold(t *testing.T) {
	f := newFixture(t, origin)
	b := f.add(t, books.Input{Title: "読んだ本", IsRead: true})
	mustContain(t, f.do(req{target: "/books/" + b.ID}).Body.String(),
		`<button class="menu-item" type="submit" name="action" value="unread">未読に戻す</button>`,
		`<button class="menu-item menu-item-danger" type="submit" name="action" value="release">手放す</button>`)
	mustContain(t, f.do(req{target: "/settings"}).Body.String(),
		`<details class="fingerprint-box">`, `<summary id="key-title">サーバー公開鍵のフィンガープリント</summary>`)
}

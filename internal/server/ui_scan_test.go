package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"kuchiyose/internal/books"
	"kuchiyose/internal/refresh"
	"kuchiyose/internal/sources"
)

const sruNotFound = `<searchRetrieveResponse xmlns="http://www.loc.gov/zing/srw/"><diagnostics><diagnostic xmlns="http://www.loc.gov/zing/srw/diagnostic/"><uri>info:srw/diagnostic/1/1</uri><details>An error occurred</details><message>Record does not exist</message></diagnostic></diagnostics></searchRetrieveResponse>`

// fakeSources は、偽の情報源。NDL はいつも「無い」、openBD は titles にある ISBN だけ返す。
// Open Library の書名の検索は、"Nothing" なら 0 件、それ以外は olSearchBody を返す。
type fakeSources struct {
	mu     sync.Mutex
	titles map[string]string
	covers map[string]string // openBD の表紙の URL(ISBN ごと。無ければ空)
	hits   int
	fail   bool
}

func (fs *fakeSources) setTitle(code, title string) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.titles[code] = title
}

func (fs *fakeSources) count() int {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return fs.hits
}

func newFakeSources(t *testing.T) (*fakeSources, *sources.Client) {
	t.Helper()
	fs := &fakeSources{titles: map[string]string{}, covers: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		fs.hits++
		fail := fs.fail
		title, ok := fs.titles[r.URL.Query().Get("isbn")]
		cover := fs.covers[r.URL.Query().Get("isbn")]
		fs.mu.Unlock()
		if fail {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		switch r.URL.Path {
		case "/ndl/api/sru":
			fmt.Fprint(w, sruNotFound)
		case "/openbd/v1/get":
			if !ok {
				fmt.Fprint(w, `[null]`)
				return
			}
			fmt.Fprintf(w, `[{"summary":{"isbn":%q,"title":%q,"publisher":"見本社","pubdate":"20261201","cover":%q,"author":"山田花子／著"}}]`,
				r.URL.Query().Get("isbn"), title, cover)
		case "/ol/search.json":
			if r.URL.Query().Get("title") == "Nothing" {
				fmt.Fprint(w, `{"docs":[]}`)
				return
			}
			fmt.Fprint(w, olSearchBody)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c := sources.New(sources.Options{
		UserAgent: "kuchiyose/test",
		NDLURL:    srv.URL + "/ndl/api/sru", OpenBDURL: srv.URL + "/openbd/v1/get", OpenLibraryURL: srv.URL + "/ol",
		NDLInterval: time.Millisecond, OpenBDInterval: time.Millisecond, OpenLibraryInterval: time.Millisecond,
		RetryWait: time.Millisecond,
	})
	return fs, c
}

// olSearchBody は、偽の Open Library の書名の検索の応答。1 冊目は ISBN あり、2 冊目は ISBN なし。
var olSearchBody = `{"docs":[
 {"title":"An Example Book","author_name":["Alice Example"],"isbn":["` + isbn13("978000000001") + `"],"publisher":["Example Press"],"first_publish_year":2020},
 {"title":"An Example Ebook","author_name":["Bob Example"],"first_publish_year":2021}]}`

// isbn10 は、9 桁に検査の文字を付けた ISBN-10 を返す。
func isbn10(d9 string) string {
	sum := 0
	for i, c := range d9 {
		sum += int(c-'0') * (10 - i)
	}
	c := (11 - sum%11) % 11
	if c == 10 {
		return d9 + "X"
	}
	return d9 + fmt.Sprint(c)
}

func newScanFixture(t *testing.T) (*fixture, *fakeSources) {
	t.Helper()
	fs, c := newFakeSources(t)
	f := newFixture(t, origin, func(o *Options) {
		o.Sources = c
		o.Refresher = refresh.New(refresh.Options{Store: books.New(o.DB), Source: c, Logger: o.Logger})
		o.Version = "1.2.3-test"
	})
	return f, fs
}

func TestScanPage(t *testing.T) {
	f, _ := newScanFixture(t)
	w := f.do(req{target: "/scan"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	html := w.Body.String()
	mustContain(t, html, `id="isbn-form"`, `name="isbn"`, `<script type="module" src="/static/js/scan.js?v=`,
		"このビルドにはバーコード読み取り機能が含まれていません", `href="/scan" aria-current="page"`)
	if strings.Contains(html, "scan-fab") || strings.Contains(html, "data-zxing") {
		t.Error("fab or zxing on the scan page without the reader")
	}
	assertNoInline(t, html)
	// 部品を取ってきていないビルドでは、/vendor/ は 404。
	if w := f.do(req{target: "/vendor/zxing-wasm/3.1.8/dist/es/reader/index.js"}); w.Code != http.StatusNotFound {
		t.Errorf("vendor: status = %d", w.Code)
	}
}

func TestScanLookupRejectsNonBooks(t *testing.T) {
	f, fs := newScanFixture(t)
	for code, want := range map[string]string{
		isbn13("192079100100"): "下段のバーコード",
		isbn13("491000000000"): "雑誌のバーコード",
		isbn13("450000000000"): "本のバーコード",
		"9784000000010":        "チェックディジットが一致しません",
		"12345":                "10桁か13桁",
	} {
		html := f.do(req{target: "/scan/lookup?isbn=" + code}).Body.String()
		if !strings.Contains(html, want) || strings.Contains(html, "<html") {
			t.Errorf("%s: %s", code, html)
		}
	}
	if fs.count() != 0 {
		t.Errorf("asked sources %d times for non-books", fs.count())
	}
}

func TestScanLookupAndRegister(t *testing.T) {
	f, fs := newScanFixture(t)
	code := isbn13("978400000101")
	fs.setTitle(code, "見本の本")

	// ISBN-10 でも引ける(ISBN-13 に直す)。
	html := f.do(req{target: "/scan/lookup?isbn=" + url.QueryEscape(isbn10("400000101"))}).Body.String()
	mustContain(t, html, "ISBN <span class=\"num\">"+code+"</span>", "見本の本")
	html = f.do(req{target: "/scan/lookup?isbn=" + code}).Body.String()
	mustContain(t, html, `<article class="scan-card">`, "見本の本", "山田花子(著)", "見本社", "2026-12-01",
		"NDLサーチ：見つかりませんでした", "openBD：見つかりました", "tone-ok", "未所持です",
		`value="owned">所持として登録`, `value="wanted">購入予定に追加`)
	assertNoInline(t, html)
	if _, err := f.srv.books.SourceResult(context.Background(), sources.OpenBD, "isbn", code); err != nil {
		t.Errorf("lookup was not saved: %v", err)
	}

	// 登録は、保存した結果を使う(もう一度は問い合わせない)。
	before := fs.count()
	w := f.post("/scan/register", url.Values{"isbn": {code}, "ownership": {"owned"}, "fragment": {"1"}})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	mustContain(t, w.Body.String(), "登録しました。", "見本の本")
	if fs.count() != before {
		t.Errorf("register asked sources again (%d → %d)", before, fs.count())
	}
	page, _ := f.srv.books.List(context.Background(), books.Query{})
	if page.Total != 1 || page.Books[0].Title != "見本の本" || page.Books[0].InfoStatus != books.Confirmed {
		t.Fatalf("books = %+v", page.Books)
	}

	// もう一度読むと「持っています」で、「それでも登録する」になる。
	html = f.do(req{target: "/scan/lookup?isbn=" + code}).Body.String()
	mustContain(t, html, "tone-warning", "所持しています（紙）", "このまま登録する")
}

func TestScanRegisterMovesWanted(t *testing.T) {
	f, fs := newScanFixture(t)
	code := isbn13("978400000102")
	fs.setTitle(code, "欲しかった本")
	wanted := f.add(t, books.Input{ISBN: code, Title: "欲しかった本", Ownership: books.Wanted})
	loc := location(t, f.post("/scan/register", url.Values{"isbn": {code}, "ownership": {"owned"}}))
	if loc != "/books/"+wanted.ID+"?n=moved" {
		t.Fatalf("location = %q", loc)
	}
	if f.get(t, wanted.ID).Ownership != books.Owned {
		t.Error("not moved")
	}
	// 札で返すときも知らせる。
	w := f.add(t, books.Input{ISBN: isbn13("978400000103"), Title: "x", Ownership: books.Wanted})
	html := f.post("/scan/register", url.Values{"isbn": {w.ISBN}, "ownership": {"owned"}, "fragment": {"1"}}).Body.String()
	mustContain(t, html, "購入予定から所持へ移動しました。")
}

func TestScanRegisterWithoutLookup(t *testing.T) {
	f, fs := newScanFixture(t)
	code := isbn13("978400000104")
	fs.setTitle(code, "先に引いていない本")
	location(t, f.post("/scan/register", url.Values{"isbn": {code}, "ownership": {"wanted"}}))
	if fs.count() == 0 {
		t.Error("did not look up")
	}
	page, _ := f.srv.books.List(context.Background(), books.Query{Ownership: books.Wanted})
	if page.Total != 1 || page.Books[0].Title != "先に引いていない本" {
		t.Fatalf("books = %+v", page.Books)
	}
	// 見つからない本は「情報待ち」で登録する。
	other := isbn13("978400000105")
	location(t, f.post("/scan/register", url.Values{"isbn": {other}, "ownership": {"owned"}}))
	page, _ = f.srv.books.List(context.Background(), books.Query{Text: other})
	if page.Total != 1 || page.Books[0].InfoStatus != books.Pending {
		t.Fatalf("books = %+v", page.Books)
	}
	// 持ち方と ISBN の誤り。
	if w := f.post("/scan/register", url.Values{"isbn": {code}, "ownership": {"released"}}); w.Code != http.StatusBadRequest {
		t.Errorf("released: status = %d", w.Code)
	}
	if w := f.post("/scan/register", url.Values{"isbn": {"123"}, "ownership": {"owned"}, "fragment": {"1"}}); !strings.Contains(w.Body.String(), "10桁か13桁") {
		t.Errorf("bad isbn: %s", w.Body.String())
	}
}

func TestScanWithoutSources(t *testing.T) {
	f := newFixture(t, origin)
	code := isbn13("978400000106")
	mustContain(t, f.do(req{target: "/scan?isbn=" + code}).Body.String(), "書誌データベースに問い合わせない設定です", "書誌データベースに見つかりませんでした")
	location(t, f.post("/scan/register", url.Values{"isbn": {code}, "ownership": {"owned"}}))
}

func TestRefetch(t *testing.T) {
	f, fs := newScanFixture(t)
	code := isbn13("978400000107")
	res, err := f.srv.books.AddByISBN(context.Background(), books.Input{ISBN: code})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Book.ID
	html := f.do(req{target: "/books/" + id}).Body.String()
	mustContain(t, html, "書誌情報は未取得です", `action="/books/`+id+`/refetch"`)

	if strings.Contains(html, "毎日の引き直しを止めました") || strings.Contains(html, "最終試行") {
		t.Error("gave-up notice or last attempt on a fresh book")
	}

	// 見つからない。試した記録を出す。
	if loc := location(t, f.post("/books/"+id+"/refetch", nil)); loc != "/books/"+id+"?n=notfound" {
		t.Errorf("location = %q", loc)
	}
	mustContain(t, f.do(req{target: "/books/" + id}).Body.String(), "最終試行", "（見つかりませんでした）")

	// 情報待ちのまま 90 日を過ぎた本は、毎日の引き直しを止めたと出す。
	saved := f.clock.t
	f.clock.t = time.Now().AddDate(0, 0, books.PendingRefreshDays+1)
	mustContain(t, f.do(req{target: "/books/" + id}).Body.String(), "登録から90日経っても書誌情報が見つからないため、自動更新を停止しました。")
	f.clock.t = saved
	// 見つかれば書き、最後に引いた日時と情報源を出す。
	fs.setTitle(code, "引き直した本")
	loc := location(t, f.post("/books/"+id+"/refetch", nil))
	if loc != "/books/"+id+"?n=refetched" {
		t.Fatalf("location = %q", loc)
	}
	html = f.do(req{target: loc}).Body.String()
	mustContain(t, html, "書誌情報を再取得しました。", `<h1 class="book-title">引き直した本</h1>`, "openBDから", "に取得", "（見つかりました）")

	// 手で直した項目は書き換えない。
	b := f.get(t, id)
	title := "手で直した題"
	if _, err := f.srv.books.Update(context.Background(), id, b.Version, books.Patch{Title: &title}); err != nil {
		t.Fatal(err)
	}
	location(t, f.post("/books/"+id+"/refetch", nil))
	if f.get(t, id).Title != title {
		t.Error("refetch overwrote a manual field")
	}

	// 情報源が落ちている。
	fs.mu.Lock()
	fs.fail = true
	fs.mu.Unlock()
	if loc := location(t, f.post("/books/"+id+"/refetch", nil)); loc != "/books/"+id+"?n=fetchfailed" {
		t.Errorf("location = %q", loc)
	}
	mustContain(t, f.do(req{target: "/books/" + id}).Body.String(), "（取得に失敗しました）")
	// ISBN の無い本。
	nb := f.add(t, books.Input{Title: "ISBN なし"})
	if loc := location(t, f.post("/books/"+nb.ID+"/refetch", nil)); loc != "/books/"+nb.ID+"?n=noisbn" {
		t.Errorf("location = %q", loc)
	}
	if strings.Contains(f.do(req{target: "/books/" + nb.ID}).Body.String(), "今すぐ引き直す") {
		t.Error("refetch button on a book without ISBN")
	}
}

func TestAboutPage(t *testing.T) {
	f, _ := newScanFixture(t)
	w := f.do(req{target: "/settings/about"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	html := w.Body.String()
	mustContain(t, html, "国立国会図書館サーチ（NDLサーチ）のAPIを使用しています。", "1.2.3-test",
		"zxing-wasm", "3.1.8", "バーコード読み取り", "MIT", "Go")
	assertNoInline(t, html)
	// 設定の画面から入る。設定は、スマホの下のタブとパソコンの上の帯から行ける。
	mustContain(t, f.do(req{target: "/settings"}).Body.String(), `<a href="/settings/about">このアプリについて</a>`)
	home := f.do(req{target: "/"}).Body.String()
	if strings.Count(home, `<a href="/settings">`) != 2 {
		t.Error("settings links in the header and the tab bar")
	}
}

func TestScanFormsRejectCrossSite(t *testing.T) {
	f, _ := newScanFixture(t)
	b := f.add(t, books.Input{Title: "本"})
	for _, target := range []string{"/scan/register", "/books/" + b.ID + "/refetch"} {
		w := f.do(req{method: http.MethodPost, target: target, body: "isbn=1",
			headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Sec-Fetch-Site": "cross-site"}})
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: status = %d", target, w.Code)
		}
	}
	for _, target := range []string{"/scan", "/scan/lookup?isbn=1", "/settings/about"} {
		if w := f.do(req{target: target, noUser: true}); w.Code != http.StatusForbidden {
			t.Errorf("%s without user: status = %d", target, w.Code)
		}
	}
}

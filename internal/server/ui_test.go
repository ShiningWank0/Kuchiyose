package server

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"kuchiyose/internal/web"
)

func TestHomeEmptyState(t *testing.T) {
	f := newFixture(t, origin)
	w := f.do(req{target: "/"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	html := w.Body.String()
	for _, want := range []string{
		`<html lang="ja">`,
		`<a class="tab" href="/" aria-current="page">持っている</a>`,
		`<a class="tab" href="/?ownership=wanted">買う予定</a>`,
		`<a class="tab" href="/?ownership=released">手放した</a>`,
		`<section class="empty"`,
		"まだ本がありません",
		`href="/scan"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("lacks %q", want)
		}
	}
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
		!strings.Contains(html, "手放した本はありません") || strings.Contains(html, `href="/" aria-current`) {
		t.Fatalf("status = %d\n%s", w.Code, html)
	}
	// 知らない持ち方はトップへ戻す。
	if w := f.do(req{target: "/?ownership=nope"}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Errorf("unknown: status = %d, location = %q", w.Code, w.Header().Get("Location"))
	}
}

func TestPagesNeedAuth(t *testing.T) {
	f := newFixture(t, origin)
	for _, target := range []string{"/", "/static/css/app.css"} {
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
	// 静的ファイルでも、HEAD は通り、POST は通さない。
	if w := f.do(req{method: http.MethodHead, target: urls[0][1]}); w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Errorf("HEAD: status = %d, body = %d", w.Code, w.Body.Len())
	}
	if w := f.do(req{method: http.MethodPost, target: urls[0][1]}); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status = %d", w.Code)
	}
}

package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func newWeb(t *testing.T) *Web {
	t.Helper()
	wb, err := New()
	if err != nil {
		t.Fatal(err)
	}
	return wb
}

func get(wb *Web, target string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	wb.ServeStatic(w, r)
	return w
}

func TestStaticGzipAndCache(t *testing.T) {
	wb := newWeb(t)
	u, err := wb.AssetURL("css/app.css")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^/static/css/app\.css\?v=[0-9a-f]{16}$`).MatchString(u) {
		t.Fatalf("url = %q", u)
	}

	w := get(wb, u, map[string]string{"Accept-Encoding": "br, gzip;q=0.8"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	h := w.Header()
	if h.Get("Content-Encoding") != "gzip" || h.Get("Vary") != "Accept-Encoding" {
		t.Fatalf("headers = %v", h)
	}
	if h.Get("Content-Type") != "text/css; charset=utf-8" {
		t.Errorf("content type = %q", h.Get("Content-Type"))
	}
	if h.Get("Cache-Control") != ImmutableCacheControl {
		t.Errorf("cache = %q", h.Get("Cache-Control"))
	}
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(body, []byte("--color-primary")) {
		t.Error("body is not app.css")
	}

	// gzip を受け付けなければ、そのまま返す。
	w = get(wb, u, nil)
	if w.Header().Get("Content-Encoding") != "" || !bytes.Equal(w.Body.Bytes(), body) {
		t.Error("identity response differs")
	}
	w = get(wb, u, map[string]string{"Accept-Encoding": "gzip;q=0"})
	if w.Header().Get("Content-Encoding") != "" {
		t.Error("gzip;q=0 still compressed")
	}
}

func TestStaticStaleHashIsNotImmutable(t *testing.T) {
	wb := newWeb(t)
	for _, target := range []string{"/static/css/app.css", "/static/css/app.css?v=0000000000000000"} {
		if cc := get(wb, target, nil).Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("%s: cache = %q", target, cc)
		}
	}
}

func TestStaticNotModified(t *testing.T) {
	wb := newWeb(t)
	u, _ := wb.AssetURL("js/app.js")
	etag := get(wb, u, map[string]string{"Accept-Encoding": "gzip"}).Header().Get("ETag")
	if etag == "" {
		t.Fatal("no etag")
	}
	w := get(wb, u, map[string]string{"Accept-Encoding": "gzip", "If-None-Match": etag})
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Fatalf("status = %d, body = %d bytes", w.Code, w.Body.Len())
	}
	// gzip のものの ETag では、縮めていないものは 304 にしない。
	if w := get(wb, u, map[string]string{"If-None-Match": etag}); w.Code != http.StatusOK {
		t.Fatalf("identity status = %d", w.Code)
	}
}

func TestStaticNotFound(t *testing.T) {
	wb := newWeb(t)
	for _, target := range []string{"/static/", "/static/nope.css", "/static/../web.go", "/static/css"} {
		if w := get(wb, target, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d", target, w.Code)
		}
	}
}

func TestAcceptsGzip(t *testing.T) {
	for h, want := range map[string]bool{
		"":                   false,
		"gzip":               true,
		"GZIP":               true,
		"deflate, gzip":      true,
		"gzip;q=0":           false,
		"gzip; q=0.5":        true,
		"*":                  true,
		"br":                 false,
		"identity, x-gzip-y": false,
	} {
		if got := acceptsGzip(h); got != want {
			t.Errorf("%q = %v, want %v", h, got, want)
		}
	}
}

// §23: 最初に読み込む JavaScript は gzip 後 30KB 以下。画面ごとの JS(スキャンの画面の js/scan.js)も入れて数える。
// バーコード読み取りの部品(zxing-wasm)は、カメラを使うときに後から読むので入れない。
func TestInitialJavaScriptBudget(t *testing.T) {
	wb := newWeb(t)
	for _, scripts := range [][]string{nil, {"js/scan.js"}} {
		w := httptest.NewRecorder()
		if err := wb.Render(w, http.StatusOK, "error", Page{Scripts: scripts}); err != nil {
			t.Fatal(err)
		}
		total := 0
		for _, m := range regexp.MustCompile(`<script[^>]*src="/static/([^"?]+)`).FindAllStringSubmatch(w.Body.String(), -1) {
			n, ok := wb.GzipSize(m[1])
			if !ok {
				t.Fatalf("unknown script %s", m[1])
			}
			total += n
		}
		if total == 0 || total > 30*1024 {
			t.Fatalf("initial JS with %v = %d bytes gzipped", scripts, total)
		}
		t.Logf("initial JS with %v: %d bytes gzipped", scripts, total)
	}
	for _, name := range wb.Assets() {
		n, _ := wb.GzipSize(name)
		t.Logf("%s: %d bytes gzipped", name, n)
	}
}

func TestRenderLayout(t *testing.T) {
	wb := newWeb(t)
	w := httptest.NewRecorder()
	err := wb.Render(w, http.StatusOK, "error", Page{
		Title:   "<題>",
		Heading: "本棚", HeadingNote: "3冊",
		Tabs: []Tab{{Label: "所持", Href: "/", Current: true, Count: 3}, {Label: "購入予定", Href: "/?ownership=wanted"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	html := w.Body.String()
	if w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Errorf("content type = %q", w.Header().Get("Content-Type"))
	}
	for _, want := range []string{
		"<!DOCTYPE html>",
		`<html lang="ja">`,
		"<title>&lt;題&gt; - kuchiyose</title>",
		`<header class="app-header">`,
		`<nav class="tabs" aria-label="本の状態">`,
		`<div class="large-title"><h1>本棚</h1><span class="large-title-note">3冊</span></div>`,
		`<a class="tab" href="/" aria-current="page">所持<small class="tab-count num">3</small></a>`,
		`<a class="tab" href="/?ownership=wanted">購入予定</a>`,
		// スマホの下のタブ(5 つ。スキャンは真ん中)。浮かぶスキャンのボタンと下の文字のリンクは無い。
		`<nav class="tabbar" aria-label="画面">`,
		`<a class="tabbar-scan" href="/scan">`,
		`<a href="/settings">`,
		`<script type="module" src="/static/js/app.js?v=`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("lacks %q", want)
		}
	}
	for _, gone := range []string{"scan-fab", "app-footer"} {
		if strings.Contains(html, gone) {
			t.Errorf("still has %q", gone)
		}
	}
	assertNoInline(t, html)
}

// CSP(script-src 'self'・style-src 'self')で止められるものを書いていないこと。
func assertNoInline(t *testing.T, html string) {
	t.Helper()
	// <script> は src で読むものだけ。中身を書いたものは無いこと。
	for _, m := range regexp.MustCompile(`(?s)<script\b([^>]*)>(.*?)</script>`).FindAllStringSubmatch(html, -1) {
		if !strings.Contains(m[1], " src=") || strings.TrimSpace(m[2]) != "" {
			t.Errorf("inline script: %q", m[0])
		}
	}
	for _, re := range []string{`<style`, `\sstyle=`, `\son[a-z]+=`, `javascript:`} {
		if m := regexp.MustCompile(re).FindString(html); m != "" {
			t.Errorf("inline content %q matches %s", m, re)
		}
	}
}

func TestTemplatesHaveNoInlineCode(t *testing.T) {
	wb := newWeb(t)
	w := httptest.NewRecorder()
	if err := wb.Render(w, http.StatusOK, "error", Page{}); err != nil {
		t.Fatal(err)
	}
	assertNoInline(t, w.Body.String())
}

func TestUnknownPageAndAsset(t *testing.T) {
	wb := newWeb(t)
	if err := wb.Render(httptest.NewRecorder(), http.StatusOK, "nope", Page{}); err == nil {
		t.Error("unknown page rendered")
	}
	if _, err := wb.AssetURL("nope.js"); err == nil {
		t.Error("unknown asset has a URL")
	}
}

// 開く板(<details class="popover">)は、外側を押すか Esc で閉じる。使っていない通知(トースト)の部品は持たない。
func TestPopoverClosesAndNoToast(t *testing.T) {
	js, err := staticFS.ReadFile("static/js/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`details.popover[open]`, `"Escape"`, `querySelector("summary")?.focus()`} {
		if !bytes.Contains(js, []byte(want)) {
			t.Errorf("app.js lacks %q", want)
		}
	}
	css, err := staticFS.ReadFile("static/css/app.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"toast"} {
		if bytes.Contains(js, []byte(gone)) || bytes.Contains(css, []byte(gone)) {
			t.Errorf("still has %q", gone)
		}
	}
}

package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"kuchiyose/internal/books"
	"kuchiyose/internal/covers"
	"kuchiyose/internal/refresh"
)

// fakeCovers は、表紙の取り込みの偽物。URL ごとに返す画像か誤りを決め、取った URL を覚える。
type fakeCovers struct {
	mu    sync.Mutex
	data  map[string][]byte
	err   error // data に無い URL の誤り(nil なら covers.ErrNotFound)
	calls []string
}

func (fc *fakeCovers) Fetch(_ context.Context, u string) ([]byte, error) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	fc.calls = append(fc.calls, u)
	if d, ok := fc.data[u]; ok {
		return d, nil
	}
	if fc.err != nil {
		return nil, fc.err
	}
	return nil, covers.ErrNotFound
}

func (fc *fakeCovers) count() int {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return len(fc.calls)
}

func newScanCoverFixture(t *testing.T) (*fixture, *fakeSources, *fakeCovers) {
	t.Helper()
	fs, c := newFakeSources(t)
	fc := &fakeCovers{data: map[string][]byte{}}
	f := newFixture(t, origin, func(o *Options) {
		o.Sources = c
		o.Refresher = refresh.New(refresh.Options{Store: books.New(o.DB), Source: c, Logger: o.Logger})
		o.Covers = fc
	})
	return f, fs, fc
}

func TestScanCover(t *testing.T) {
	f, fs, fc := newScanCoverFixture(t)
	withCover, noCover := isbn13("978400000201"), isbn13("978400000202")
	const coverURL = "https://cover.example.com/a.jpg"
	fs.setTitle(withCover, "表紙のある本")
	fs.setTitle(noCover, "表紙の無い本")
	fs.covers[withCover] = coverURL
	jpeg := []byte("\xff\xd8 fake jpeg")
	fc.data[coverURL] = jpeg

	// 確かめると、record に表紙の道が入る(引いた結果は保存され、表紙の候補になる)。
	got := decodeAs[apiCheckResponse](t, wantStatus(t, f.do(req{target: "/api/check?isbn=" + withCover}), http.StatusOK))
	if got.Record == nil || got.Record.CoverURL != "/api/check/cover?isbn="+withCover {
		t.Fatalf("record = %+v", got.Record)
	}
	w := f.do(req{target: got.Record.CoverURL})
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(w.Body.Bytes(), jpeg) ||
		!strings.HasPrefix(w.Header().Get("Cache-Control"), "private") {
		t.Fatalf("cover: %d %v", w.Code, w.Header())
	}
	// 情報源の表紙が最初の候補。2 回目は覚えたものを返し、取りに行かない。
	if n := fc.count(); n != 1 || fc.calls[0] != coverURL {
		t.Fatalf("calls = %v", fc.calls)
	}
	if w := f.do(req{target: "/api/check/cover?isbn=" + withCover}); w.Code != http.StatusOK {
		t.Fatalf("second: %d", w.Code)
	}
	if fc.count() != 1 {
		t.Fatalf("cached cover fetched again: %v", fc.calls)
	}

	// 表紙が無い(どの候補も 404)なら 404。「無い」も覚え、続けて取りに行かない。
	wantStatus(t, f.do(req{target: "/api/check?isbn=" + noCover}), http.StatusOK)
	before := fc.count()
	wantStatus(t, f.do(req{target: "/api/check/cover?isbn=" + noCover}), http.StatusNotFound)
	if fc.count() == before {
		t.Fatal("no fetch for a new ISBN")
	}
	for _, u := range fc.calls[before:] {
		if !strings.Contains(u, "/b/isbn/"+noCover) {
			t.Errorf("unexpected candidate %s", u)
		}
	}
	after := fc.count()
	wantStatus(t, f.do(req{target: "/api/check/cover?isbn=" + noCover}), http.StatusNotFound)
	if fc.count() != after {
		t.Fatal("miss was not remembered")
	}

	// 情報源の不調(404 でない誤り)は 404 にするが、「無い」とは覚えない。
	other := isbn13("978400000203")
	fc.err = errors.New("connection reset")
	wantStatus(t, f.do(req{target: "/api/check/cover?isbn=" + other}), http.StatusNotFound)
	n := fc.count()
	wantStatus(t, f.do(req{target: "/api/check/cover?isbn=" + other}), http.StatusNotFound)
	if fc.count() == n {
		t.Fatal("a failure was remembered as no cover")
	}

	// スキャンの札に表紙を出す(取れなければ消す印付き)。
	html := f.do(req{target: "/scan/lookup?isbn=" + withCover}).Body.String()
	mustContain(t, html, `class="cover scan-cover" src="/api/check/cover?isbn=`+withCover+`"`, "data-hide-on-error")
	assertNoInline(t, html)

	// ISBN の誤りは 400、認証の層を通らない要求は 403。
	wantStatus(t, f.do(req{target: "/api/check/cover?isbn=" + isbn13("491000000000")}), http.StatusBadRequest)
	if w := f.do(req{target: "/api/check/cover?isbn=" + withCover, noUser: true}); w.Code != http.StatusForbidden {
		t.Errorf("no user: %d", w.Code)
	}
}

// 表紙を取らない設定では、record の cover_url は空、札に画像は無く、表紙の道は 404。
func TestScanCoverDisabled(t *testing.T) {
	f, fs := newScanFixture(t)
	code := isbn13("978400000204")
	fs.setTitle(code, "本")
	got := decodeAs[apiCheckResponse](t, wantStatus(t, f.do(req{target: "/api/check?isbn=" + code}), http.StatusOK))
	if got.Record == nil || got.Record.CoverURL != "" {
		t.Fatalf("record = %+v", got.Record)
	}
	if html := f.do(req{target: "/scan/lookup?isbn=" + code}).Body.String(); strings.Contains(html, "scan-cover") {
		t.Error("cover image without a fetcher")
	}
	wantStatus(t, f.do(req{target: "/api/check/cover?isbn=" + code}), http.StatusNotFound)
}

// 覚える表紙は、数と大きさの上限を超えない(古く使ったものから捨てる)。
func TestScanCoverCacheLimits(t *testing.T) {
	c := newScanCoverCache()
	now := time.Unix(1_800_000_000, 0)
	for i := range scanCoverMaxEntries + 10 {
		c.put(isbn13(fmt.Sprintf("9784000%05d", i)), []byte("x"), now.Add(time.Duration(i)*time.Second))
	}
	if len(c.entries) != scanCoverMaxEntries {
		t.Fatalf("entries = %d", len(c.entries))
	}
	if _, ok := c.get(isbn13("978400000000"), now.Add(time.Hour/2)); ok {
		t.Error("oldest entry was kept")
	}

	c = newScanCoverCache()
	big := make([]byte, scanCoverMaxBytes/3+1)
	for i := range 3 {
		c.put(isbn13(fmt.Sprintf("9784000%05d", i)), big, now.Add(time.Duration(i)*time.Second))
	}
	if c.bytes > scanCoverMaxBytes || len(c.entries) != 2 {
		t.Fatalf("bytes = %d, entries = %d", c.bytes, len(c.entries))
	}
	c.put("too-big", make([]byte, scanCoverMaxBytes+1), now)
	if _, ok := c.entries["too-big"]; ok {
		t.Error("an image over the limit was kept")
	}

	// 古くなったものは返さない(取れた表紙は 1 時間、「無い」は 10 分)。
	c = newScanCoverCache()
	c.put("a", []byte("x"), now)
	c.put("b", nil, now)
	if _, ok := c.get("b", now.Add(scanCoverMissTTL)); ok {
		t.Error("miss kept past its TTL")
	}
	if _, ok := c.get("a", now.Add(scanCoverMissTTL)); !ok {
		t.Error("cover dropped too early")
	}
	if _, ok := c.get("a", now.Add(scanCoverTTL+scanCoverMissTTL)); ok {
		t.Error("cover kept past its TTL")
	}
}

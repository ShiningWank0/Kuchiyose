package server

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"kuchiyose/internal/books"
)

func coverFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	dir := t.TempDir()
	return newFixture(t, origin, func(o *Options) { o.DataDir = dir }), filepath.Join(dir, books.CoverDirName)
}

func testPNG(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 100, 0xff})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func addBook(t *testing.T, f *fixture) *books.Book {
	t.Helper()
	res, err := f.srv.books.AddManual(t.Context(), books.Input{Title: "本"})
	if err != nil {
		t.Fatal(err)
	}
	return res.Book
}

var pngHeader = map[string]string{"Content-Type": "image/png"}

func TestCoverUploadAndServe(t *testing.T) {
	f, dir := coverFixture(t)
	b := addBook(t, f)
	if w := f.do(req{target: "/covers/" + b.ID}); w.Code != http.StatusNotFound {
		t.Fatalf("no cover: %d", w.Code)
	}

	w := f.do(req{method: http.MethodPost, target: "/api/books/" + b.ID + "/cover", body: testPNG(t, 1200, 1600), headers: pngHeader})
	if w.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	res := decodeAs[coverResponse](t, w.Body.String())
	if !strings.HasPrefix(res.CoverURL, "/covers/"+b.ID+"?v=") {
		t.Fatalf("cover_url = %q", res.CoverURL)
	}

	w = f.do(req{target: res.CoverURL})
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/jpeg" ||
		!strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("serve: %d %v", w.Code, w.Header())
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
	if err != nil || format != "jpeg" || cfg.Width != 600 || cfg.Height != 800 {
		t.Fatalf("served %s %dx%d %v", format, cfg.Width, cfg.Height, err)
	}
	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("security headers missing: %q", got)
	}
	// 古い v や v の無い URL は、毎回確かめさせる。ETag が合えば 304。
	w = f.do(req{target: "/covers/" + b.ID + "?v=0000000000000000"})
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("stale v: %d %q", w.Code, w.Header().Get("Cache-Control"))
	}
	etag := w.Header().Get("ETag")
	if w := f.do(req{target: "/covers/" + b.ID, headers: map[string]string{"If-None-Match": etag}}); w.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match: %d", w.Code)
	}
	if w := f.do(req{target: res.CoverURL, noUser: true}); w.Code != http.StatusForbidden {
		t.Fatalf("serve without user: %d", w.Code)
	}

	// 撮り直すと URL が変わり、前のファイルは消える。
	w = f.do(req{method: http.MethodPost, target: "/api/books/" + b.ID + "/cover", body: testPNG(t, 300, 400), headers: pngHeader})
	res2 := decodeAs[coverResponse](t, w.Body.String())
	if w.Code != http.StatusOK || res2.CoverURL == res.CoverURL {
		t.Fatalf("replace: %d %q", w.Code, res2.CoverURL)
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Fatalf("files = %d", len(es))
	}
}

func TestCoverUploadRejects(t *testing.T) {
	f, _ := coverFixture(t)
	b := addBook(t, f)
	target := "/api/books/" + b.ID + "/cover"
	big := strings.Repeat("x", MaxCoverUploadBytes+1)
	for _, tc := range []struct {
		name, target, body string
		headers            map[string]string
		want               int
	}{
		{"form", target, testPNG(t, 100, 100), map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, http.StatusUnsupportedMediaType},
		{"not image", target, "hello", pngHeader, http.StatusBadRequest},
		{"too small", target, testPNG(t, 10, 10), pngHeader, http.StatusBadRequest},
		{"too large", target, big, pngHeader, http.StatusRequestEntityTooLarge},
		{"no book", "/api/books/00000000-0000-4000-8000-000000000000/cover", testPNG(t, 100, 100), pngHeader, http.StatusNotFound},
		{"cross-site", target, testPNG(t, 100, 100), map[string]string{"Content-Type": "image/png",
			"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example.net"}, http.StatusForbidden},
	} {
		if w := f.do(req{method: http.MethodPost, target: tc.target, body: tc.body, headers: tc.headers}); w.Code != tc.want {
			t.Errorf("%s: %d %s, want %d", tc.name, w.Code, w.Body.String(), tc.want)
		}
	}
	// 同じオリジンの画面からの送信は通る。
	w := f.do(req{method: http.MethodPost, target: target, body: testPNG(t, 100, 100), headers: map[string]string{
		"Content-Type": "image/png", "Sec-Fetch-Site": "same-origin", "Origin": origin}})
	if w.Code != http.StatusOK {
		t.Fatalf("same-origin: %d %s", w.Code, w.Body.String())
	}
}

func syncCoverTarget(op, book string) string {
	return "/api/sync/covers?" + url.Values{"op_id": {op}, "book_id": {book}}.Encode()
}

func TestSyncCover(t *testing.T) {
	f, _ := coverFixture(t)
	b := addBook(t, f)
	op := "00000000-0000-4000-8000-000000000101"

	// APK の形(Origin も Sec-Fetch-Site も無い)で送る。
	w := f.do(req{method: http.MethodPost, target: syncCoverTarget(op, b.ID), body: testPNG(t, 200, 300), headers: pngHeader})
	res := decodeAs[books.OpResult](t, w.Body.String())
	if w.Code != http.StatusOK || res.Status != books.OpApplied || res.Book == nil || res.Replayed {
		t.Fatalf("cover op: %d %s", w.Code, w.Body.String())
	}
	got, _ := f.srv.books.Get(t.Context(), b.ID)
	if got.CoverSource != books.OwnCover {
		t.Fatalf("cover source %q", got.CoverSource)
	}
	// 同じ op_id は、画像を読まずに記録した結果を返す(壊れた本文でも)。
	w = f.do(req{method: http.MethodPost, target: syncCoverTarget(op, b.ID), body: "broken", headers: pngHeader})
	if again := decodeAs[books.OpResult](t, w.Body.String()); w.Code != http.StatusOK || !again.Replayed || again.Status != books.OpApplied {
		t.Fatalf("replay: %d %s", w.Code, w.Body.String())
	}
	// 画像として使えないものは rejected を記録する(200)。
	w = f.do(req{method: http.MethodPost, target: syncCoverTarget("00000000-0000-4000-8000-000000000102", b.ID), body: "broken", headers: pngHeader})
	if rej := decodeAs[books.OpResult](t, w.Body.String()); w.Code != http.StatusOK || rej.Status != books.OpRejected {
		t.Fatalf("rejected: %d %s", w.Code, w.Body.String())
	}
	// 消えた本は deleted。
	w = f.do(req{method: http.MethodPost, target: syncCoverTarget("00000000-0000-4000-8000-000000000103", "00000000-0000-4000-8000-0000000000ff"),
		body: testPNG(t, 100, 100), headers: pngHeader})
	if del := decodeAs[books.OpResult](t, w.Body.String()); w.Code != http.StatusOK || del.Status != books.OpDeleted {
		t.Fatalf("deleted: %d %s", w.Code, w.Body.String())
	}

	for _, tc := range []struct {
		name, target, body string
		headers            map[string]string
		want               int
	}{
		{"no query", "/api/sync/covers", testPNG(t, 100, 100), pngHeader, http.StatusBadRequest},
		{"extra query", syncCoverTarget(op, b.ID) + "&x=1", testPNG(t, 100, 100), pngHeader, http.StatusBadRequest},
		{"bad op_id", syncCoverTarget("x", b.ID), testPNG(t, 100, 100), pngHeader, http.StatusBadRequest},
		{"op_id of other kind", syncCoverTarget("00000000-0000-4000-8000-000000000001", b.ID), testPNG(t, 100, 100), pngHeader, http.StatusBadRequest},
		{"json", syncCoverTarget("00000000-0000-4000-8000-000000000104", b.ID), "{}", jsonHeader, http.StatusUnsupportedMediaType},
		{"too large", syncCoverTarget("00000000-0000-4000-8000-000000000105", b.ID), strings.Repeat("x", MaxCoverUploadBytes+1), pngHeader, http.StatusRequestEntityTooLarge},
		{"cross-site", syncCoverTarget("00000000-0000-4000-8000-000000000106", b.ID), testPNG(t, 100, 100),
			map[string]string{"Content-Type": "image/png", "Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
	} {
		if tc.name == "op_id of other kind" {
			// 先に、同じ op_id で JSON の操作を反映しておく。
			postOp(f, `{"op_id":"00000000-0000-4000-8000-000000000001","kind":"set_read","book_id":"`+b.ID+`","base_version":99,"is_read":true}`, nil)
		}
		if w := f.do(req{method: http.MethodPost, target: tc.target, body: tc.body, headers: tc.headers}); w.Code != tc.want {
			t.Errorf("%s: %d %s, want %d", tc.name, w.Code, w.Body.String(), tc.want)
		}
	}
}

func TestCoversOnPages(t *testing.T) {
	f, _ := coverFixture(t)
	res, err := f.srv.books.AddManual(t.Context(), books.Input{Title: "表紙のある本", Series: "見本", Volume: "1"})
	if err != nil {
		t.Fatal(err)
	}
	b := res.Book
	blank := f.add(t, books.Input{Title: "表紙の無い本", Series: "見本", Volume: "2"})
	if w := f.do(req{method: http.MethodPost, target: "/api/books/" + b.ID + "/cover", body: testPNG(t, 400, 600), headers: pngHeader}); w.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	img := `<img class="cover" src="/covers/` + b.ID + `?v=`

	// 一覧は本のカード。表紙の無い本は布装の無地の表紙(色は本の ID で決まる)に、題名。
	html := f.do(req{target: "/"}).Body.String()
	mustContain(t, html, `<ul class="book-grid">`, `<a class="book-card" href="/books/`+b.ID+`" data-book="`+b.ID+`">`, img,
		`<span class="cover cover-cloth cloth-`+clothOf(blank.ID)+`" aria-hidden="true"><span class="cover-cloth-title">表紙の無い本</span></span>`)
	assertNoInline(t, html)

	// シリーズの画面もカード。
	key := regexp.MustCompile(`href="(/series\?key=[^"]+)"`).FindStringSubmatch(f.do(req{target: "/series"}).Body.String())
	if key == nil {
		t.Fatal("no series link")
	}
	mustContain(t, f.do(req{target: strings.ReplaceAll(key[1], "&amp;", "&")}).Body.String(), `<ul class="book-grid">`, img)

	// 本の画面は大きな表紙。
	mustContain(t, f.do(req{target: "/books/" + b.ID}).Body.String(),
		`<img class="cover book-cover" src="/covers/`+b.ID+`?v=`, `alt="表紙のある本の表紙"`)
	mustContain(t, f.do(req{target: "/books/" + blank.ID}).Body.String(), `<span class="cover cover-cloth book-cover cloth-`+clothOf(blank.ID)+`" aria-hidden="true"><span class="cover-cloth-title">表紙の無い本</span></span>`)
}

func TestCropPage(t *testing.T) {
	f, _ := coverFixture(t)
	b := addBook(t, f)
	// 本の画面から入る。
	mustContain(t, f.do(req{target: "/books/" + b.ID}).Body.String(), `<a class="btn btn-secondary" href="/books/`+b.ID+`/cover">`, `表紙を設定</a>`)

	html := f.do(req{target: "/books/" + b.ID + "/cover"}).Body.String()
	mustContain(t, html, `<h1 class="page-title">表紙を設定</h1>`,
		`id="crop" data-book="`+b.ID+`" data-back="/books/`+b.ID+`"`,
		`accept="image/*" capture="environment"`, `<script type="module" src="/static/js/crop.js?v=`)
	if n := strings.Count(html, `class="crop-handle"`); n != 4 {
		t.Errorf("handles = %d", n)
	}
	assertNoInline(t, html)
	if w := f.do(req{target: "/books/nope/cover"}); w.Code != http.StatusNotFound {
		t.Errorf("unknown book: %d", w.Code)
	}

	// 切り取りの画面から送った後に戻る先の知らせ。
	mustContain(t, f.do(req{target: "/books/" + b.ID + "?n=coversaved"}).Body.String(), "表紙を保存しました。")
	// 計算と検出の部品も配る(crop.js が読み込む)。
	for _, js := range []string{"crop-math.js", "crop-detect.js"} {
		if w := f.do(req{target: "/static/js/" + js}); w.Code != http.StatusOK {
			t.Errorf("%s: %d", js, w.Code)
		}
	}
	// OpenCV.js がビルドに入っていなければ(go test では入っていない)、自動検出を言わず、手で合わせる案内を出す。
	if strings.Contains(html, "data-opencv") || strings.Contains(html, "自動で見つけ") {
		t.Error("auto detection without OpenCV.js")
	}
	mustContain(t, html, "四隅の点を表紙の角に合わせると", "四隅の点を、指やマウスで表紙の角まで動かしてください。")
	if w := f.do(req{target: "/vendor/opencv-js/4.14.0/opencv.js"}); w.Code != http.StatusNotFound {
		t.Errorf("opencv.js without the build: %d", w.Code)
	}
}

// Web で本を消す: 「…」のメニュー → 確かめる画面 → 消して本棚へ。表紙のファイルも消え、同期では removed で伝わる。
func TestDeleteBook(t *testing.T) {
	f, dir := coverFixture(t)
	b := addBook(t, f)
	keep := addBook(t, f)
	if w := f.do(req{method: http.MethodPost, target: "/api/books/" + b.ID + "/cover", body: testPNG(t, 300, 400), headers: pngHeader}); w.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	since := *decodeAs[books.Changes](t, f.do(req{target: "/api/sync/changes?since=0"}).Body.String()).ChangeSeq

	mustContain(t, f.do(req{target: "/books/" + b.ID}).Body.String(), `href="/books/`+b.ID+`/delete">削除</a>`)
	page := f.do(req{target: "/books/" + b.ID + "/delete"})
	if page.Code != http.StatusOK {
		t.Fatalf("confirm page: %d", page.Code)
	}
	mustContain(t, page.Body.String(), "この本を削除しますか？", "元に戻せません。",
		`action="/books/`+b.ID+`/delete"`, `href="/books/`+b.ID+`">キャンセル</a>`)
	assertNoInline(t, page.Body.String())

	loc := location(t, f.post("/books/"+b.ID+"/delete", url.Values{}))
	if loc != "/?n=deleted" {
		t.Fatalf("location = %q", loc)
	}
	mustContain(t, f.do(req{target: loc}).Body.String(), "削除しました。")
	if _, err := f.srv.books.Get(t.Context(), b.ID); !errors.Is(err, books.ErrNotFound) {
		t.Fatalf("still there: %v", err)
	}
	if _, err := f.srv.books.Get(t.Context(), keep.ID); err != nil {
		t.Fatalf("other book: %v", err)
	}
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Fatalf("cover files left: %d", len(es))
	}
	ch := decodeAs[books.Changes](t, f.do(req{target: "/api/sync/changes?since=" + strconv.FormatInt(since, 10)}).Body.String())
	if ch.Reset || len(ch.Removed) != 1 || ch.Removed[0] != b.ID || len(ch.Books) != 0 {
		t.Fatalf("sync after delete: %+v", ch)
	}

	// もう無い本は 404。
	if w := f.post("/books/"+b.ID+"/delete", url.Values{}); w.Code != http.StatusNotFound {
		t.Fatalf("delete again: %d", w.Code)
	}
	if w := f.do(req{target: "/books/" + b.ID + "/delete"}); w.Code != http.StatusNotFound {
		t.Fatalf("confirm page after delete: %d", w.Code)
	}
}

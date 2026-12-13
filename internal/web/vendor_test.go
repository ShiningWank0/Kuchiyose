package web

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"kuchiyose/internal/web/thirdparty"
)

func hexSum(b string) string {
	s := sha256.Sum256([]byte(b))
	return hex.EncodeToString(s[:])
}

func demoManifest(jsSum string) *thirdparty.Manifest {
	return &thirdparty.Manifest{Packages: []thirdparty.Package{{
		Name: "demo", Version: "1.2.3", License: "MIT", Files: []thirdparty.File{
			{Path: "dist/a.js", SHA256: jsSum},
			{Path: "dist/a.wasm", SHA256: hexSum("\x00asm")},
		},
	}}}
}

func TestVendorServesVerifiedFiles(t *testing.T) {
	fsys := fstest.MapFS{
		"demo/dist/a.js":   {Data: []byte("export {}")},
		"demo/dist/a.wasm": {Data: []byte("\x00asm")},
	}
	vs, err := loadVendorFrom(demoManifest(hexSum("export {}")), fsys)
	if err != nil {
		t.Fatal(err)
	}
	wb := &Web{vendor: vs}
	vp, ok := wb.Vendor("demo")
	if !ok || !vp.Available || vp.URL("dist/a.wasm") != "/vendor/demo/1.2.3/dist/a.wasm" {
		t.Fatalf("vendor = %+v", vp)
	}
	r := httptest.NewRequest(http.MethodGet, vp.URL("dist/a.wasm"), nil)
	r.Header.Set("Accept-Encoding", "gzip")
	w := httptest.NewRecorder()
	wb.ServeVendor(w, r)
	h := w.Header()
	if w.Code != http.StatusOK || h.Get("Content-Type") != "application/wasm" || h.Get("Content-Encoding") != "gzip" ||
		h.Get("Cache-Control") != ImmutableCacheControl {
		t.Fatalf("status = %d, headers = %v", w.Code, h)
	}
	for _, target := range []string{"/vendor/demo/1.2.4/dist/a.js", "/vendor/demo/1.2.3/dist/b.js", "/vendor/"} {
		w := httptest.NewRecorder()
		wb.ServeVendor(w, httptest.NewRequest(http.MethodGet, target, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d", target, w.Code)
		}
	}
}

func TestVendorRejectsChangedFile(t *testing.T) {
	fsys := fstest.MapFS{
		"demo/dist/a.js":   {Data: []byte("alert(1)")},
		"demo/dist/a.wasm": {Data: []byte("\x00asm")},
	}
	if _, err := loadVendorFrom(demoManifest(hexSum("export {}")), fsys); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("err = %v", err)
	}
}

func TestVendorMissingFileMeansUnavailable(t *testing.T) {
	fsys := fstest.MapFS{"demo/dist/a.js": {Data: []byte("export {}")}}
	vs, err := loadVendorFrom(demoManifest(hexSum("export {}")), fsys)
	if err != nil {
		t.Fatal(err)
	}
	if vs.pkgs[0].Available || len(vs.files) != 0 {
		t.Fatalf("partial package is served: %+v", vs)
	}
}

// リポジトリの一覧が読め、go test(ファイルを取ってきていない)では使えないものになること。
func TestRepoVendorList(t *testing.T) {
	wb := newWeb(t)
	vp, ok := wb.Vendor("zxing-wasm")
	if !ok {
		t.Fatal("zxing-wasm is not listed")
	}
	t.Logf("zxing-wasm %s available=%v", vp.Version, vp.Available)
}

func TestRenderPart(t *testing.T) {
	wb := newWeb(t)
	w := httptest.NewRecorder()
	if err := wb.RenderPart(w, http.StatusOK, "error", "empty", map[string]string{"Title": "題", "Text": "文"}); err != nil {
		t.Fatal(err)
	}
	body := w.Body.String()
	if strings.Contains(body, "<html") || !strings.Contains(body, "題") {
		t.Fatalf("body = %s", body)
	}
}

// 「このアプリについて」で、部品の中に入っている OSS を、部品がビルドに入っているときだけ出す。
func TestAboutListsIncludes(t *testing.T) {
	wb := newWeb(t)
	m := &thirdparty.Manifest{Packages: []thirdparty.Package{{
		Name: "opencv-js", Version: "4.14.0", License: "Apache-2.0", Purpose: "表紙の四隅の自動検出",
		Files: []thirdparty.File{
			{Path: "opencv.js", SHA256: hexSum("cv")},
			{Path: "LICENSE", SHA256: hexSum("apache")},
			{Path: "LICENSE-emscripten", SHA256: hexSum("mit")},
		},
		Includes: []thirdparty.Include{{Name: "Emscripten", License: "MIT", Homepage: "https://emscripten.org", Path: "LICENSE-emscripten"}},
	}}}
	render := func(fsys fstest.MapFS) string {
		vs, err := loadVendorFrom(m, fsys)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		if err := wb.Render(w, http.StatusOK, "about", Page{Data: map[string]any{"Vendor": vs.pkgs}}); err != nil {
			t.Fatal(err)
		}
		return w.Body.String()
	}
	html := render(fstest.MapFS{
		"opencv-js/opencv.js":          {Data: []byte("cv")},
		"opencv-js/LICENSE":            {Data: []byte("apache")},
		"opencv-js/LICENSE-emscripten": {Data: []byte("mit")},
	})
	for _, want := range []string{
		`<a href="/vendor/opencv-js/4.14.0/LICENSE">Apache-2.0</a>`,
		`<a href="https://emscripten.org" rel="noreferrer">Emscripten</a>`,
		`<td>opencv-jsに含まれる</td>`,
		`<a href="/vendor/opencv-js/4.14.0/LICENSE-emscripten">MIT</a>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("lacks %s", want)
		}
	}
	if html := render(fstest.MapFS{}); strings.Contains(html, "Emscripten") || !strings.Contains(html, "このビルドには含まれていません") {
		t.Error("included OSS listed without the package")
	}
}

package thirdparty

import (
	"strings"
	"testing"
)

func TestRepoManifest(t *testing.T) {
	m, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Packages) == 0 || m.Packages[0].Name != "zxing-wasm" {
		t.Fatalf("packages = %+v", m.Packages)
	}
}

func TestParseRejects(t *testing.T) {
	base := `{"packages":[{"name":"demo","version":"1.2.3","published":"2026-01-01","license":"MIT","homepage":"","purpose":"",
"files":[{"path":"dist/a.js","url":"https://cdn.example.com/npm/demo@1.2.3/dist/a.js","sha256":"` + strings.Repeat("a", 64) + `","size":5}]}]}`
	if _, err := Parse([]byte(base)); err != nil {
		t.Fatalf("base: %v", err)
	}
	for name, r := range map[string][2]string{
		"range version": {`"version":"1.2.3"`, `"version":"^1.2.3"`},
		"http url":      {`"https://cdn`, `"http://cdn`},
		"url other ver": {`demo@1.2.3/dist`, `demo@latest/dist`},
		"short sha":     {strings.Repeat("a", 64), "abc"},
		"escape path":   {`"path":"dist/a.js"`, `"path":"../a.js"`},
		"unknown field": {`"size":5}`, `"size":5,"x":1}`},
		"no license":    {`"license":"MIT"`, `"license":""`},
	} {
		in := strings.Replace(base, r[0], r[1], 1)
		if in == base {
			t.Fatalf("%s: did not apply", name)
		}
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// GitHub のリリースのファイルは、タグが <名前>-<版>-<番号> のときだけ受け付ける。
func TestParseReleaseURL(t *testing.T) {
	sha := strings.Repeat("b", 64)
	manifest := func(url string) string {
		return `{"packages":[{"name":"opencv-js","version":"4.14.0","published":"2026-12-01","license":"Apache-2.0","homepage":"","purpose":"",
"files":[{"path":"opencv.js","url":"` + url + `","sha256":"` + sha + `","size":5}]}]}`
	}
	for url, ok := range map[string]bool{
		"https://github.com/alice/books/releases/download/opencv-js-4.14.0-1/opencv.js":   true,
		"https://github.com/alice/books/releases/download/opencv-js-4.14.0-12/opencv.js":  true,
		"https://github.com/alice/books/releases/download/opencv-js-4.13.0-1/opencv.js":   false,
		"https://github.com/alice/books/releases/download/opencv-js-4.14.0/opencv.js":     false,
		"https://github.com/alice/books/releases/download/opencv-js-4.14.0-x/opencv.js":   false,
		"https://github.com/alice/books/releases/download/other-4.14.0-1/opencv.js":       false,
		"https://github.com/alice/books/releases/latest/download/opencv.js":               false,
		"https://example.com/alice/books/releases/download/opencv-js-4.14.0-1/opencv.js":  false,
		"https://github.com/alice/books/releases/download/opencv-js-4.14.0-1/a/opencv.js": false,
	} {
		_, err := Parse([]byte(manifest(url)))
		if (err == nil) != ok {
			t.Errorf("%s: err = %v, want ok = %v", url, err, ok)
		}
	}
}

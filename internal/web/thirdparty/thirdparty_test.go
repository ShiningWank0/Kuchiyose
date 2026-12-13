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

// このリポジトリのリリースのファイルは release:<タグ>/<ファイル> と書き、タグが <名前>-<版>-<番号> のときだけ受け付ける。
// リポジトリの名前を書いた GitHub の URL は受け付けない(一覧に持ち主の名前を書かない)。
func TestParseReleaseURL(t *testing.T) {
	sha := strings.Repeat("b", 64)
	manifest := func(url string) string {
		return `{"packages":[{"name":"opencv-js","version":"4.14.0","published":"2026-12-01","license":"Apache-2.0","homepage":"","purpose":"",
"files":[{"path":"opencv.js","url":"` + url + `","sha256":"` + sha + `","size":5}]}]}`
	}
	for url, ok := range map[string]bool{
		"release:opencv-js-4.14.0-1/opencv.js":                                          true,
		"release:opencv-js-4.14.0-12/opencv_js.wasm":                                    true,
		"release:opencv-js-4.13.0-1/opencv.js":                                          false,
		"release:opencv-js-4.14.0/opencv.js":                                            false,
		"release:opencv-js-4.14.0-x/opencv.js":                                          false,
		"release:other-4.14.0-1/opencv.js":                                              false,
		"release:opencv-js-4.14.0-1/a/opencv.js":                                        false,
		"release:opencv-js-4.14.0-1/":                                                   false,
		"http:opencv-js-4.14.0-1/opencv.js":                                             false,
		"https://github.com/alice/books/releases/download/opencv-js-4.14.0-1/opencv.js": false,
	} {
		_, err := Parse([]byte(manifest(url)))
		if (err == nil) != ok {
			t.Errorf("%s: err = %v, want ok = %v", url, err, ok)
		}
	}
}

func TestResolveURL(t *testing.T) {
	got, err := ResolveURL("release:opencv-js-4.14.0-1/opencv.js", "alice/books", "https://github.com")
	if want := "https://github.com/alice/books/releases/download/opencv-js-4.14.0-1/opencv.js"; err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	if got, err := ResolveURL("https://cdn.example.com/npm/demo@1.2.3/a.js", "", "https://github.com"); err != nil || got != "https://cdn.example.com/npm/demo@1.2.3/a.js" {
		t.Errorf("cdn url: %q, %v", got, err)
	}
	if _, err := ResolveURL("release:opencv-js-4.14.0-1/opencv.js", "", "https://github.com"); err == nil || !strings.Contains(err.Error(), "-release-repo") {
		t.Errorf("no repository: %v", err)
	}
	for _, bad := range []string{"alice", "alice/books/x", "../x", "alice/books?x=1"} {
		if _, err := ResolveURL("release:opencv-js-4.14.0-1/opencv.js", bad, "https://github.com"); err == nil {
			t.Errorf("repo %q accepted", bad)
		}
	}
}

// 中に入っている OSS は、名前・ライセンスと、部品のファイルのどれかを著作権表示のパスに持つ。
func TestParseIncludes(t *testing.T) {
	sha := strings.Repeat("c", 64)
	manifest := func(include string) string {
		return `{"packages":[{"name":"opencv-js","version":"4.14.0","published":"2026-12-01","license":"Apache-2.0","homepage":"","purpose":"",
"files":[{"path":"opencv.js","url":"release:opencv-js-4.14.0-1/opencv.js","sha256":"` + sha + `","size":5},
{"path":"LICENSE-emscripten","url":"release:opencv-js-4.14.0-1/LICENSE-emscripten","sha256":"` + sha + `","size":5}],
"includes":[` + include + `]}]}`
	}
	for include, ok := range map[string]bool{
		`{"name":"Emscripten","license":"MIT","homepage":"https://emscripten.org","path":"LICENSE-emscripten"}`: true,
		`{"name":"Emscripten","license":"MIT","homepage":"","path":"COPYRIGHT-musl"}`:                           false,
		`{"name":"","license":"MIT","homepage":"","path":"LICENSE-emscripten"}`:                                 false,
		`{"name":"Emscripten","license":"","homepage":"","path":"LICENSE-emscripten"}`:                          false,
		`{"name":"Emscripten","license":"MIT","homepage":"","path":"LICENSE-emscripten","x":1}`:                 false,
	} {
		_, err := Parse([]byte(manifest(include)))
		if (err == nil) != ok {
			t.Errorf("%s: err = %v, want ok = %v", include, err, ok)
		}
	}
}

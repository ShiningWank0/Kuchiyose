package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kuchiyose/internal/web/thirdparty"
)

func writeManifest(t *testing.T, dir, url, sha string) string {
	t.Helper()
	m := fmt.Sprintf(`{"packages":[{"name":"demo","version":"1.2.3","published":"2026-01-01","license":"MIT",
"homepage":"https://example.com","purpose":"test","files":[{"path":"dist/a.js","url":%q,"sha256":%q,"size":5}]}]}`, url, sha)
	p := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(p, []byte(m), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func hexSum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// テストでは https の偽のサーバーを使う(一覧は https の URL しか受け付けない)。
func server(t *testing.T, body string, hits *int) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits++
		if r.URL.Path != "/npm/demo@1.2.3/dist/a.js" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFetchVerifiesAndSkips(t *testing.T) {
	hits := 0
	srv := server(t, "hello", &hits)
	dir := t.TempDir()
	m := writeManifest(t, dir, srv.URL+"/npm/demo@1.2.3/dist/a.js", hexSum("hello"))
	out := filepath.Join(dir, "out")
	var log strings.Builder
	if err := run(context.Background(), srv.Client(), m, out, "", &log); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(out, "demo", "dist", "a.js"))
	if err != nil || string(got) != "hello" {
		t.Fatalf("file = %q, %v", got, err)
	}
	// 2 回目は、置いてあるファイルのハッシュが合うので取りにいかない。
	if err := run(context.Background(), srv.Client(), m, out, "", &log); err != nil || hits != 1 {
		t.Fatalf("hits = %d, err = %v", hits, err)
	}
	// 置いてあるファイルが違えば取り直す。
	os.WriteFile(filepath.Join(out, "demo", "dist", "a.js"), []byte("tampered"), 0o644)
	if err := run(context.Background(), srv.Client(), m, out, "", &log); err != nil || hits != 2 {
		t.Fatalf("hits = %d, err = %v", hits, err)
	}
}

func TestFetchStopsOnMismatch(t *testing.T) {
	hits := 0
	srv := server(t, "evil!", &hits)
	dir := t.TempDir()
	m := writeManifest(t, dir, srv.URL+"/npm/demo@1.2.3/dist/a.js", hexSum("hello"))
	out := filepath.Join(dir, "out")
	err := run(context.Background(), srv.Client(), m, out, "", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "demo", "dist", "a.js")); !os.IsNotExist(err) {
		t.Error("left a file behind")
	}
	// ハッシュが合わないときは問い合わせ直さない。
	if hits != 1 {
		t.Errorf("hits = %d, want 1", hits)
	}
}

func TestFetchStopsOnHTTPError(t *testing.T) {
	hits := 0
	srv := server(t, "hello", &hits)
	dir := t.TempDir()
	m := writeManifest(t, dir, srv.URL+"/npm/demo@1.2.3/dist/missing.js", hexSum("hello"))
	if err := run(context.Background(), srv.Client(), m, filepath.Join(dir, "out"), "", io.Discard); err == nil {
		t.Fatal("404 accepted")
	}
	// 4xx は問い合わせ直さない。
	if hits != 1 {
		t.Errorf("hits = %d, want 1", hits)
	}
}

// shortWaits は、問い合わせ直すまでの待ち時間をテストのあいだだけ短くする。
func shortWaits(t *testing.T) {
	t.Helper()
	saved := retryWaits
	retryWaits = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	t.Cleanup(func() { retryWaits = saved })
}

// flaky は、最初の fails 回は status を返し、そのあとは body を返す偽のサーバー。
func flaky(t *testing.T, fails, status int, body string, hits *int) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits++
		if *hits <= fails {
			http.Error(w, "unavailable", status)
			return
		}
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFetchRetriesOn5xx(t *testing.T) {
	shortWaits(t)
	hits := 0
	srv := flaky(t, 1, http.StatusServiceUnavailable, "hello", &hits)
	dir := t.TempDir()
	m := writeManifest(t, dir, srv.URL+"/npm/demo@1.2.3/dist/a.js", hexSum("hello"))
	var log strings.Builder
	if err := run(context.Background(), srv.Client(), m, filepath.Join(dir, "out"), "", &log); err != nil {
		t.Fatal(err)
	}
	if hits != 2 || !strings.Contains(log.String(), "retry ") {
		t.Errorf("hits = %d, log = %q", hits, log.String())
	}
}

func TestFetchGivesUpAfterRetries(t *testing.T) {
	shortWaits(t)
	hits := 0
	srv := flaky(t, 100, http.StatusBadGateway, "hello", &hits)
	dir := t.TempDir()
	m := writeManifest(t, dir, srv.URL+"/npm/demo@1.2.3/dist/a.js", hexSum("hello"))
	err := run(context.Background(), srv.Client(), m, filepath.Join(dir, "out"), "", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "status 502") {
		t.Fatalf("err = %v", err)
	}
	if want := 1 + len(retryWaits); hits != want {
		t.Errorf("hits = %d, want %d", hits, want)
	}
}

func TestFetchRetriesWhenUnreachable(t *testing.T) {
	shortWaits(t)
	hits := 0
	srv := flaky(t, 0, 0, "hello", &hits)
	url := srv.URL + "/npm/demo@1.2.3/dist/a.js"
	client := srv.Client()
	srv.Close() // つながらない
	dir := t.TempDir()
	m := writeManifest(t, dir, url, hexSum("hello"))
	var log strings.Builder
	if err := run(context.Background(), client, m, filepath.Join(dir, "out"), "", &log); err == nil {
		t.Fatal("unreachable server accepted")
	}
	if n := strings.Count(log.String(), "retry "); n != len(retryWaits) {
		t.Errorf("retries = %d, want %d\n%s", n, len(retryWaits), log.String())
	}
}

// release:<タグ>/<ファイル> は、渡したリポジトリのリリースから取り、中身は SHA-256 で確かめる。
// リポジトリを渡さなければ、何も取らずに止まる。
func TestFetchFromRelease(t *testing.T) {
	var paths []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path != "/alice/books/releases/download/opencv-js-4.14.0-1/opencv.js" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, "cv!")
	}))
	t.Cleanup(srv.Close)
	old := releaseBase
	releaseBase = srv.URL
	t.Cleanup(func() { releaseBase = old })

	dir := t.TempDir()
	m := filepath.Join(dir, "manifest.json")
	os.WriteFile(m, []byte(`{"packages":[{"name":"opencv-js","version":"4.14.0","published":"2026-12-01","license":"Apache-2.0",
"homepage":"","purpose":"","files":[{"path":"opencv.js","url":"release:opencv-js-4.14.0-1/opencv.js","sha256":"`+hexSum("cv!")+`","size":3}]}]}`), 0o644)
	out := filepath.Join(dir, "out")

	err := run(context.Background(), srv.Client(), m, out, "", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "-release-repo") || len(paths) != 0 {
		t.Fatalf("without a repository: err = %v, requests = %v", err, paths)
	}
	if err := run(context.Background(), srv.Client(), m, out, "alice/books", io.Discard); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(out, "opencv-js", "opencv.js")); err != nil || string(got) != "cv!" {
		t.Fatalf("file = %q, %v", got, err)
	}
}

func TestRepoManifestParses(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "internal", "web", "thirdparty", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseForTest(data); err != nil {
		t.Fatal(err)
	}
}

func parseForTest(data []byte) (any, error) { return thirdparty.Parse(data) }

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
	if err := run(context.Background(), srv.Client(), m, out, &log); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(out, "demo", "dist", "a.js"))
	if err != nil || string(got) != "hello" {
		t.Fatalf("file = %q, %v", got, err)
	}
	// 2 回目は、置いてあるファイルのハッシュが合うので取りにいかない。
	if err := run(context.Background(), srv.Client(), m, out, &log); err != nil || hits != 1 {
		t.Fatalf("hits = %d, err = %v", hits, err)
	}
	// 置いてあるファイルが違えば取り直す。
	os.WriteFile(filepath.Join(out, "demo", "dist", "a.js"), []byte("tampered"), 0o644)
	if err := run(context.Background(), srv.Client(), m, out, &log); err != nil || hits != 2 {
		t.Fatalf("hits = %d, err = %v", hits, err)
	}
}

func TestFetchStopsOnMismatch(t *testing.T) {
	hits := 0
	srv := server(t, "evil!", &hits)
	dir := t.TempDir()
	m := writeManifest(t, dir, srv.URL+"/npm/demo@1.2.3/dist/a.js", hexSum("hello"))
	out := filepath.Join(dir, "out")
	err := run(context.Background(), srv.Client(), m, out, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "demo", "dist", "a.js")); !os.IsNotExist(err) {
		t.Error("left a file behind")
	}
}

func TestFetchStopsOnHTTPError(t *testing.T) {
	hits := 0
	srv := server(t, "hello", &hits)
	dir := t.TempDir()
	m := writeManifest(t, dir, srv.URL+"/npm/demo@1.2.3/dist/missing.js", hexSum("hello"))
	if err := run(context.Background(), srv.Client(), m, filepath.Join(dir, "out"), io.Discard); err == nil {
		t.Fatal("404 accepted")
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

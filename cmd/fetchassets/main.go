// fetchassets は、Web の外の部品(internal/web/thirdparty/manifest.json)を取ってきて、SHA-256 を確かめて置く。
// 1 つでも合わなければ、何も残さずに止まる(AGENTS.md の 3)。コンテナのビルドで go build の前に流す。
//
//	go run ./cmd/fetchassets
//
// 既に置いてあるファイルは、ハッシュが合えば取り直さない。合わなければ取り直す。
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"kuchiyose/internal/web/thirdparty"
)

// 1 つのファイルの大きさの上限(OpenCV.js の WebAssembly を足しても収まる大きさ)。
const maxFileBytes = 32 << 20

func main() {
	manifest := flag.String("manifest", "internal/web/thirdparty/manifest.json", "the list of files")
	dir := flag.String("dir", "internal/web/thirdparty", "where to put the files")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	client := &http.Client{Timeout: 2 * time.Minute}
	if err := run(ctx, client, *manifest, *dir, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "fetchassets:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, client *http.Client, manifestPath, dir string, log io.Writer) error {
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}
	m, err := thirdparty.Parse(data)
	if err != nil {
		return err
	}
	for _, p := range m.Packages {
		for _, f := range p.Files {
			dest := filepath.Join(dir, filepath.FromSlash(p.Dest(f)))
			if have, err := os.ReadFile(dest); err == nil && sum(have) == f.SHA256 {
				fmt.Fprintf(log, "ok    %s@%s %s\n", p.Name, p.Version, f.Path)
				continue
			}
			body, err := fetch(ctx, client, f.URL)
			if err != nil {
				return fmt.Errorf("%s: %w", f.URL, err)
			}
			if got := sum(body); got != f.SHA256 {
				return fmt.Errorf("%s: sha256 mismatch: got %s, want %s", f.URL, got, f.SHA256)
			}
			if err := writeFile(dest, body); err != nil {
				return err
			}
			fmt.Fprintf(log, "fetch %s@%s %s (%d bytes)\n", p.Name, p.Version, f.Path, len(body))
		}
	}
	return nil
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func fetch(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "kuchiyose-build")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxFileBytes {
		return nil, errors.New("too large")
	}
	return body, nil
}

// writeFile は、確かめた中身を一時的な名前で書いてから置き換える(途中で止まっても半端なファイルを残さない)。
func writeFile(dest string, body []byte) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".fetch-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dest)
}

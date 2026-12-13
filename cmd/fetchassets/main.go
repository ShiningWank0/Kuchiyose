// fetchassets は、Web の外の部品(internal/web/thirdparty/manifest.json)を取ってきて、SHA-256 を確かめて置く。
// 1 つでも合わなければ、何も残さずに止まる(AGENTS.md の 3)。コンテナのビルドで go build の前に流す。
//
//	go run ./cmd/fetchassets [-release-repo <持ち主>/<名前>]
//
// 一覧の url が release:<タグ>/<ファイル> のものは、このリポジトリの GitHub のリリースから取る。
// リポジトリは -release-repo か、環境変数 GITHUB_REPOSITORY(GitHub Actions が入れる)で渡す。
// どちらも無ければ止まる(一覧にリポジトリの名前は書かない)。どこから取っても、中身は SHA-256 で確かめる。
//
// 既に置いてあるファイルは、ハッシュが合えば取り直さない。合わなければ取り直す。
//
// つながらない・時間切れ・5xx のときだけ、間をおいて問い合わせ直す(retryWaits)。
// ハッシュが合わないとき・4xx のときは問い合わせ直さずにすぐ止める
// (合わないものを取り直して通すことにならないように)。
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

// releaseBase は、release: の url を取りにいく先(テストでは偽のサーバーにする)。
var releaseBase = "https://github.com"

// 1 つのファイルの大きさの上限(OpenCV.js の WebAssembly を足しても収まる大きさ)。
const maxFileBytes = 32 << 20

// retryWaits は、問い合わせ直すまでに待つ時間。問い合わせ直すのは len(retryWaits) 回まで
// (最初の 1 回と合わせて 4 回)。CI のビルドで、一時的に IPv6 につながらない・CDN が 5xx を返す、
// といったことで止まらないようにする。テストでは短くする。
var retryWaits = []time.Duration{1 * time.Second, 2 * time.Second, 4 * time.Second}

// retryableError は、問い合わせ直してよい失敗(つながらない・時間切れ・5xx・途中で切れた)。
type retryableError struct{ err error }

func (e retryableError) Error() string { return e.err.Error() }
func (e retryableError) Unwrap() error { return e.err }

func main() {
	manifest := flag.String("manifest", "internal/web/thirdparty/manifest.json", "the list of files")
	dir := flag.String("dir", "internal/web/thirdparty", "where to put the files")
	releaseRepo := flag.String("release-repo", "", "the repository (owner/name) whose releases hold the release: files (default $GITHUB_REPOSITORY)")
	flag.Parse()
	repo := *releaseRepo
	if repo == "" {
		repo = os.Getenv("GITHUB_REPOSITORY")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	client := &http.Client{Timeout: 2 * time.Minute}
	if err := run(ctx, client, *manifest, *dir, repo, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "fetchassets:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, client *http.Client, manifestPath, dir, repo string, log io.Writer) error {
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}
	m, err := thirdparty.Parse(data)
	if err != nil {
		return err
	}
	// 取りにいく前に、全部の url を直しておく(リポジトリが無いときに、途中まで取ってから止まらないように)。
	urls := map[string]string{}
	for _, p := range m.Packages {
		for _, f := range p.Files {
			u, err := thirdparty.ResolveURL(f.URL, repo, releaseBase)
			if err != nil {
				return fmt.Errorf("%s: %w", p.Name, err)
			}
			urls[p.Dest(f)] = u
		}
	}
	for _, p := range m.Packages {
		for _, f := range p.Files {
			url := urls[p.Dest(f)]
			dest := filepath.Join(dir, filepath.FromSlash(p.Dest(f)))
			if have, err := os.ReadFile(dest); err == nil && sum(have) == f.SHA256 {
				fmt.Fprintf(log, "ok    %s@%s %s\n", p.Name, p.Version, f.Path)
				continue
			}
			body, err := fetchWithRetry(ctx, client, url, log)
			if err != nil {
				return fmt.Errorf("%s: %w", url, err)
			}
			if got := sum(body); got != f.SHA256 {
				return fmt.Errorf("%s: sha256 mismatch: got %s, want %s", url, got, f.SHA256)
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

// fetchWithRetry は、url を取る。問い合わせ直してよい失敗のときだけ、retryWaits のとおりに待って問い合わせ直す。
// 中身のハッシュはここでは見ない(合わないときは呼んだ側がすぐ止める)。
func fetchWithRetry(ctx context.Context, client *http.Client, url string, log io.Writer) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		body, err := fetch(ctx, client, url)
		var re retryableError
		if err == nil || !errors.As(err, &re) || attempt >= len(retryWaits) || ctx.Err() != nil {
			return body, err
		}
		wait := retryWaits[attempt]
		fmt.Fprintf(log, "retry %s in %s: %v\n", url, wait, err)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		case <-t.C:
		}
	}
}

func fetch(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "kuchiyose-build")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		return nil, retryableError{err} // つながらない・時間切れ
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return nil, retryableError{fmt.Errorf("status %d", resp.StatusCode)}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFileBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		return nil, retryableError{err} // 途中で切れた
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

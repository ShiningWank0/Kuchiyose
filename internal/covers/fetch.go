package covers

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"kuchiyose/internal/sources"
)

// 表紙を取ってくるときの上限。表紙の URL は情報源の応答に入っていたもので、Web の部品の一覧(manifest)の外にある。
// そのため、取り先は情報源が返した URL だけにし(呼ぶ側の決まり)、ここで https だけ・大きさ・時間・リダイレクトを抑える。
const (
	// MaxDownloadBytes は、取ってくる画像の大きさの上限。情報源の表紙は数十〜数百 KB。
	MaxDownloadBytes = 5 << 20
	// FetchTimeout は、1 枚を取る(つなぐ・リダイレクト・読み終える)時間の上限。
	FetchTimeout = 20 * time.Second
	// MaxRedirects は、たどるリダイレクトの回数の上限(Open Library の表紙は、保存先へ 1〜2 回リダイレクトする)。
	MaxRedirects = 3
	// FetchInterval は、表紙を取り始める間隔(§5.2: 情報源ごとに 1 秒に 1 回まで)。
	// 取り先のホストに関係なく 1 つの間隔にする(ホストごとの表を持たないので、覚える数が増えない)。
	FetchInterval = time.Second
)

var (
	// ErrBadURL は、取れない URL(https でない・ホストが無い・利用者の情報が入っている)。
	ErrBadURL = errors.New("covers: URL must be https")
	// ErrForbiddenAddress は、取り先が内側のアドレス(ループバック・プライベートなど)であること。
	ErrForbiddenAddress = errors.New("covers: address is not public")
	// ErrNotFound は、取り先に表紙が無い(404・410)こと。
	ErrNotFound = errors.New("covers: no cover at URL")
)

// FetcherOptions は、Fetcher の設定。
type FetcherOptions struct {
	// 取るときの User-Agent。個人を特定しないアプリの名前と版にする(§5.3)。既定は "kuchiyose"。
	UserAgent string
	// テスト用: 内側のアドレス(httptest のサーバー)への接続を許す。
	AllowPrivate bool
	// テスト用: 信じる証明書(httptest の TLS のサーバーの証明書)。nil ならシステムのもの。
	RootCAs *x509.CertPool
	// テスト用: 取り始める間隔。0 なら FetchInterval。
	Interval time.Duration
}

// Fetcher は、表紙の URL から画像を取り、書き直した JPEG にする。複数のゴルーチンから使ってよい。
type Fetcher struct {
	client    *http.Client
	userAgent string
	interval  time.Duration

	mu   sync.Mutex
	next time.Time
}

// NewFetcher は、Fetcher を作る。
func NewFetcher(o FetcherOptions) *Fetcher {
	if o.UserAgent == "" {
		o.UserAgent = "kuchiyose"
	}
	if o.Interval == 0 {
		o.Interval = FetchInterval
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	if !o.AllowPrivate {
		// 名前を引いた後の、実際につなぐアドレスで確かめる(名前が内側のアドレスを指す場合も断る)。
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil || !publicAddr(ip) {
				return fmt.Errorf("%w: %s", ErrForbiddenAddress, host)
			}
			return nil
		}
	}
	transport := &http.Transport{
		// 環境変数のプロキシは使わない(つなぐ先のアドレスを上で確かめるため)。
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		TLSClientConfig:       &tls.Config{RootCAs: o.RootCAs, MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		MaxIdleConns:          2,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	return &Fetcher{
		client: &http.Client{
			Transport: transport,
			Timeout:   FetchTimeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) > MaxRedirects {
					return fmt.Errorf("covers: more than %d redirects", MaxRedirects)
				}
				return checkURL(req.URL)
			},
		},
		userAgent: o.UserAgent,
		interval:  o.Interval,
	}
}

// publicAddr は、ip が外のアドレスかを返す。
func publicAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsValid() && ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() &&
		!ip.IsLinkLocalUnicast() && !sharedAddressSpace.Contains(ip)
}

// sharedAddressSpace は、通信事業者の内側のアドレス(RFC 6598)。IsPrivate に入らないので別に断る。
var sharedAddressSpace = netip.MustParsePrefix("100.64.0.0/10")

func checkURL(u *url.URL) error {
	if u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ErrBadURL
	}
	return nil
}

// wait は、前に取り始めてから interval たつまで待つ。
func (f *Fetcher) wait(ctx context.Context) error {
	f.mu.Lock()
	now := time.Now()
	at := f.next
	if at.Before(now) {
		at = now
	}
	f.next = at.Add(f.interval)
	f.mu.Unlock()
	d := time.Until(at)
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Fetch は、rawURL の画像を取り、書き直した JPEG を返す。
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, ErrBadURL
	}
	if err := checkURL(u); err != nil {
		return nil, err
	}
	if err := f.wait(ctx); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", f.userAgent)
	req.Header.Set("Accept", "image/jpeg, image/png")
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return nil, ErrNotFound
	case resp.StatusCode != http.StatusOK:
		return nil, &sources.StatusError{Code: resp.StatusCode}
	case resp.ContentLength > MaxDownloadBytes:
		return nil, ErrTooLarge
	}
	return Process(ctx, resp.Body, MaxDownloadBytes)
}

// SourceOf は、情報源の表紙の URL から、情報源の名前(books.cover_source に入れる)を返す。
func SourceOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "web"
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case host == "openbd.jp" || strings.HasSuffix(host, ".openbd.jp"):
		return sources.OpenBD
	case host == "openlibrary.org" || strings.HasSuffix(host, ".openlibrary.org"):
		return sources.OpenLibrary
	}
	return "web"
}

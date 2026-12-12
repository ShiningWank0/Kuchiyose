package sources

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// 問い合わせの間隔(§5.2: 情報源ごとに 1 秒に 1 回まで)。前の問い合わせを始めてから、次を始めるまでの最短の時間。
const (
	// NDL は 1 秒に 1 回でも、ときどき 429 を返す(§5.2)ので、それより遅くする。
	NDLInterval = 2 * time.Second
	// openBD は回数の目安を示していないので、§5.2 の上限どおり。
	OpenBDInterval = time.Second
	// Open Library は、連絡先を名乗らない利用で 1 秒に 1 回ほどが目安。連絡先(メールアドレス)は送らない(§5.3)。
	OpenLibraryInterval = time.Second
)

// 応答の大きさの上限。これを超える応答は読まずに失敗にする(途中で切って読むと、壊れた値を使うおそれがあるため)。
// 上限ぶんは一度にメモリーに読むので、1 回の問い合わせで増えるメモリーはこの大きさまで。
const (
	// NDL の SRU の応答は 1 件に目次・所蔵館の一覧が入り、1 件で数十 KB になることがある。
	// 書名で探すときは SearchMaxRecords 件まで取るので、余裕を見て 4 MiB。
	NDLMaxBytes = 4 << 20
	// openBD は 1 回に ISBN 1 つしか引かない。1 冊の応答は数 KB〜数十 KB。
	OpenBDMaxBytes = 1 << 20
	// Open Library の 1 冊の応答・書名の検索(SearchMaxRecords 件・項目を絞ったもの)は数 KB〜数十 KB。
	OpenLibraryMaxBytes = 1 << 20
)

// SearchMaxRecords は、書名で探すときに取る件数の上限。
const SearchMaxRecords = 20

const (
	// RequestTimeout は、1 回の問い合わせ(つなぐ・送る・応答を読み終える)の時間切れ。
	RequestTimeout = 15 * time.Second
	// DefaultRetryWait は、429 のときに待つ時間の最初の値。問い合わせ直すたびに 2 倍にする。
	DefaultRetryWait = 5 * time.Second
	// MaxRetries は、429 のときに問い合わせ直す回数の上限。
	MaxRetries = 3
	// MaxRetryWait は、1 回に待つ時間の上限(Retry-After がこれより長くても、ここまでで諦める)。
	// 待つのは合わせて最大 MaxRetries × MaxRetryWait。
	MaxRetryWait = 60 * time.Second
)

// ErrTooLarge は、応答が大きさの上限を超えたこと。
var ErrTooLarge = errors.New("sources: response too large")

// ErrThrottled は、429 が続き、問い合わせ直す回数の上限に達したこと。
var ErrThrottled = errors.New("sources: too many requests")

// StatusError は、成功でない HTTP の応答。
type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("sources: HTTP %d", e.Code) }

// limiter は、問い合わせを始める間隔を interval 以上にする。複数のゴルーチンから使ってよい。
type limiter struct {
	interval time.Duration
	mu       sync.Mutex
	next     time.Time
}

func newLimiter(interval time.Duration) *limiter { return &limiter{interval: interval} }

// wait は、自分の番が来るまで待つ。ctx が終わったら待たずに返す。
func (l *limiter) wait(ctx context.Context) error {
	l.mu.Lock()
	now := time.Now()
	at := l.next
	if at.Before(now) {
		at = now
	}
	l.next = at.Add(l.interval)
	l.mu.Unlock()
	return sleep(ctx, time.Until(at))
}

// delay は、次に始められる時刻を d だけ後にする(429 のとき、他の問い合わせも待たせる)。
func (l *limiter) delay(d time.Duration) {
	l.mu.Lock()
	if t := time.Now().Add(d); t.After(l.next) {
		l.next = t
	}
	l.mu.Unlock()
}

func sleep(ctx context.Context, d time.Duration) error {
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

// fetcher は、1 つの情報源への GET。間隔・大きさの上限・429 の問い合わせ直しを受け持つ。
type fetcher struct {
	client    *http.Client
	userAgent string
	maxBytes  int64
	limiter   *limiter
	retryWait time.Duration
	// throttled は、応答が 429 にあたるかを決める。nil なら HTTP の 429 だけ。
	throttled func(status int, body []byte) bool
}

// get は、url を取り、成功(2xx)の応答の中身と Content-Type を返す。
func (f *fetcher) get(ctx context.Context, url, accept string) ([]byte, string, error) {
	wait := f.retryWait
	for attempt := 0; ; attempt++ {
		if err := f.limiter.wait(ctx); err != nil {
			return nil, "", err
		}
		body, ct, status, retryAfter, err := f.once(ctx, url, accept)
		if err != nil {
			return nil, "", err
		}
		isThrottled := status == http.StatusTooManyRequests
		if f.throttled != nil {
			isThrottled = f.throttled(status, body)
		}
		if !isThrottled {
			if status < 200 || status > 299 {
				return nil, "", &StatusError{Code: status}
			}
			return body, ct, nil
		}
		if attempt >= MaxRetries {
			return nil, "", ErrThrottled
		}
		d := wait
		if retryAfter > 0 {
			d = retryAfter
		}
		if d > MaxRetryWait {
			return nil, "", ErrThrottled
		}
		f.limiter.delay(d)
		wait *= 2
	}
}

// once は、1 回だけ問い合わせる。
func (f *fetcher) once(ctx context.Context, url, accept string) (body []byte, ct string, status int, retryAfter time.Duration, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", 0, 0, err
	}
	req.Header.Set("User-Agent", f.userAgent)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, "", 0, 0, err
	}
	defer resp.Body.Close()
	if resp.ContentLength > f.maxBytes {
		return nil, "", 0, 0, ErrTooLarge
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, f.maxBytes+1))
	if err != nil {
		return nil, "", 0, 0, err
	}
	if int64(len(body)) > f.maxBytes {
		return nil, "", 0, 0, ErrTooLarge
	}
	if s := resp.Header.Get("Retry-After"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			retryAfter = time.Duration(n) * time.Second
		}
	}
	return body, resp.Header.Get("Content-Type"), resp.StatusCode, retryAfter, nil
}

// ndlThrottled は、NDL の 429。HTTP の 429 のほか、本文が <error><code>429</code> の XML のときも 429 とみなす。
func ndlThrottled(status int, body []byte) bool {
	if status == http.StatusTooManyRequests {
		return true
	}
	head := body[:min(len(body), 512)]
	return bytes.Contains(head, []byte("<error>")) && bytes.Contains(head, []byte("<code>429</code>"))
}

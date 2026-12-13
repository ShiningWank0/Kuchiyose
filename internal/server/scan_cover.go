package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"kuchiyose/internal/covers"
	"kuchiyose/internal/isbn"
)

// まだ登録していない本(スキャンした本)の表紙(§8 の 2)。
//
//	GET /api/check/cover?isbn=<ISBN> … 情報源の表紙(書き直した JPEG)。無ければ 404
//
// 取り先は、登録した本の表紙を取るときと同じ(sources.Client.CoverURLs: 少し前に引いた結果の表紙と、
// Open Library の ISBN の表紙)。取るのも同じ covers.Fetcher(https だけ・外のアドレスだけ・大きさと時間の上限・
// 取り始める間隔)。画像はこのサーバーから配るので、CSP の img-src は 'self' のまま。

// CoverFetcher は、表紙の URL から、書き直した JPEG を取ってくる。*covers.Fetcher が満たす。
type CoverFetcher interface {
	Fetch(ctx context.Context, url string) ([]byte, error)
}

// 覚えておく表紙の上限。上限を超えたら、古く使ったものから捨てる(上限なしに溜めない)。
const (
	// scanCoverMaxEntries は、覚える ISBN の数(表紙の無かった ISBN も 1 つと数える)。
	scanCoverMaxEntries = 32
	// scanCoverMaxBytes は、覚える画像の合わせた大きさ。書き直した表紙は 1 枚およそ 100KB。
	scanCoverMaxBytes = 4 << 20
	// scanCoverTTL は、取れた表紙を覚えておく時間。
	scanCoverTTL = time.Hour
	// scanCoverMissTTL は、表紙が無かった(取れなかった)ことを覚えておく時間。同じ本を続けて読んだときに取りに行かない。
	scanCoverMissTTL = 10 * time.Minute
	// scanCoverTimeout は、1 回の要求で候補を順に試す時間の上限(1 枚ずつの上限は covers.FetchTimeout)。
	scanCoverTimeout = 30 * time.Second
)

// scanCoverPath は、ISBN code の表紙の道(record の cover_url・スキャンの札の画像)。
func scanCoverPath(code string) string {
	return "/api/check/cover?isbn=" + url.QueryEscape(code)
}

type scanCoverEntry struct {
	data    []byte // nil なら表紙が無い
	expires time.Time
	used    time.Time
}

// scanCoverCache は、スキャンした本の表紙を、数と大きさの上限の中で覚える。
type scanCoverCache struct {
	mu       sync.Mutex
	entries  map[string]*scanCoverEntry
	bytes    int
	inflight map[string]chan struct{} // 取っている最中の ISBN(同じ ISBN を同時に 2 回取らない)
}

func newScanCoverCache() *scanCoverCache {
	return &scanCoverCache{entries: map[string]*scanCoverEntry{}, inflight: map[string]chan struct{}{}}
}

// get は、覚えている表紙を返す。ok が false なら覚えていない(または古い)。
func (c *scanCoverCache) get(code string, now time.Time) (data []byte, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[code]
	if e == nil {
		return nil, false
	}
	if !now.Before(e.expires) {
		c.remove(code)
		return nil, false
	}
	e.used = now
	return e.data, true
}

// put は、表紙を覚える(data が nil なら「無い」を覚える)。上限を超える分は、古く使ったものから捨てる。
func (c *scanCoverCache) put(code string, data []byte, now time.Time) {
	if len(data) > scanCoverMaxBytes {
		return
	}
	ttl := scanCoverTTL
	if data == nil {
		ttl = scanCoverMissTTL
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.remove(code)
	for len(c.entries) >= scanCoverMaxEntries || (len(c.entries) > 0 && c.bytes+len(data) > scanCoverMaxBytes) {
		oldest, at := "", time.Time{}
		for k, e := range c.entries {
			if oldest == "" || e.used.Before(at) {
				oldest, at = k, e.used
			}
		}
		c.remove(oldest)
	}
	c.entries[code] = &scanCoverEntry{data: data, expires: now.Add(ttl), used: now}
	c.bytes += len(data)
}

func (c *scanCoverCache) remove(code string) {
	if e := c.entries[code]; e != nil {
		c.bytes -= len(e.data)
		delete(c.entries, code)
	}
}

// begin は、code を取り始めてよいかを返す。ほかの要求が取っている最中なら、その終わりを待つ chan を返す。
func (c *scanCoverCache) begin(code string) (wait chan struct{}, mine bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ch, ok := c.inflight[code]; ok {
		return ch, false
	}
	ch := make(chan struct{})
	c.inflight[code] = ch
	return ch, true
}

func (c *scanCoverCache) end(code string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ch, ok := c.inflight[code]; ok {
		close(ch)
		delete(c.inflight, code)
	}
}

// scanCoversEnabled は、スキャンした本の表紙を取れる設定か(情報源と表紙の取り込みの両方がある)。
func (s *Server) scanCoversEnabled() bool {
	return s.src != nil && s.coverFetch != nil
}

// scanCoverURL は、ISBN code の表紙の道。表紙を取らない設定なら空。
func (s *Server) scanCoverURL(code string) string {
	if !s.scanCoversEnabled() {
		return ""
	}
	return scanCoverPath(code)
}

// handleScanCover は、まだ登録していない本の表紙を、情報源から取って配る(§8 の 2)。
func (s *Server) handleScanCover(w http.ResponseWriter, r *http.Request) {
	code, err := isbn.Parse(r.URL.Query().Get("isbn"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": isbnMessage(err), "code": isbnErrorCode(err)})
		return
	}
	if !s.scanCoversEnabled() {
		writeError(w, http.StatusNotFound, "no cover")
		return
	}
	data, err := s.scanCover(r.Context(), code)
	if err != nil {
		return // 要求が止められた
	}
	if data == nil {
		w.Header().Set("Cache-Control", "private, max-age="+strconv.Itoa(int(scanCoverMissTTL.Seconds())))
		writeError(w, http.StatusNotFound, "no cover")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "private, max-age="+strconv.Itoa(int(scanCoverTTL.Seconds())))
	_, _ = w.Write(data)
}

// scanCover は、ISBN code の表紙を、覚えていればそれを、無ければ候補の URL を順に試して返す。
// 表紙が無ければ nil(err も nil)。err は、要求 parent が止められたときだけ。
func (s *Server) scanCover(parent context.Context, code string) ([]byte, error) {
	ctx := parent
	for {
		if data, ok := s.scanCovers.get(code, s.now()); ok {
			return data, nil
		}
		wait, mine := s.scanCovers.begin(code)
		if mine {
			break
		}
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	defer s.scanCovers.end(code)

	ctx, cancel := context.WithTimeout(parent, scanCoverTimeout)
	defer cancel()
	rec, _ := s.storedRecord(ctx, code)
	failed := false
	for _, u := range s.src.CoverURLs(code, rec) {
		data, err := s.coverFetch.Fetch(ctx, u)
		if err == nil {
			s.scanCovers.put(code, data, s.now())
			return data, nil
		}
		if ctx.Err() != nil {
			break
		}
		if !errors.Is(err, covers.ErrNotFound) && !covers.IsBadImage(err) {
			failed = true
			s.log.Warn("scan cover: fetch", "source", covers.SourceOf(u), "err", err)
		}
	}
	if err := parent.Err(); err != nil {
		return nil, err
	}
	if failed || ctx.Err() != nil {
		// 情報源の不調・時間切れかもしれないので「無い」とは覚えない。
		return nil, nil
	}
	s.scanCovers.put(code, nil, s.now())
	return nil, nil
}

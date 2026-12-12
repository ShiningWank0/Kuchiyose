// Package ratelimit は、送り元ごとの回数の制限を持つ。
// 認証なしで通すパス(§19.7)に使う。
package ratelimit

import (
	"container/list"
	"sync"
	"time"
)

// DefaultMaxEntries は、覚えておく送り元の数の上限。
//
// 1 つの送り元に要るのは、鍵の文字列(IPv6 の /64 でも 50 バイトほど)・最大 Limit 個の時刻
// (10 回なら 80 バイト)・map と list の分を合わせて、多めに見て 300 バイトほど。
// 4096 個でも 1.2MB ほどで、仕様のサーバーのメモリーの目標(待機時 50MB 以下、§23)に響かない。
// 1 人で使うアプリで、正しく使う送り元は数個なので、上限に届くのは多くの送り元から来たときだけ。
// 届いたら、一番長く来ていない送り元から捨てる。捨てられた送り元は回数が 0 からになるが、
// このパスが返すのは公開してよい確かめの値だけで、送り元をいくらでも替えられる相手は
// 送り元ごとの制限ではもともと止められないので、メモリーが増え続けないことを優先する。
const DefaultMaxEntries = 4096

// Limiter は、鍵(送り元)ごとに、Window の間に Limit 回までを許す。
// 時刻を並べて持つ方式なので、どの Window の長さの区間でも Limit 回を超えない。
// 覚えておく鍵の数は MaxEntries までで、超えたら一番長く使われていない鍵を捨てる。
type Limiter struct {
	limit      int
	window     time.Duration
	maxEntries int
	now        func() time.Time

	mu      sync.Mutex
	entries map[string]*list.Element
	order   *list.List // 前ほど最近使った鍵
}

type entry struct {
	key  string
	hits []time.Time // 古い順。長さは limit まで
}

// New は Limiter を作る。maxEntries が 0 以下なら DefaultMaxEntries にする。
// now が nil なら time.Now を使う。
func New(limit int, window time.Duration, maxEntries int, now func() time.Time) *Limiter {
	if limit < 1 {
		panic("ratelimit: limit must be at least 1")
	}
	if maxEntries <= 0 {
		maxEntries = DefaultMaxEntries
	}
	if now == nil {
		now = time.Now
	}
	return &Limiter{
		limit:      limit,
		window:     window,
		maxEntries: maxEntries,
		now:        now,
		entries:    make(map[string]*list.Element),
		order:      list.New(),
	}
}

// Allow は、key の今回の 1 回を許すかを返す。許さないときは、次に許すまでの時間も返す。
func (l *Limiter) Allow(key string) (ok bool, retryAfter time.Duration) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	var e *entry
	if el, found := l.entries[key]; found {
		l.order.MoveToFront(el)
		e = el.Value.(*entry)
	} else {
		for l.order.Len() >= l.maxEntries {
			oldest := l.order.Back()
			l.order.Remove(oldest)
			delete(l.entries, oldest.Value.(*entry).key)
		}
		e = &entry{key: key, hits: make([]time.Time, 0, l.limit)}
		l.entries[key] = l.order.PushFront(e)
	}

	// 区間の外に出た時刻を捨てる。
	cut := 0
	for cut < len(e.hits) && !now.Before(e.hits[cut].Add(l.window)) {
		cut++
	}
	if cut > 0 {
		e.hits = append(e.hits[:0], e.hits[cut:]...)
	}

	if len(e.hits) >= l.limit {
		return false, e.hits[0].Add(l.window).Sub(now)
	}
	e.hits = append(e.hits, now)
	return true, 0
}

// Len は、今覚えている鍵の数を返す。
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.order.Len()
}

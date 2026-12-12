package ratelimit

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestLimitPerWindow(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	l := New(10, time.Minute, 0, c.now)

	for i := range 10 {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("request %d denied", i+1)
		}
		c.t = c.t.Add(time.Second)
	}
	ok, retry := l.Allow("a")
	if ok {
		t.Fatal("11th request allowed")
	}
	// 最初の 1 回は 10 秒前なので、あと 50 秒。
	if retry != 50*time.Second {
		t.Fatalf("retryAfter = %v, want 50s", retry)
	}
	// 別の送り元は別に数える。
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("other key denied")
	}

	// 最初の 1 回から 1 分たてば、1 回分あく。
	c.t = c.t.Add(50 * time.Second)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("denied after the window moved")
	}
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("sliding window allowed more than the limit")
	}
}

func TestTableIsBounded(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	l := New(10, time.Minute, 3, c.now)
	for _, k := range []string{"a", "b", "c"} {
		l.Allow(k)
	}
	l.Allow("a") // a を最近使ったことにする
	l.Allow("d") // 一番長く使っていない b が捨てられる
	if got := l.Len(); got != 3 {
		t.Fatalf("Len = %d, want 3", got)
	}
	if _, ok := l.entries["b"]; ok {
		t.Fatal("least recently used key was not evicted")
	}
	for _, k := range []string{"a", "c", "d"} {
		if _, ok := l.entries[k]; !ok {
			t.Fatalf("key %q evicted", k)
		}
	}
}

func TestDefaultTableBoundUnderManySources(t *testing.T) {
	l := New(10, time.Minute, 0, nil)
	for i := range DefaultMaxEntries * 5 {
		l.Allow(fmt.Sprintf("198.51.%d.%d", i/256, i%256))
	}
	if got := l.Len(); got != DefaultMaxEntries {
		t.Fatalf("Len = %d, want %d", got, DefaultMaxEntries)
	}
	if len(l.entries) != DefaultMaxEntries {
		t.Fatalf("map size = %d", len(l.entries))
	}
}

func TestConcurrent(t *testing.T) {
	l := New(10, time.Minute, 16, nil)
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := range 64 {
		wg.Go(func() {
			for range 20 {
				if ok, _ := l.Allow(fmt.Sprint("k", i%4)); ok {
					mu.Lock()
					allowed++
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	if allowed != 40 {
		t.Fatalf("allowed = %d, want 40 (4 keys x 10)", allowed)
	}
}

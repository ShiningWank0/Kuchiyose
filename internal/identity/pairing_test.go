package identity_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kuchiyose/internal/db"
	"kuchiyose/internal/identity"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newStore(t *testing.T) (*identity.PairingStore, *clock) {
	t.Helper()
	database, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	c := &clock{t: time.Date(2026, 12, 1, 4, 0, 0, 0, time.UTC)}
	return &identity.PairingStore{DB: database, Now: c.now}, c
}

func TestNewCode(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		code, err := identity.NewCode()
		if err != nil {
			t.Fatal(err)
		}
		if len(code) != identity.CodeLength {
			t.Fatalf("len(%q) = %d", code, len(code))
		}
		for _, r := range code {
			if !strings.ContainsRune(identity.CodeAlphabet, r) {
				t.Fatalf("%q has %q outside the alphabet", code, r)
			}
		}
		if seen[code] {
			t.Fatalf("duplicate code %q", code)
		}
		seen[code] = true
	}
}

func TestFormatCode(t *testing.T) {
	if got := identity.FormatCode("0123456789ABCDEFGHJK"); got != "0123-4567-89AB-CDEF-GHJK" {
		t.Errorf("FormatCode = %q", got)
	}
}

func TestPairingSingleUse(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)

	if _, ok, err := s.Active(ctx); err != nil || ok {
		t.Fatalf("Active before create: ok=%v err=%v", ok, err)
	}
	code, _, err := s.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Active(ctx)
	if err != nil || !ok || got != code {
		t.Fatalf("Active = %q, %v, %v", got, ok, err)
	}

	if err := s.Complete(ctx); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if err := s.Complete(ctx); !errors.Is(err, identity.ErrNoActiveCode) {
		t.Fatalf("second Complete = %v, want ErrNoActiveCode", err)
	}
	if _, ok, _ := s.Active(ctx); ok {
		t.Fatal("code still active after use")
	}
}

func TestPairingExpires(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t)
	_, exp, err := s.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := c.t.Add(10 * time.Minute); !exp.Equal(want) {
		t.Fatalf("expires = %v, want %v", exp, want)
	}

	c.t = exp.Add(-time.Millisecond)
	if _, ok, _ := s.Active(ctx); !ok {
		t.Fatal("expired too early")
	}
	c.t = exp
	if _, ok, _ := s.Active(ctx); ok {
		t.Fatal("still active at expiry")
	}
	if err := s.Complete(ctx); !errors.Is(err, identity.ErrNoActiveCode) {
		t.Fatalf("Complete after expiry = %v, want ErrNoActiveCode", err)
	}
}

func TestPairingOnlyOneActive(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	first, _, err := s.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := s.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("same code twice")
	}
	// 使用済みにするのは今有効な新しいコードで、前のコードはもう証明に使われない。
	if got, ok, err := s.Active(ctx); err != nil || !ok || got != second {
		t.Fatalf("Active = %q, %v, %v; want the second code", got, ok, err)
	}
	if err := s.Complete(ctx); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if err := s.Complete(ctx); !errors.Is(err, identity.ErrNoActiveCode) {
		t.Fatalf("second Complete = %v, want ErrNoActiveCode", err)
	}
	var n int
	if err := s.DB.QueryRow(`SELECT count(*) FROM pairing_codes`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows = %d, %v", n, err)
	}
}

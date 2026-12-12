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

func TestFormatAndNormalizeCode(t *testing.T) {
	const code = "0123456789ABCDEFGHJK"
	if got := identity.FormatCode(code); got != "0123-4567-89AB-CDEF-GHJK" {
		t.Errorf("FormatCode = %q", got)
	}
	for _, in := range []string{code, "0123-4567-89ab-cdef-ghjk", " 0123 4567 89AB CDEF GHJK "} {
		got, err := identity.NormalizeCode(in)
		if err != nil || got != code {
			t.Errorf("NormalizeCode(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "0123456789ABCDEFGHJ", "0123456789ABCDEFGHJKM", "0123456789ABCDEFGHJI", "0123456789ABCDEFGHJ０"} {
		if _, err := identity.NormalizeCode(in); !errors.Is(err, identity.ErrInvalidCode) {
			t.Errorf("NormalizeCode(%q) = %v, want ErrInvalidCode", in, err)
		}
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

	wrong := "0" + code[1:]
	if code[0] == '0' {
		wrong = "1" + code[1:]
	}
	if err := s.Complete(ctx, wrong); !errors.Is(err, identity.ErrCodeMismatch) {
		t.Fatalf("wrong code = %v, want ErrCodeMismatch", err)
	}
	// 違うコードを送っても、正しいコードはまだ使える。
	if err := s.Complete(ctx, identity.FormatCode(code)); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if err := s.Complete(ctx, code); !errors.Is(err, identity.ErrNoActiveCode) {
		t.Fatalf("second Complete = %v, want ErrNoActiveCode", err)
	}
	if _, ok, _ := s.Active(ctx); ok {
		t.Fatal("code still active after use")
	}
}

func TestPairingExpires(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t)
	code, exp, err := s.Create(ctx)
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
	if err := s.Complete(ctx, code); !errors.Is(err, identity.ErrNoActiveCode) {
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
	if err := s.Complete(ctx, first); !errors.Is(err, identity.ErrCodeMismatch) {
		t.Fatalf("old code = %v, want ErrCodeMismatch", err)
	}
	if err := s.Complete(ctx, second); err != nil {
		t.Fatalf("new code: %v", err)
	}
	var n int
	if err := s.DB.QueryRow(`SELECT count(*) FROM pairing_codes`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows = %d, %v", n, err)
	}
}

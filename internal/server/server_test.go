package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kuchiyose/internal/auth"
	"kuchiyose/internal/db"
	"kuchiyose/internal/identity"
)

const (
	origin    = "https://kuchiyose.example.com"
	proxyAddr = "10.0.0.2:40000"
	user      = "owner"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

type fixture struct {
	srv   *Server
	pub   []byte // 公開鍵の DER
	clock *clock
}

func newFixture(t *testing.T, publicOrigin string, opts ...func(*Options)) *fixture {
	t.Helper()
	database, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := identity.PublicKeyDER(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2026, 12, 1, 4, 0, 0, 0, time.UTC)}
	log := slog.New(slog.DiscardHandler)
	o := Options{
		DB:           database,
		Key:          priv,
		PublicOrigin: publicOrigin,
		Auth: auth.Config{
			TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24")},
			UserHeader:     "Remote-User",
			AllowedUser:    user,
		},
		Logger: log,
		Now:    c.now,
	}
	for _, f := range opts {
		f(&o)
	}
	srv := New(o)
	return &fixture{srv: srv, pub: pub, clock: c}
}

type req struct {
	method, target, body string
	remote               string
	headers              map[string]string
	noUser               bool
}

func (f *fixture) do(r req) *httptest.ResponseRecorder {
	if r.method == "" {
		r.method = http.MethodGet
	}
	if r.remote == "" {
		r.remote = proxyAddr
	}
	hr := httptest.NewRequest(r.method, r.target, strings.NewReader(r.body))
	hr.RemoteAddr = r.remote
	if !r.noUser {
		hr.Header.Set("Remote-User", user)
	}
	for k, v := range r.headers {
		if k == "Host" {
			hr.Host = v
			continue
		}
		hr.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	f.srv.ServeHTTP(w, hr)
	return w
}

func newNonce(t *testing.T) ([]byte, string) {
	t.Helper()
	b := make([]byte, 32)
	rand.Read(b)
	return b, identity.Encoding.EncodeToString(b)
}

func decodeIdentity(t *testing.T, w *httptest.ResponseRecorder) identityResponse {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", w.Code, w.Body.String())
	}
	var resp identityResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func b64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := identity.Encoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestIdentitySignature(t *testing.T) {
	f := newFixture(t, origin)
	nonce, n := newNonce(t)
	// Host が偽のサイトでも、署名するアドレスは設定した公開のオリジン。
	w := f.do(req{target: auth.PublicPath + "?nonce=" + n, noUser: true, remote: "192.0.2.9:1234",
		headers: map[string]string{"Host": "evil.example.net"}})
	resp := decodeIdentity(t, w)

	if resp.App != "kuchiyose" || resp.Protocol != 1 || resp.Origin != origin {
		t.Fatalf("resp = %+v", resp)
	}
	pub := b64(t, resp.PublicKey)
	if !bytes.Equal(pub, f.pub) {
		t.Fatal("public key differs")
	}
	sig := b64(t, resp.Signature)
	if !identity.Verify(pub, origin, nonce, sig) {
		t.Fatal("signature does not verify for the configured origin")
	}
	if identity.Verify(pub, "https://evil.example.net", nonce, sig) {
		t.Fatal("signature verifies for the Host header")
	}
	if resp.PairProof != "" {
		t.Fatal("pair proof without an active code")
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
}

func TestIdentityDisabledWithoutOrigin(t *testing.T) {
	f := newFixture(t, "")
	_, n := newNonce(t)
	if w := f.do(req{target: auth.PublicPath + "?nonce=" + n, noUser: true}); w.Code != http.StatusNotFound {
		t.Fatalf("identity: %d, want 404", w.Code)
	}
	if w := f.do(req{method: http.MethodPost, target: "/api/pair/codes"}); w.Code != http.StatusConflict {
		t.Fatalf("pair codes: %d, want 409", w.Code)
	}
	if w := f.do(req{method: http.MethodPost, target: "/api/pair/complete"}); w.Code != http.StatusConflict {
		t.Fatalf("pair complete: %d, want 409", w.Code)
	}
}

func TestIdentityRejectsBadRequests(t *testing.T) {
	f := newFixture(t, origin)
	_, n := newNonce(t)
	for _, target := range []string{
		auth.PublicPath,
		auth.PublicPath + "?nonce=",
		auth.PublicPath + "?nonce=short",
		auth.PublicPath + "?nonce=" + n + "&nonce=" + n,
		auth.PublicPath + "?nonce=" + n + "&x=1",
		auth.PublicPath + "?nonce=" + n + "%3D",
		auth.PublicPath + "?nonce=" + strings.Repeat("A", 200),
		auth.PublicPath + "?nonce=%zz",
	} {
		if w := f.do(req{target: target, noUser: true, remote: fmt.Sprintf("192.0.2.%d:1", len(target)%250)}); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", target, w.Code)
		}
	}
	if w := f.do(req{method: http.MethodPost, target: auth.PublicPath + "?nonce=" + n, noUser: true}); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d, want 405", w.Code)
	}
}

func TestIdentityRateLimit(t *testing.T) {
	f := newFixture(t, origin)
	_, n := newNonce(t)
	target := auth.PublicPath + "?nonce=" + n
	for i := range 10 {
		if w := f.do(req{target: target, noUser: true, remote: proxyAddr,
			headers: map[string]string{"X-Forwarded-For": "198.51.100.7"}}); w.Code != 200 {
			t.Fatalf("request %d: %d", i+1, w.Code)
		}
	}
	w := f.do(req{target: target, noUser: true, remote: proxyAddr, headers: map[string]string{"X-Forwarded-For": "198.51.100.7"}})
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "60" {
		t.Fatalf("11th: %d Retry-After=%q", w.Code, w.Header().Get("Retry-After"))
	}
	// 前段から来た別の送り元は別に数える。
	if w := f.do(req{target: target, noUser: true, remote: proxyAddr, headers: map[string]string{"X-Forwarded-For": "198.51.100.8"}}); w.Code != 200 {
		t.Fatalf("other client: %d", w.Code)
	}
	// 回数を数えるのは確かめのパスだけ。
	if w := f.do(req{target: "/api/session"}); w.Code != 200 {
		t.Fatalf("session: %d", w.Code)
	}
	// 1 分たてば戻る。
	f.clock.t = f.clock.t.Add(time.Minute)
	if w := f.do(req{target: target, noUser: true, remote: proxyAddr, headers: map[string]string{"X-Forwarded-For": "198.51.100.7"}}); w.Code != 200 {
		t.Fatalf("after a minute: %d", w.Code)
	}
}

func TestPairingFlow(t *testing.T) {
	f := newFixture(t, origin)

	w := f.do(req{method: http.MethodPost, target: "/api/pair/codes"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var created pairCodeResponse
	json.Unmarshal(w.Body.Bytes(), &created)
	if len(created.Code) != 20 || created.Display != identity.FormatCode(created.Code) || created.Origin != origin ||
		!created.ExpiresAt.Equal(f.clock.t.Add(10*time.Minute)) {
		t.Fatalf("created = %+v", created)
	}

	// 有効なコードがあれば、確かめの応答に登録の証明が付き、APK はコードで確かめられる。
	nonce, n := newNonce(t)
	resp := decodeIdentity(t, f.do(req{target: auth.PublicPath + "?nonce=" + n, noUser: true}))
	proof := b64(t, resp.PairProof)
	want := identity.PairProof(created.Code, origin, nonce, b64(t, resp.PublicKey))
	if !hmac.Equal(proof, want) {
		t.Fatal("pair proof does not verify")
	}

	// 登録を終える(本文なし。コードはサーバーへ送らない)。2 回目は使えない。
	if w := f.do(req{method: http.MethodPost, target: "/api/pair/complete"}); w.Code != http.StatusNoContent {
		t.Fatalf("complete: %d %s", w.Code, w.Body.String())
	}
	if w := f.do(req{method: http.MethodPost, target: "/api/pair/complete"}); w.Code != http.StatusConflict {
		t.Fatalf("second complete: %d", w.Code)
	}
	resp = decodeIdentity(t, f.do(req{target: auth.PublicPath + "?nonce=" + n, noUser: true}))
	if resp.PairProof != "" {
		t.Fatal("pair proof after the code was used")
	}
}

func TestPairingExpiresAndRejects(t *testing.T) {
	f := newFixture(t, origin)
	w := f.do(req{method: http.MethodPost, target: "/api/pair/codes"})
	var created pairCodeResponse
	json.Unmarshal(w.Body.Bytes(), &created)

	// 本文があれば 400 にし、コードは使用済みにしない。
	for _, body := range []string{`{}`, `{"code":"` + created.Code + `"}`, created.Code, " "} {
		if w := f.do(req{method: http.MethodPost, target: "/api/pair/complete", body: body}); w.Code != http.StatusBadRequest {
			t.Errorf("body %q: %d, want 400", body, w.Code)
		}
	}
	_, n0 := newNonce(t)
	if resp := decodeIdentity(t, f.do(req{target: auth.PublicPath + "?nonce=" + n0, noUser: true})); resp.PairProof == "" {
		t.Fatal("code was consumed by a rejected request")
	}

	f.clock.t = f.clock.t.Add(10 * time.Minute)
	_, n := newNonce(t)
	if resp := decodeIdentity(t, f.do(req{target: auth.PublicPath + "?nonce=" + n, noUser: true})); resp.PairProof != "" {
		t.Fatal("pair proof after expiry")
	}
	if w := f.do(req{method: http.MethodPost, target: "/api/pair/complete"}); w.Code != http.StatusConflict {
		t.Fatalf("complete after expiry: %d", w.Code)
	}
}

func TestPairingNeedsAuth(t *testing.T) {
	f := newFixture(t, origin)
	if w := f.do(req{method: http.MethodPost, target: "/api/pair/codes", noUser: true}); w.Code != http.StatusForbidden {
		t.Fatalf("create without user: %d", w.Code)
	}
	if w := f.do(req{method: http.MethodPost, target: "/api/pair/complete", noUser: true}); w.Code != http.StatusForbidden {
		t.Fatalf("complete without user: %d", w.Code)
	}
	if w := f.do(req{method: http.MethodGet, target: "/api/pair/codes"}); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET codes: %d", w.Code)
	}
}

func TestCrossOriginPostRejected(t *testing.T) {
	f := newFixture(t, origin)
	w := f.do(req{method: http.MethodPost, target: "/api/pair/codes",
		headers: map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example.net"}})
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST: %d", w.Code)
	}
	w = f.do(req{method: http.MethodPost, target: "/api/pair/codes",
		headers: map[string]string{"Origin": origin, "Host": "internal:8080"}})
	if w.Code != http.StatusCreated {
		t.Fatalf("same-origin POST from the public origin: %d", w.Code)
	}
}

func TestSession(t *testing.T) {
	f := newFixture(t, origin)
	w := f.do(req{target: "/api/session"})
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"user":"owner"}` {
		t.Fatalf("session: %d %s", w.Code, w.Body.String())
	}
	if w := f.do(req{target: "/api/session", noUser: true}); w.Code != http.StatusForbidden {
		t.Fatalf("session without user: %d", w.Code)
	}
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	f := newFixture(t, origin)
	_, n := newNonce(t)
	for name, r := range map[string]req{
		"ok":        {target: "/api/session"},
		"forbidden": {target: "/api/session", noUser: true},
		"not found": {target: "/nope"},
		"lookalike": {target: "/.well-known/kuchiyose//identity"},
		"identity":  {target: auth.PublicPath + "?nonce=" + n, noUser: true},
	} {
		w := f.do(r)
		csp := w.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "script-src 'self' 'wasm-unsafe-eval'") || strings.Contains(csp, "unsafe-inline") ||
			strings.Contains(csp, "'unsafe-eval'") {
			t.Errorf("%s: CSP = %q", name, csp)
		}
		if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("X-Frame-Options") != "DENY" ||
			w.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: headers = %v", name, w.Header())
		}
	}
}

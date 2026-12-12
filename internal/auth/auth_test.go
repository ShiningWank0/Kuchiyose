package auth

import (
	"bufio"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

const (
	proxyAddr = "10.0.0.2:40000" // 信じる前段
	otherAddr = "192.0.2.50:40000"
	user      = "owner"
)

func newGuard() *Guard {
	return New(Config{
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24"), netip.MustParsePrefix("fd00::/64")},
		UserHeader:     "Remote-User",
		AllowedUser:    user,
		Logger:         slog.New(slog.DiscardHandler),
	})
}

// handler は、public と protected のどちらに届いたかと、届いたユーザー名を返す。
func handler(g *Guard) http.Handler {
	public := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := UserFromContext(r.Context()); ok {
			w.Header().Set("X-Test-User", "set")
		}
		io.WriteString(w, "public")
	})
	protected := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := UserFromContext(r.Context())
		io.WriteString(w, "protected:"+u)
	})
	return g.Wrap(public, protected)
}

func do(h http.Handler, remote, target string, headers http.Header) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	r.RemoteAddr = remote
	for k, vs := range headers {
		for _, v := range vs {
			r.Header.Add(k, v)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestProtected(t *testing.T) {
	h := handler(newGuard())
	tests := []struct {
		name    string
		remote  string
		headers http.Header
		code    int
	}{
		{"ok", proxyAddr, http.Header{"Remote-User": {user}}, 200},
		{"ok ipv6 proxy", "[fd00::5]:40000", http.Header{"Remote-User": {user}}, 200},
		{"ok ipv4-mapped proxy", "[::ffff:10.0.0.2]:40000", http.Header{"Remote-User": {user}}, 200},
		{"outside cidr", otherAddr, http.Header{"Remote-User": {user}}, 403},
		{"outside cidr ipv6", "[fd00:0:0:1::5]:40000", http.Header{"Remote-User": {user}}, 403},
		{"bad remote addr", "garbage", http.Header{"Remote-User": {user}}, 403},
		{"missing header", proxyAddr, nil, 403},
		{"empty header", proxyAddr, http.Header{"Remote-User": {""}}, 403},
		{"duplicate header", proxyAddr, http.Header{"Remote-User": {user, user}}, 403},
		{"duplicate different", proxyAddr, http.Header{"Remote-User": {user, "other"}}, 403},
		{"wrong user", proxyAddr, http.Header{"Remote-User": {"other"}}, 403},
		{"case differs", proxyAddr, http.Header{"Remote-User": {"Owner"}}, 403},
		{"comma list", proxyAddr, http.Header{"Remote-User": {user + ", other"}}, 403},
		{"prefix only", proxyAddr, http.Header{"Remote-User": {user + "x"}}, 403},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := do(h, tt.remote, "/api/session", tt.headers)
			if w.Code != tt.code {
				t.Fatalf("code = %d, want %d", w.Code, tt.code)
			}
			if tt.code == 200 && w.Body.String() != "protected:"+user {
				t.Fatalf("body = %q", w.Body.String())
			}
		})
	}
}

func TestCustomHeaderName(t *testing.T) {
	g := New(Config{
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24")},
		UserHeader:     "x-forwarded-user",
		AllowedUser:    user,
		Logger:         slog.New(slog.DiscardHandler),
	})
	h := handler(g)
	if w := do(h, proxyAddr, "/", http.Header{"X-Forwarded-User": {user}}); w.Code != 200 {
		t.Fatalf("code = %d", w.Code)
	}
	if w := do(h, proxyAddr, "/", http.Header{"Remote-User": {user}}); w.Code != 403 {
		t.Fatalf("default header accepted: %d", w.Code)
	}
}

func TestPublicPathSkipsAuth(t *testing.T) {
	h := handler(newGuard())
	for _, tt := range []struct {
		name    string
		remote  string
		headers http.Header
	}{
		{"untrusted, no header", otherAddr, nil},
		{"trusted, no header", proxyAddr, nil},
		// ユーザー名のヘッダーを一切見ない: 重なっていても違っていても通し、ユーザー名も渡さない。
		{"wrong user", proxyAddr, http.Header{"Remote-User": {"other"}}},
		{"duplicate", proxyAddr, http.Header{"Remote-User": {user, user}}},
		{"valid user", proxyAddr, http.Header{"Remote-User": {user}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := do(h, tt.remote, PublicPath+"?nonce=x", tt.headers)
			if w.Code != 200 || w.Body.String() != "public" {
				t.Fatalf("code = %d, body = %q", w.Code, w.Body.String())
			}
			if w.Header().Get("X-Test-User") != "" {
				t.Fatal("user was passed to the public handler")
			}
		})
	}
}

// PublicPath に似せた書き方は、ユーザー名が正しくても 404 にする。
var bypassPaths = []string{
	"/.well-known/kuchiyose/identity/",
	"/.well-known/kuchiyose/identity/x",
	"/.well-known/kuchiyose/identityx",
	"/.well-known/kuchiyose/identity;x",
	"/.well-known/kuchiyose/identity%20",
	"/.well-known/kuchiyose/identity%2F",
	"/.well-known/kuchiyose/identity%00",
	"//.well-known/kuchiyose/identity",
	"///.well-known/kuchiyose/identity",
	"/.well-known//kuchiyose/identity",
	"/.well-known/kuchiyose//identity",
	"/.well-known/./kuchiyose/identity",
	"/.well-known/x/../kuchiyose/identity",
	"/x/../.well-known/kuchiyose/identity",
	"/api/../.well-known/kuchiyose/identity",
	"/%2E%2E/.well-known/kuchiyose/identity",
	"/api/%2e%2e/.well-known/kuchiyose/identity",
	"/.well-known%2Fkuchiyose%2Fidentity",
	"/.well-known%2fkuchiyose/identity",
	"/%2Ewell-known/kuchiyose/identity",
	"/%2ewell-known/kuchiyose/identity",
	"/.well-known/kuchiyose/%69dentity",
	"/.well-known/kuchiyose/%2569dentity",
	"/%252Ewell-known/kuchiyose/identity",
	"/.WELL-KNOWN/kuchiyose/identity",
	"/.well-known/Kuchiyose/identity",
	"/.well-known/kuchiyose/IDENTITY",
	"/.well-known",
	"/.well-known/",
	"/.well-known/other",
}

func TestPublicPathLookalikesAre404(t *testing.T) {
	h := handler(newGuard())
	for _, p := range bypassPaths {
		for _, remote := range []string{proxyAddr, otherAddr} {
			w := do(h, remote, p, http.Header{"Remote-User": {user}})
			if w.Code != http.StatusNotFound {
				t.Errorf("%s from %s: code = %d, want 404", p, remote, w.Code)
			}
		}
	}
}

func TestLooksLikePublicPath(t *testing.T) {
	extra := []string{
		`/.well-known\kuchiyose\identity`,
		`/x\..\.well-known/kuchiyose/identity`,
		"/%zz/.well-known/kuchiyose/identity",
		"/api/%zz",
		"/%25252Ewell-known/kuchiyose/identity",
	}
	for _, p := range append(bypassPaths, extra...) {
		if !looksLikePublicPath(p) {
			t.Errorf("looksLikePublicPath(%q) = false", p)
		}
	}
	for _, p := range []string{"/", "/api/session", "/api/pair/complete", "/well-known/x", "/a/.well-known", "/%41pi/session"} {
		if looksLikePublicPath(p) {
			t.Errorf("looksLikePublicPath(%q) = true", p)
		}
	}
}

// 本物のサーバーに生のリクエストの行を送り、Go の HTTP サーバーがパスを書き換えずに渡すことを確かめる。
func TestRawRequestLine(t *testing.T) {
	g := New(Config{
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")},
		UserHeader:     "Remote-User",
		AllowedUser:    user,
		Logger:         slog.New(slog.DiscardHandler),
	})
	srv := httptest.NewServer(handler(g))
	defer srv.Close()

	send := func(target string, extra string) int {
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: kuchiyose.example.com\r\n%sConnection: close\r\n\r\n", target, extra)
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	if code := send(PublicPath+"?nonce=x", ""); code != 200 {
		t.Errorf("public path: %d", code)
	}
	for _, p := range []string{
		"/.well-known/kuchiyose/%69dentity",
		"/.well-known/kuchiyose//identity",
		"/.well-known/kuchiyose/x/../identity",
		"/.well-known%2Fkuchiyose%2Fidentity",
		"//.well-known/kuchiyose/identity",
	} {
		if code := send(p, "Remote-User: "+user+"\r\n"); code != 404 {
			t.Errorf("%s: %d, want 404", p, code)
		}
	}
	// 読めないエンコードは、Go の HTTP サーバーが先に 400 にする。
	if code := send("/%zz/.well-known/kuchiyose/identity", "Remote-User: "+user+"\r\n"); code != 400 {
		t.Errorf("invalid escape: %d, want 400", code)
	}
	// 絶対 URI の形は扱わない。
	if code := send("http://kuchiyose.example.com"+PublicPath, ""); code != 400 {
		t.Errorf("absolute-form: %d, want 400", code)
	}
	if code := send("/api/session", "Remote-User: "+user+"\r\n"); code != 200 {
		t.Errorf("protected with user: %d", code)
	}
	if code := send("/api/session", "Remote-User: "+user+"\r\nRemote-User: "+user+"\r\n"); code != 403 {
		t.Errorf("duplicate header lines: %d, want 403", code)
	}
}

func TestClientKey(t *testing.T) {
	g := newGuard()
	tests := []struct {
		name   string
		remote string
		xff    []string
		want   string
	}{
		{"direct, no xff", otherAddr, nil, "192.0.2.50"},
		{"direct, xff ignored", otherAddr, []string{"198.51.100.7"}, "192.0.2.50"},
		{"proxy, xff", proxyAddr, []string{"198.51.100.7"}, "198.51.100.7"},
		{"proxy, rightmost of list", proxyAddr, []string{"203.0.113.1, 198.51.100.7"}, "198.51.100.7"},
		{"proxy, rightmost of headers", proxyAddr, []string{"203.0.113.1", "198.51.100.7"}, "198.51.100.7"},
		{"proxy, spoofed left ignored", proxyAddr, []string{"1.1.1.1, 2.2.2.2, 198.51.100.7"}, "198.51.100.7"},
		{"proxy, with port", proxyAddr, []string{"198.51.100.7:1234"}, "198.51.100.7"},
		{"proxy, mapped", proxyAddr, []string{"::ffff:198.51.100.7"}, "198.51.100.7"},
		{"proxy, ipv6 /64", proxyAddr, []string{"2001:db8:1:2:3:4:5:6"}, "2001:db8:1:2::/64"},
		{"proxy, ipv6 same /64", proxyAddr, []string{"2001:db8:1:2:ffff::1"}, "2001:db8:1:2::/64"},
		{"proxy, no xff", proxyAddr, nil, "10.0.0.2"},
		{"proxy, bad xff", proxyAddr, []string{"not-an-ip"}, "10.0.0.2"},
		{"proxy, empty rightmost", proxyAddr, []string{"198.51.100.7, "}, "10.0.0.2"},
		{"direct ipv6", "[2001:db8:9::1]:5555", nil, "2001:db8:9::/64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, PublicPath, nil)
			r.RemoteAddr = tt.remote
			for _, v := range tt.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := g.ClientKey(r); got != tt.want {
				t.Fatalf("ClientKey = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDenyLogDoesNotLeakHeader(t *testing.T) {
	var sb strings.Builder
	g := New(Config{
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24")},
		UserHeader:     "Remote-User",
		AllowedUser:    user,
		Logger:         slog.New(slog.NewJSONHandler(&sb, nil)),
	})
	do(handler(g), proxyAddr, "/", http.Header{"Remote-User": {"secret-looking-value"}})
	if strings.Contains(sb.String(), "secret-looking-value") {
		t.Fatalf("log contains the header value: %s", sb.String())
	}
}

// Package auth は、前段の認証(forward-auth 型のリバースプロキシ)が付けるユーザー名のヘッダーを信じて
// アクセスを通すかを決める(仕様書 §18.1・§19.7)。
//
// kuchiyose はパスワードを持たない。前段(Pangolin・Authelia・oauth2-proxy など)がログインを済ませ、
// ユーザー名をヘッダー(既定は Remote-User)に入れて送ってくる。kuchiyose は次を確かめる。
//
//   - 接続元が、信じる送り元の CIDR の中にあること。外なら 403。
//   - ユーザー名のヘッダーがちょうど 1 つあり、空でなく、許すユーザー名と同じであること。違えば 403。
//
// 例外は、APK がサーバーを確かめるための 1 つのパス(PublicPath)だけ。
// このパスは認証なしで通し、ユーザー名のヘッダーを一切見ない。
// 判定は生のパス(RequestURI のパス部分)の完全一致で行う。エンコードした "/"・".."・余計な "/"・
// 大文字・小文字の違いなどで、このパスに似せた書き方は 404 にする
// (前段のパスの判定が書き方の違いで食い違っても、kuchiyose の側で止めるため)。
package auth

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"
)

// PublicPath は、認証なしで通す唯一のパス(§19.7)。
const PublicPath = "/.well-known/kuchiyose/identity"

// publicPrefix は、PublicPath に似せた書き方を見分けるための、小文字の先頭部分。
const publicPrefix = "/.well-known"

// Config は Guard の設定。
type Config struct {
	// TrustedProxies は、信じる送り元(前段)の CIDR の並び。
	TrustedProxies []netip.Prefix
	// UserHeader は、ユーザー名のヘッダーの名前(例 "Remote-User")。
	UserHeader string
	// AllowedUser は、許すユーザー名。
	AllowedUser string
	// Logger は、断ったときの記録に使う。nil なら slog.Default()。
	Logger *slog.Logger
}

// Guard は、認証のミドルウェア。
type Guard struct {
	trusted     []netip.Prefix
	header      string
	allowedUser string
	log         *slog.Logger
}

// New は Guard を作る。
func New(cfg Config) *Guard {
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Guard{
		trusted:     cfg.TrustedProxies,
		header:      http.CanonicalHeaderKey(cfg.UserHeader),
		allowedUser: cfg.AllowedUser,
		log:         log,
	}
}

type userKey struct{}

// UserFromContext は、認証を通ったユーザー名を返す。
func UserFromContext(ctx context.Context) (string, bool) {
	u, ok := ctx.Value(userKey{}).(string)
	return u, ok
}

// Wrap は、public(PublicPath の処理)と protected(それ以外)を包んだ http.Handler を返す。
func (g *Guard) Wrap(public, protected http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := rawPath(r)
		if !ok {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if raw == PublicPath {
			public.ServeHTTP(w, r)
			return
		}
		if looksLikePublicPath(raw) {
			http.NotFound(w, r)
			return
		}

		remote, ok := remoteAddr(r)
		if !ok || !g.isTrusted(remote) {
			g.deny(w, r, "untrusted source")
			return
		}
		values := r.Header.Values(g.header)
		switch {
		case len(values) == 0:
			g.deny(w, r, "missing user header")
			return
		case len(values) > 1:
			g.deny(w, r, "duplicate user header")
			return
		case values[0] == "":
			g.deny(w, r, "empty user header")
			return
		case values[0] != g.allowedUser:
			g.deny(w, r, "user not allowed")
			return
		}
		protected.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, values[0])))
	})
}

func (g *Guard) deny(w http.ResponseWriter, r *http.Request, reason string) {
	// ヘッダーの値は書かない(送り元が自由に入れられる値なので)。
	g.log.Info("access denied", "reason", reason, "remote", r.RemoteAddr, "method", r.Method)
	http.Error(w, "forbidden", http.StatusForbidden)
}

func (g *Guard) isTrusted(a netip.Addr) bool {
	for _, p := range g.trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// ClientKey は、回数の制限に使う送り元の鍵を返す。
//
// 接続元が信じる前段なら、X-Forwarded-For の一番右の値(前段が見た接続元)を使う。
// それ以外の接続、または値が読めないときは、接続元を使う。
// IPv6 は /64 ごとにまとめる(1 つの回線に割り当てられる範囲で、中のアドレスを替えて制限を逃れられないように)。
func (g *Guard) ClientKey(r *http.Request) string {
	remote, ok := remoteAddr(r)
	if !ok {
		return "invalid:" + r.RemoteAddr
	}
	addr := remote
	if g.isTrusted(remote) {
		if a, ok := rightmostForwardedFor(r.Header.Values("X-Forwarded-For")); ok {
			addr = a
		}
	}
	if addr.Is6() {
		p, _ := addr.Prefix(64)
		return p.String()
	}
	return addr.String()
}

// rightmostForwardedFor は、X-Forwarded-For の全部のヘッダーを順につないだときの一番右の値を返す。
func rightmostForwardedFor(values []string) (netip.Addr, bool) {
	if len(values) == 0 {
		return netip.Addr{}, false
	}
	last := values[len(values)-1]
	if i := strings.LastIndexByte(last, ','); i >= 0 {
		last = last[i+1:]
	}
	last = strings.TrimSpace(last)
	if a, err := netip.ParseAddr(last); err == nil && a.Zone() == "" {
		return a.Unmap(), true
	}
	if ap, err := netip.ParseAddrPort(last); err == nil && ap.Addr().Zone() == "" {
		return ap.Addr().Unmap(), true
	}
	return netip.Addr{}, false
}

func remoteAddr(r *http.Request) (netip.Addr, bool) {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	return ap.Addr().Unmap(), true
}

// rawPath は、RequestURI のパス部分(デコードも整理もしない、送られたままのもの)を返す。
// "/" で始まらない形(絶対 URI・"*")は扱わない。
func rawPath(r *http.Request) (string, bool) {
	uri := r.RequestURI
	if uri == "" || uri[0] != '/' {
		return "", false
	}
	if i := strings.IndexByte(uri, '?'); i >= 0 {
		uri = uri[:i]
	}
	return uri, true
}

// looksLikePublicPath は、PublicPath そのものではないが、デコードや整理をすると
// "/.well-known" の下を指しうる書き方かを返す。大文字・小文字は区別しない。
func looksLikePublicPath(raw string) bool {
	if hasPrefixFold(raw, publicPrefix) {
		return true
	}
	// 二重にエンコードしたもの("%252E" など)も見るため、変わらなくなるまで(4 回まで)戻す。
	decoded := raw
	for range 4 {
		d, err := url.PathUnescape(decoded)
		if err != nil {
			// 読めないエンコードは、どこを指すか分からないので、似せた書き方として扱う。
			return true
		}
		if d == decoded {
			break
		}
		decoded = d
	}
	// "\" を "/" とみなす実装もあるので、そろえてから整理する。
	decoded = strings.ReplaceAll(decoded, `\`, "/")
	for _, p := range []string{decoded, path.Clean("/" + decoded)} {
		if hasPrefixFold(p, publicPrefix) || hasPrefixFold(strings.TrimLeft(p, "/"), publicPrefix[1:]) {
			return true
		}
	}
	return false
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// Package config は、環境変数から設定を読む。足りない・おかしい設定はまとめてエラーにする。
package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"kuchiyose/internal/identity"
)

// 環境変数の名前。
const (
	// EnvDataDir は、データのフォルダー(必須。絶対パスで、既にあるフォルダー)。
	// データベース・サーバーの鍵・表紙の画像を置く。書き込むのはここだけ。
	EnvDataDir = "KUCHIYOSE_DATA_DIR"
	// EnvListen は、待ち受けるアドレス(既定 ":8080")。
	EnvListen = "KUCHIYOSE_LISTEN"
	// EnvTrustedProxies は、信じる送り元(前段)の CIDR をカンマでつないだもの(必須)。
	// 1 つのアドレスだけなら "/32"・"/128" を省いてもよい。
	EnvTrustedProxies = "KUCHIYOSE_TRUSTED_PROXIES"
	// EnvUserHeader は、前段がユーザー名を入れるヘッダーの名前(既定 "Remote-User")。
	EnvUserHeader = "KUCHIYOSE_USER_HEADER"
	// EnvAllowedUser は、許すユーザー名(必須)。前段が付けるユーザー名と完全に一致したときだけ通す。
	EnvAllowedUser = "KUCHIYOSE_ALLOWED_USER"
	// EnvPublicOrigin は、公開のオリジン(例 "https://kuchiyose.example.com")。
	// APK への署名に使う(§19.5)。未設定なら、確かめのパスは 404 にし、APK の登録もできない。
	EnvPublicOrigin = "KUCHIYOSE_PUBLIC_ORIGIN"
)

// 既定の値。
const (
	DefaultListen     = ":8080"
	DefaultUserHeader = "Remote-User"
)

// Config は、読んだ設定。
type Config struct {
	DataDir        string
	Listen         string
	TrustedProxies []netip.Prefix
	UserHeader     string
	AllowedUser    string
	// PublicOrigin は、正規化した公開のオリジン。未設定なら空。
	PublicOrigin string
}

// Load は、lookup(普通は os.LookupEnv)から設定を読む。
func Load(lookup func(string) (string, bool)) (Config, error) {
	get := func(name string) string {
		v, _ := lookup(name)
		return strings.TrimSpace(v)
	}
	var c Config
	var errs []error
	fail := func(name, format string, args ...any) {
		errs = append(errs, fmt.Errorf("%s: %s", name, fmt.Sprintf(format, args...)))
	}

	c.DataDir = get(EnvDataDir)
	switch {
	case c.DataDir == "":
		fail(EnvDataDir, "required")
	case !filepath.IsAbs(c.DataDir):
		fail(EnvDataDir, "must be an absolute path")
	case strings.ContainsRune(c.DataDir, '?'):
		fail(EnvDataDir, "must not contain '?'")
	default:
		c.DataDir = filepath.Clean(c.DataDir)
		if info, err := os.Stat(c.DataDir); err != nil {
			fail(EnvDataDir, "%v", err)
		} else if !info.IsDir() {
			fail(EnvDataDir, "not a directory")
		}
	}

	c.Listen = get(EnvListen)
	if c.Listen == "" {
		c.Listen = DefaultListen
	}
	if err := checkListen(c.Listen); err != nil {
		fail(EnvListen, "%v", err)
	}

	if v := get(EnvTrustedProxies); v == "" {
		fail(EnvTrustedProxies, "required (comma-separated CIDRs of the authenticating reverse proxy)")
	} else if ps, err := parsePrefixes(v); err != nil {
		fail(EnvTrustedProxies, "%v", err)
	} else {
		c.TrustedProxies = ps
	}

	c.UserHeader = get(EnvUserHeader)
	if c.UserHeader == "" {
		c.UserHeader = DefaultUserHeader
	}
	if !isToken(c.UserHeader) {
		fail(EnvUserHeader, "not a valid header name")
	}

	// ユーザー名は前後の空白も含めて比べるので、ここでは除かない。
	c.AllowedUser, _ = lookup(EnvAllowedUser)
	if err := checkUser(c.AllowedUser); err != nil {
		fail(EnvAllowedUser, "%v", err)
	}

	if v := get(EnvPublicOrigin); v != "" {
		o, err := identity.NormalizeOrigin(v)
		if err != nil {
			fail(EnvPublicOrigin, "%v", err)
		}
		c.PublicOrigin = o
	}

	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return c, nil
}

func checkListen(s string) error {
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		return err
	}
	if host != "" {
		if _, err := netip.ParseAddr(host); err != nil {
			return fmt.Errorf("host must be empty or an IP address: %q", host)
		}
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("bad port %q", port)
	}
	return nil
}

func parsePrefixes(s string) ([]netip.Prefix, error) {
	var ps []netip.Prefix
	for _, item := range strings.Split(s, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			return nil, errors.New("empty item")
		}
		var p netip.Prefix
		if strings.Contains(item, "/") {
			var err error
			p, err = netip.ParsePrefix(item)
			if err != nil {
				return nil, err
			}
		} else {
			a, err := netip.ParseAddr(item)
			if err != nil {
				return nil, err
			}
			if a.Zone() != "" {
				return nil, fmt.Errorf("%q: zones are not allowed", item)
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		switch {
		case p.Addr().Is4In6():
			return nil, fmt.Errorf("%q: write IPv4 ranges in IPv4 form", item)
		case p.Bits() == 0:
			// 全部のアドレスを信じると、誰でもユーザー名のヘッダーを偽れる。
			return nil, fmt.Errorf("%q: trusting every address is not allowed", item)
		case p != p.Masked():
			return nil, fmt.Errorf("%q: host bits are set (did you mean %s?)", item, p.Masked())
		}
		ps = append(ps, p)
	}
	return ps, nil
}

// isToken は、HTTP のヘッダーの名前に使える文字だけかを返す(RFC 9110 の token)。
func isToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			continue
		}
		if !strings.ContainsRune("!#$%&'*+-.^_`|~", rune(c)) {
			return false
		}
	}
	return true
}

func checkUser(u string) error {
	switch {
	case u == "":
		return errors.New("required")
	case len(u) > 256:
		return errors.New("too long")
	case !utf8.ValidString(u):
		return errors.New("not valid UTF-8")
	case strings.TrimSpace(u) != u:
		return errors.New("must not start or end with spaces")
	case strings.ContainsRune(u, ','):
		// 前段がカンマでつないで複数の値を送る書き方と紛れないように。
		return errors.New("must not contain ','")
	}
	for _, r := range u {
		if unicode.IsControl(r) {
			return errors.New("must not contain control characters")
		}
	}
	return nil
}

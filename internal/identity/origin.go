package identity

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrInvalidOrigin は、公開のオリジンが決まりに合わないときのエラー。
var ErrInvalidOrigin = errors.New("invalid public origin")

// NormalizeOrigin は、公開のオリジン(§19.4)を確かめ、署名にかける形にそろえる。
//
// 決まり(APK の側も同じ決まりでそろえる):
//
//  1. 前後の空白を除く。
//  2. スキームは https だけ(大文字・小文字は問わない)。書いていなければ https とみなす。
//     他のスキーム("http://" など)は断る。
//  3. 残りはホスト名と、必要ならポートだけ。末尾の "/" 1 つだけは許して除く。
//     パス・クエリ・フラグメント・ユーザー名("@")・"\" は断る。
//  4. ホスト名は末尾の点を 1 つ除き、小文字にそろえる。
//     ASCII の英数字とハイフンのラベル(1〜63 文字、先頭と末尾はハイフンでない)を点でつないだもので、
//     全体で 253 文字まで。国際化ドメイン名は Punycode("xn--" の形)で書く。IPv6 の書き方("[...]")は断る。
//  5. ポートは 1〜65535 の 10 進数で、先頭に 0 を付けない。443 は書かない形にそろえる。
//
// 結果は "https://" + ホスト名 + (443 以外のときだけ ":" + ポート)。
func NormalizeOrigin(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", fmt.Errorf("%w: empty", ErrInvalidOrigin)
	}
	const scheme = "https://"
	if len(s) >= len(scheme) && strings.EqualFold(s[:len(scheme)], scheme) {
		s = s[len(scheme):]
	} else if strings.Contains(s, "://") {
		return "", fmt.Errorf("%w: only https is allowed", ErrInvalidOrigin)
	}
	s = strings.TrimSuffix(s, "/")
	for _, r := range s {
		if r > 0x7e {
			return "", fmt.Errorf("%w: non-ASCII host; write internationalized names in Punycode (xn--)", ErrInvalidOrigin)
		}
		if r <= 0x20 || strings.ContainsRune("/?#@\\[]", r) {
			return "", fmt.Errorf("%w: only a host and an optional port are allowed", ErrInvalidOrigin)
		}
	}

	host, port := s, ""
	if i := strings.LastIndexByte(s, ':'); i >= 0 {
		host, port = s[:i], s[i+1:]
		if err := checkPort(port); err != nil {
			return "", err
		}
		if port == "443" {
			port = ""
		}
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if err := checkHost(host); err != nil {
		return "", err
	}
	if port != "" {
		return scheme + host + ":" + port, nil
	}
	return scheme + host, nil
}

func checkPort(port string) error {
	if port == "" || len(port) > 5 || port[0] == '0' {
		return fmt.Errorf("%w: bad port", ErrInvalidOrigin)
	}
	for i := 0; i < len(port); i++ {
		if port[i] < '0' || port[i] > '9' {
			return fmt.Errorf("%w: bad port", ErrInvalidOrigin)
		}
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("%w: bad port", ErrInvalidOrigin)
	}
	return nil
}

func checkHost(host string) error {
	if host == "" || len(host) > 253 {
		return fmt.Errorf("%w: bad host length", ErrInvalidOrigin)
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 {
			return fmt.Errorf("%w: bad host label", ErrInvalidOrigin)
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return fmt.Errorf("%w: host label must not start or end with a hyphen", ErrInvalidOrigin)
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return fmt.Errorf("%w: host may contain only letters, digits, hyphens and dots", ErrInvalidOrigin)
			}
		}
	}
	return nil
}

package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func base(t *testing.T) map[string]string {
	return map[string]string{
		EnvDataDir:        t.TempDir(),
		EnvTrustedProxies: "172.18.0.0/16, 10.0.0.5",
		EnvAllowedUser:    "owner",
	}
}

func TestLoadDefaults(t *testing.T) {
	m := base(t)
	c, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":8080" || c.UserHeader != "Remote-User" || c.AllowedUser != "owner" || c.PublicOrigin != "" {
		t.Fatalf("config = %+v", c)
	}
	want := []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16"), netip.MustParsePrefix("10.0.0.5/32")}
	if !slices.Equal(c.TrustedProxies, want) {
		t.Fatalf("trusted = %v", c.TrustedProxies)
	}
}

func TestLoadAll(t *testing.T) {
	m := base(t)
	m[EnvListen] = "127.0.0.1:9000"
	m[EnvUserHeader] = "X-Forwarded-User"
	m[EnvPublicOrigin] = "Kuchiyose.Example.com:443/"
	m[EnvTrustedProxies] = "fd00::/64"
	c, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "127.0.0.1:9000" || c.UserHeader != "X-Forwarded-User" || c.PublicOrigin != "https://kuchiyose.example.com" {
		t.Fatalf("config = %+v", c)
	}
}

func TestLoadRejects(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, nil, 0o600)

	tests := []struct {
		name string
		key  string
		val  string // "\x00" なら消す
	}{
		{"no data dir", EnvDataDir, "\x00"},
		{"relative data dir", EnvDataDir, "data"},
		{"missing data dir", EnvDataDir, "/nonexistent/kuchiyose-test"},
		{"data dir is file", EnvDataDir, file},
		{"data dir with ?", EnvDataDir, "/data?x"},
		{"bad listen", EnvListen, "8080"},
		{"bad listen port", EnvListen, ":99999"},
		{"listen hostname", EnvListen, "localhost:8080"},
		{"no proxies", EnvTrustedProxies, "\x00"},
		{"empty proxies", EnvTrustedProxies, "  "},
		{"bad cidr", EnvTrustedProxies, "10.0.0.0/33"},
		{"empty item", EnvTrustedProxies, "10.0.0.0/8,,"},
		{"trust all v4", EnvTrustedProxies, "0.0.0.0/0"},
		{"trust all v6", EnvTrustedProxies, "::/0"},
		{"host bits", EnvTrustedProxies, "10.0.0.5/24"},
		{"hostname", EnvTrustedProxies, "proxy.example.com"},
		{"mapped", EnvTrustedProxies, "::ffff:10.0.0.0/104"},
		{"zone", EnvTrustedProxies, "fe80::1%eth0"},
		{"bad header", EnvUserHeader, "Remote User"},
		{"header colon", EnvUserHeader, "Remote-User:"},
		{"no user", EnvAllowedUser, "\x00"},
		{"empty user", EnvAllowedUser, ""},
		{"user spaces", EnvAllowedUser, " owner"},
		{"user comma", EnvAllowedUser, "owner,other"},
		{"user control", EnvAllowedUser, "own\ter"},
		{"user long", EnvAllowedUser, strings.Repeat("a", 257)},
		{"origin http", EnvPublicOrigin, "http://kuchiyose.example.com"},
		{"origin path", EnvPublicOrigin, "https://kuchiyose.example.com/app"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := base(t)
			if tt.val == "\x00" {
				delete(m, tt.key)
			} else {
				m[tt.key] = tt.val
			}
			if _, err := Load(env(m)); err == nil || !strings.Contains(err.Error(), tt.key) {
				t.Fatalf("err = %v, want an error naming %s", err, tt.key)
			}
		})
	}
}

func TestLoadReportsAllErrors(t *testing.T) {
	_, err := Load(env(map[string]string{}))
	if err == nil {
		t.Fatal("empty environment accepted")
	}
	for _, k := range []string{EnvDataDir, EnvTrustedProxies, EnvAllowedUser} {
		if !strings.Contains(err.Error(), k) {
			t.Errorf("error does not name %s: %v", k, err)
		}
	}
}

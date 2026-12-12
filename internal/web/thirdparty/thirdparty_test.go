package thirdparty

import (
	"strings"
	"testing"
)

func TestRepoManifest(t *testing.T) {
	m, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Packages) == 0 || m.Packages[0].Name != "zxing-wasm" {
		t.Fatalf("packages = %+v", m.Packages)
	}
}

func TestParseRejects(t *testing.T) {
	base := `{"packages":[{"name":"demo","version":"1.2.3","published":"2026-01-01","license":"MIT","homepage":"","purpose":"",
"files":[{"path":"dist/a.js","url":"https://cdn.example.com/npm/demo@1.2.3/dist/a.js","sha256":"` + strings.Repeat("a", 64) + `","size":5}]}]}`
	if _, err := Parse([]byte(base)); err != nil {
		t.Fatalf("base: %v", err)
	}
	for name, r := range map[string][2]string{
		"range version": {`"version":"1.2.3"`, `"version":"^1.2.3"`},
		"http url":      {`"https://cdn`, `"http://cdn`},
		"url other ver": {`demo@1.2.3/dist`, `demo@latest/dist`},
		"short sha":     {strings.Repeat("a", 64), "abc"},
		"escape path":   {`"path":"dist/a.js"`, `"path":"../a.js"`},
		"unknown field": {`"size":5}`, `"size":5,"x":1}`},
		"no license":    {`"license":"MIT"`, `"license":""`},
	} {
		in := strings.Replace(base, r[0], r[1], 1)
		if in == base {
			t.Fatalf("%s: did not apply", name)
		}
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

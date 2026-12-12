package main

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func loadRepoTokens(t *testing.T) *Tokens {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "design", "tokens.json"))
	if err != nil {
		t.Fatal(err)
	}
	tok, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestCSSHasDesignValues(t *testing.T) {
	css := string(loadRepoTokens(t).CSS())
	root, dark, ok := strings.Cut(css, "@media (prefers-color-scheme: dark)")
	if !ok {
		t.Fatal("no dark block")
	}
	for _, want := range []string{
		"color-scheme: light dark;",
		"--color-primary: #2B4C7E;",
		"--color-background: #F7F7F5;",
		"--color-on-warning: #1A1C20;",
		`--font-sans: "Hiragino Sans", "Hiragino Kaku Gothic ProN", "Noto Sans JP", "Noto Sans CJK JP", "Yu Gothic UI", Meiryo, system-ui, sans-serif;`,
		`--font-mono: ui-monospace, "SF Mono", "Roboto Mono", monospace;`,
		"--text-display-size: 32px;",
		"--text-body-line: 1.8;",
		"--text-body-tracking: 0.04em;",
		"--text-h3-weight: 600;",
		"--space-1: 4px;",
		"--space-7: 48px;",
		"--radius-control: 10px;",
		"--radius-cover: 8px;",
		"--shadow-1: 0 1px 2px rgb(0 0 0 / 6%);",
		"--shadow-3: 0 12px 32px rgb(0 0 0 / 18%);",
		"--motion-fast: 150ms;",
		"--motion-slow: 250ms;",
		"--size-content-max: 1200px;",
	} {
		if !strings.Contains(root, want) {
			t.Errorf("root block lacks %q", want)
		}
	}
	for _, want := range []string{
		"--color-primary: #8FB0E6;",
		"--color-background: #121417;",
		"--color-surface: #1B1E23;",
	} {
		if !strings.Contains(dark, want) {
			t.Errorf("dark block lacks %q", want)
		}
	}
	// 注意の色はライトとダークで同じなので、ダークの段には書かない。
	if strings.Contains(dark, "--color-warning:") {
		t.Error("dark block repeats an unchanged color")
	}
}

func TestSpaceScaleMatchesDesign(t *testing.T) {
	var got []int
	for _, l := range loadRepoTokens(t).Space {
		got = append(got, l.PX)
	}
	want := []int{4, 8, 12, 16, 24, 32, 48} // DESIGN.md の 5
	if len(got) != len(want) {
		t.Fatalf("space = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("space = %v, want %v", got, want)
		}
	}
}

func TestCSSIsDeterministic(t *testing.T) {
	a, b := loadRepoTokens(t).CSS(), loadRepoTokens(t).CSS()
	if string(a) != string(b) {
		t.Fatal("output differs between runs")
	}
}

// 相対輝度とコントラスト比(WCAG 2)。
func luminance(hex string) float64 {
	ch := func(s string) float64 {
		v, _ := strconv.ParseUint(s, 16, 8)
		c := float64(v) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(hex[1:3]) + 0.7152*ch(hex[3:5]) + 0.0722*ch(hex[5:7])
}

func contrast(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// DESIGN.md の 2: 文字と背景のコントラスト比は WCAG AA(4.5 以上)。使えない部品の文字は対象外。
func TestContrastAA(t *testing.T) {
	colors := map[string]Color{}
	for _, c := range loadRepoTokens(t).Colors {
		colors[c.Name] = c
	}
	pairs := [][2]string{
		{"text", "background"}, {"text", "surface"},
		{"text-muted", "background"}, {"text-muted", "surface"},
		{"primary", "surface"}, {"danger", "surface"}, {"success", "surface"},
		{"on-primary", "primary"}, {"on-danger", "danger"},
		{"on-success", "success"}, {"on-warning", "warning"},
	}
	for _, p := range pairs {
		fg, bg := colors[p[0]], colors[p[1]]
		if fg.Name == "" || bg.Name == "" {
			t.Fatalf("missing color in %v", p)
		}
		if r := contrast(fg.Light, bg.Light); r < 4.5 {
			t.Errorf("light %s on %s = %.2f", p[0], p[1], r)
		}
		if r := contrast(fg.Dark, bg.Dark); r < 4.5 {
			t.Errorf("dark %s on %s = %.2f", p[0], p[1], r)
		}
	}
}

func TestParseRejects(t *testing.T) {
	base := `{"colors":[{"name":"text","role":"r","light":"#111111","dark":"#EEEEEE"}],
	"fonts":[{"name":"sans","stack":["A B","sans-serif"]}],
	"type":[{"name":"body","role":"r","size":16,"weight":400,"lineHeight":1.8,"letterSpacing":0.04}],
	"space":[{"name":"1","px":4}],"radius":[{"name":"r","px":8}],
	"shadows":[{"name":"0","role":"r","light":"none","dark":"none"}],
	"motion":[{"name":"fast","ms":150}],"sizes":[{"name":"touch","px":44}]}`
	if _, err := Parse([]byte(base)); err != nil {
		t.Fatalf("base: %v", err)
	}
	for name, repl := range map[string][2]string{
		"lower-case hex":  {`"#111111"`, `"#abcdef"`},
		"pure black":      {`"#111111"`, `"#000000"`},
		"bad name":        {`"name":"text"`, `"name":"Text"`},
		"tight lines":     {`"lineHeight":1.8`, `"lineHeight":1.2`},
		"unknown field":   {`"px":44}`, `"px":44,"dp":48}`},
		"css injection":   {`"light":"none"`, `"light":"0 0 red; } body { x"`},
		"no generic font": {`"A B","sans-serif"`, `"A B"`},
		"bad font name":   {`"A B"`, `"A\"B"`},
		"empty group":     {`"motion":[{"name":"fast","ms":150}]`, `"motion":[]`},
	} {
		in := strings.Replace(base, repl[0], repl[1], 1)
		if in == base {
			t.Fatalf("%s: replacement did not apply", name)
		}
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRunCheck(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "tokens.css")
	in := filepath.Join("..", "..", "design", "tokens.json")
	if err := run(in, out, true); err == nil {
		t.Fatal("check passed without a file")
	}
	if err := run(in, out, false); err != nil {
		t.Fatal(err)
	}
	if err := run(in, out, true); err != nil {
		t.Fatalf("check after write: %v", err)
	}
	if err := os.WriteFile(out, []byte("/* old */"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(in, out, true); err == nil {
		t.Fatal("check passed on a stale file")
	}
}

// 置いてある tokens.css が、表から作り直したものと同じこと(CI の手順と同じ確かめ)。
func TestCommittedCSSIsUpToDate(t *testing.T) {
	in := filepath.Join("..", "..", "design", "tokens.json")
	out := filepath.Join("..", "..", "internal", "web", "static", "css", "tokens.css")
	if err := run(in, out, true); err != nil {
		t.Fatal(err)
	}
}

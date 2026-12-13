// gentokens は、見た目の値の表(design/tokens.json)から、Web の CSS 変数のファイルと、
// APK の values・values-night の値のファイルを作る(DESIGN.md の 10)。
//
//	go run ./cmd/gentokens          # 作り直して書く
//	go run ./cmd/gentokens -check   # 作り直したものと、置いてあるものが同じかだけを確かめる(CI 用)
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Tokens は design/tokens.json の形。どの段も、DESIGN.md に書いた順を保つために配列で持つ。
type Tokens struct {
	Colors  []Color  `json:"colors"`
	Fonts   []Font   `json:"fonts"`
	Type    []Type   `json:"type"`
	Space   []Length `json:"space"`
	Radius  []Length `json:"radius"`
	Shadows []Shadow `json:"shadows"`
	Motion  []Motion `json:"motion"`
	Sizes   []Length `json:"sizes"`
}

// Color は、ライトとダークの 1 組の色。
type Color struct {
	Name  string `json:"name"`
	Role  string `json:"role"`
	Light string `json:"light"`
	Dark  string `json:"dark"`
}

// Font は、字体の並び(先にあるものほど優先)。
type Font struct {
	Name  string   `json:"name"`
	Stack []string `json:"stack"`
}

// Type は、文字の段階の 1 つ。LetterSpacing の単位は em。
type Type struct {
	Name          string  `json:"name"`
	Role          string  `json:"role"`
	Size          int     `json:"size"`
	Weight        int     `json:"weight"`
	LineHeight    float64 `json:"lineHeight"`
	LetterSpacing float64 `json:"letterSpacing"`
}

// Length は、px で書く長さ(余白・角の丸み・大きさ)。APK では同じ数の dp にする。
// AndroidDP は、APK だけ別の値にするとき(押せる所は 48dp 以上、DESIGN.md の 7)。
type Length struct {
	Name      string `json:"name"`
	Role      string `json:"role,omitempty"`
	PX        int    `json:"px"`
	AndroidDP int    `json:"androidDp,omitempty"`
}

// DP は、APK での長さ(dp)。
func (l Length) DP() int {
	if l.AndroidDP > 0 {
		return l.AndroidDP
	}
	return l.PX
}

// Shadow は、ライトとダークの 1 組の影。
type Shadow struct {
	Name  string `json:"name"`
	Role  string `json:"role"`
	Light string `json:"light"`
	Dark  string `json:"dark"`
}

// Motion は、動きの長さ。
type Motion struct {
	Name string `json:"name"`
	MS   int    `json:"ms"`
}

var (
	nameRE   = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	hexRE    = regexp.MustCompile(`^#[0-9A-F]{6}$`)
	shadowRE = regexp.MustCompile(`^(none|[0-9a-z ()/%.,-]+)$`)
	// APK の elevation は、影の縦のずれ(2 つ目の値)から取る。影は "none" か "0 <縦>px ..." の形に限る。
	shadowYRE = regexp.MustCompile(`^0 ([0-9]+)px `)
	fontRE    = regexp.MustCompile(`^[A-Za-z0-9 -]+$`)
)

// 引用符で囲まずに書く、CSS の総称の字体の名前。
var genericFonts = map[string]bool{
	"serif": true, "sans-serif": true, "monospace": true, "system-ui": true,
	"ui-serif": true, "ui-sans-serif": true, "ui-monospace": true, "ui-rounded": true,
}

// Parse は、tokens.json を読んで確かめる。知らない項目があれば誤りにする。
func Parse(data []byte) (*Tokens, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var raw struct {
		Comment string `json:"_comment"`
		Tokens
	}
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("tokens: %w", err)
	}
	t := raw.Tokens
	if err := t.validate(); err != nil {
		return nil, fmt.Errorf("tokens: %w", err)
	}
	return &t, nil
}

func (t *Tokens) validate() error {
	var errs []error
	names := func(group string, list []string) {
		if len(list) == 0 {
			errs = append(errs, fmt.Errorf("%s: empty", group))
		}
		seen := map[string]bool{}
		for _, n := range list {
			if !nameRE.MatchString(n) {
				errs = append(errs, fmt.Errorf("%s: bad name %q", group, n))
			}
			if seen[n] {
				errs = append(errs, fmt.Errorf("%s: duplicate name %q", group, n))
			}
			seen[n] = true
		}
	}
	// 役割の文字は CSS と XML のコメントに書くので、コメントを閉じる並びと XML の特別な文字を断る。
	role := func(group, name, r string) {
		if strings.Contains(r, "*/") || strings.Contains(r, "--") || strings.ContainsAny(r, "<>&") {
			errs = append(errs, fmt.Errorf("%s.%s: role must not contain */, --, <, > or &", group, name))
		}
	}
	for _, c := range t.Colors {
		role("colors", c.Name, c.Role)
	}
	for _, ty := range t.Type {
		role("type", ty.Name, ty.Role)
	}
	for _, s := range t.Shadows {
		role("shadows", s.Name, s.Role)
	}
	for group, list := range map[string][]Length{"space": t.Space, "radius": t.Radius, "sizes": t.Sizes} {
		for _, l := range list {
			role(group, l.Name, l.Role)
		}
	}

	var n []string
	for _, c := range t.Colors {
		n = append(n, c.Name)
		for _, v := range []string{c.Light, c.Dark} {
			if !hexRE.MatchString(v) {
				errs = append(errs, fmt.Errorf("colors.%s: %q is not #RRGGBB (upper case)", c.Name, v))
			}
			if v == "#000000" {
				errs = append(errs, fmt.Errorf("colors.%s: pure black is not allowed", c.Name))
			}
		}
	}
	names("colors", n)

	n = nil
	for _, f := range t.Fonts {
		n = append(n, f.Name)
		if len(f.Stack) == 0 || !genericFonts[f.Stack[len(f.Stack)-1]] {
			errs = append(errs, fmt.Errorf("fonts.%s: must end with a generic family", f.Name))
		}
		for _, s := range f.Stack {
			if !fontRE.MatchString(s) {
				errs = append(errs, fmt.Errorf("fonts.%s: bad family %q", f.Name, s))
			}
		}
	}
	names("fonts", n)

	n = nil
	for _, ty := range t.Type {
		n = append(n, ty.Name)
		if ty.Size <= 0 || ty.Weight < 100 || ty.Weight > 900 || ty.Weight%100 != 0 {
			errs = append(errs, fmt.Errorf("type.%s: bad size or weight", ty.Name))
		}
		// DESIGN.md の 7: 本文の行の高さを 1.2 以下にしない。
		if ty.LineHeight <= 1.2 || ty.LetterSpacing < 0 {
			errs = append(errs, fmt.Errorf("type.%s: line height must be over 1.2 and letter spacing not negative", ty.Name))
		}
	}
	names("type", n)

	for group, list := range map[string][]Length{"space": t.Space, "radius": t.Radius, "sizes": t.Sizes} {
		n = nil
		for _, l := range list {
			n = append(n, l.Name)
			if l.PX <= 0 || l.AndroidDP < 0 {
				errs = append(errs, fmt.Errorf("%s.%s: must be positive", group, l.Name))
			}
		}
		names(group, n)
	}

	n = nil
	for _, s := range t.Shadows {
		n = append(n, s.Name)
		for _, v := range []string{s.Light, s.Dark} {
			if !shadowRE.MatchString(v) || (v != "none" && !shadowYRE.MatchString(v)) {
				errs = append(errs, fmt.Errorf("shadows.%s: bad value %q", s.Name, v))
			}
		}
	}
	names("shadows", n)

	n = nil
	for _, m := range t.Motion {
		n = append(n, m.Name)
		if m.MS <= 0 {
			errs = append(errs, fmt.Errorf("motion.%s: must be positive", m.Name))
		}
	}
	names("motion", n)
	return errors.Join(errs...)
}

func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func fontStack(stack []string) string {
	out := make([]string, len(stack))
	for i, s := range stack {
		if genericFonts[s] || !strings.ContainsAny(s, " ") {
			out[i] = s
		} else {
			out[i] = strconv.Quote(s)
		}
	}
	return strings.Join(out, ", ")
}

// CSS は、CSS 変数のファイルの中身を返す。同じ入力からは、いつも同じバイト列になる。
func (t *Tokens) CSS() []byte {
	var b bytes.Buffer
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	w("/* 作ったファイル。手で直さない。\n")
	w("   元: design/tokens.json  作り直し: go run ./cmd/gentokens */\n\n")
	w(":root {\n  color-scheme: light dark;\n\n")
	for _, c := range t.Colors {
		w("  --color-%s: %s; /* %s */\n", c.Name, c.Light, c.Role)
	}
	w("\n")
	for _, f := range t.Fonts {
		w("  --font-%s: %s;\n", f.Name, fontStack(f.Stack))
	}
	w("\n")
	for _, ty := range t.Type {
		w("  /* %s */\n", ty.Role)
		w("  --text-%s-size: %dpx;\n", ty.Name, ty.Size)
		w("  --text-%s-weight: %d;\n", ty.Name, ty.Weight)
		w("  --text-%s-line: %s;\n", ty.Name, num(ty.LineHeight))
		w("  --text-%s-tracking: %sem;\n", ty.Name, num(ty.LetterSpacing))
	}
	w("\n")
	for _, l := range t.Space {
		w("  --space-%s: %dpx;\n", l.Name, l.PX)
	}
	w("\n")
	for _, l := range t.Radius {
		w("  --radius-%s: %dpx; /* %s */\n", l.Name, l.PX, l.Role)
	}
	w("\n")
	for _, s := range t.Shadows {
		w("  --shadow-%s: %s; /* %s */\n", s.Name, s.Light, s.Role)
	}
	w("\n")
	for _, m := range t.Motion {
		w("  --motion-%s: %dms;\n", m.Name, m.MS)
	}
	w("\n")
	for _, l := range t.Sizes {
		w("  --size-%s: %dpx; /* %s */\n", l.Name, l.PX, l.Role)
	}
	w("}\n\n")
	w("@media (prefers-color-scheme: dark) {\n  :root {\n")
	for _, c := range t.Colors {
		if c.Dark != c.Light {
			w("    --color-%s: %s;\n", c.Name, c.Dark)
		}
	}
	for _, s := range t.Shadows {
		if s.Dark != s.Light {
			w("    --shadow-%s: %s;\n", s.Name, s.Dark)
		}
	}
	w("  }\n}\n")
	return b.Bytes()
}

// resName は、tokens.json の名前を Android のリソースの名前にする(- を _ に)。
func resName(parts ...string) string {
	return strings.ReplaceAll(strings.Join(parts, "_"), "-", "_")
}

// elevation は、影の縦のずれ(px)を dp の elevation にする。"none" は 0。
func elevation(shadow string) int {
	m := shadowYRE.FindStringSubmatch(shadow)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

const androidHeader = `<?xml version="1.0" encoding="utf-8"?>
<!-- 作ったファイル。手で直さない。
     元: design/tokens.json  作り直し: go run ./cmd/gentokens -->
<resources>
`

// Android は、APK の values(ライト)と values-night(ダーク)の中身を返す。
// 長さの px は dp に、文字の大きさの px は sp にする。字体は端末の標準を使うので書かない(DESIGN.md の 3.1)。
// 影は elevation(縦のずれの dp)だけを写す。ダークで影を弱めるのは、面の明るさの差で行う(DESIGN.md の 6)。
func (t *Tokens) Android() (light, dark []byte) {
	var b bytes.Buffer
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	w("%s", androidHeader)
	for _, c := range t.Colors {
		w("    <!-- %s -->\n", c.Role)
		w("    <color name=\"%s\">%s</color>\n", resName(c.Name), c.Light)
	}
	w("\n")
	for _, ty := range t.Type {
		w("    <!-- %s -->\n", ty.Role)
		w("    <dimen name=\"%s\">%dsp</dimen>\n", resName("text", ty.Name, "size"), ty.Size)
		w("    <dimen name=\"%s\">%ssp</dimen>\n", resName("text", ty.Name, "line"), num(math.Round(float64(ty.Size)*ty.LineHeight*100)/100))
		w("    <integer name=\"%s\">%d</integer>\n", resName("text", ty.Name, "weight"), ty.Weight)
		w("    <item name=\"%s\" format=\"float\" type=\"dimen\">%s</item>\n", resName("text", ty.Name, "tracking"), num(ty.LetterSpacing))
	}
	w("\n")
	for _, l := range t.Space {
		w("    <dimen name=\"%s\">%ddp</dimen>\n", resName("space", l.Name), l.DP())
	}
	w("\n")
	for _, l := range t.Radius {
		w("    <dimen name=\"%s\">%ddp</dimen> <!-- %s -->\n", resName("radius", l.Name), l.DP(), l.Role)
	}
	w("\n")
	for _, s := range t.Shadows {
		w("    <dimen name=\"%s\">%ddp</dimen> <!-- %s -->\n", resName("elevation", s.Name), elevation(s.Light), s.Role)
	}
	w("\n")
	for _, m := range t.Motion {
		w("    <integer name=\"%s\">%d</integer>\n", resName("motion", m.Name), m.MS)
	}
	w("\n")
	for _, l := range t.Sizes {
		w("    <dimen name=\"%s\">%ddp</dimen> <!-- %s -->\n", resName("size", l.Name), l.DP(), l.Role)
	}
	w("</resources>\n")
	light = bytes.Clone(b.Bytes())

	b.Reset()
	w("%s", androidHeader)
	for _, c := range t.Colors {
		if c.Dark != c.Light {
			w("    <color name=\"%s\">%s</color>\n", resName(c.Name), c.Dark)
		}
	}
	w("</resources>\n")
	dark = bytes.Clone(b.Bytes())
	return light, dark
}

func main() {
	in := flag.String("in", "design/tokens.json", "the tokens table")
	out := flag.String("out", "internal/web/static/css/tokens.css", "the CSS file to write")
	res := flag.String("android-res", "android/app/src/main/res", "the APK resource folder to write values/tokens.xml and values-night/tokens.xml into")
	check := flag.Bool("check", false, "do not write; fail if a generated file is not up to date")
	flag.Parse()
	if err := run(*in, *out, *res, *check); err != nil {
		fmt.Fprintln(os.Stderr, "gentokens:", err)
		os.Exit(1)
	}
}

func run(in, cssOut, resDir string, check bool) error {
	data, err := os.ReadFile(in)
	if err != nil {
		return err
	}
	t, err := Parse(data)
	if err != nil {
		return err
	}
	light, dark := t.Android()
	files := []struct {
		path string
		data []byte
	}{
		{cssOut, t.CSS()},
		{filepath.Join(resDir, "values", "tokens.xml"), light},
		{filepath.Join(resDir, "values-night", "tokens.xml"), dark},
	}
	var errs []error
	for _, f := range files {
		if check {
			have, err := os.ReadFile(f.path)
			if err != nil {
				errs = append(errs, err)
			} else if !bytes.Equal(have, f.data) {
				errs = append(errs, fmt.Errorf("%s is out of date; run: go run ./cmd/gentokens", f.path))
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(f.path, f.data, 0o644); err != nil {
			return err
		}
	}
	return errors.Join(errs...)
}

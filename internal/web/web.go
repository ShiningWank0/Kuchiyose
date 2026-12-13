// Package web は、Web の画面の静的ファイル(CSS・JS・アイコン)とテンプレートを持つ。
//
// 静的ファイルはバイナリに埋め込み、起動のときに一度だけ gzip で縮めて中身のハッシュを取る。
// 画面は /static/<名前>?v=<ハッシュ> で参照するので、中身を変えれば URL も変わり、古いものは残らない。
package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
)

//go:embed static
var staticFS embed.FS

//go:embed templates
var templateFS embed.FS

// StaticPrefix は、静的ファイルを配るパスの頭。
const StaticPrefix = "/static/"

// ImmutableCacheControl は、URL のハッシュが今の中身と合うときに付ける Cache-Control。
// 認証の内側のものなので、共有のキャッシュには残させない(private)。
const ImmutableCacheControl = "private, max-age=31536000, immutable"

// 埋め込むファイルの種類。知らない拡張子のファイルを置くと New が誤りを返す。
var contentTypes = map[string]string{
	".css": "text/css; charset=utf-8",
	".js":  "text/javascript; charset=utf-8",
	".svg": "image/svg+xml",
}

type asset struct {
	body  []byte
	gz    []byte
	hash  string
	ctype string
}

// Web は、静的ファイルと画面のテンプレート。
type Web struct {
	assets map[string]*asset // 鍵は static/ からの相対パス(例 "css/app.css")
	pages  map[string]*template.Template
	vendor *vendorSet
}

// New は、埋め込んだファイルを読み、縮め、テンプレートを組む。
func New() (*Web, error) {
	wb := &Web{assets: map[string]*asset{}, pages: map[string]*template.Template{}}
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	err = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		ctype, ok := contentTypes[path.Ext(p)]
		if !ok {
			return fmt.Errorf("web: unknown file type: %s", p)
		}
		body, err := fs.ReadFile(sub, p)
		if err != nil {
			return err
		}
		gz, err := gzipBytes(body)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		wb.assets[p] = &asset{body: body, gz: gz, hash: hex.EncodeToString(sum[:])[:16], ctype: ctype}
		return nil
	})
	if err != nil {
		return nil, err
	}

	if wb.vendor, err = loadVendor(); err != nil {
		return nil, err
	}

	funcs := template.FuncMap{"asset": wb.AssetURL, "tate": Tate}
	layout, err := template.New("layout.html").Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/icons.html", "templates/parts.html")
	if err != nil {
		return nil, err
	}
	pages, err := fs.Glob(templateFS, "templates/page_*.html")
	if err != nil {
		return nil, err
	}
	for _, p := range pages {
		t, err := template.Must(layout.Clone()).ParseFS(templateFS, p)
		if err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(strings.TrimPrefix(path.Base(p), "page_"), ".html")
		wb.pages[name] = t
	}
	return wb, nil
}

func gzipBytes(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	// 時刻やファイル名は書かないので、同じ中身からは同じバイト列になる。
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(b); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// AssetURL は、静的ファイルの、中身のハッシュを付けた URL を返す(テンプレートの asset)。
func (wb *Web) AssetURL(name string) (string, error) {
	a, ok := wb.assets[name]
	if !ok {
		return "", fmt.Errorf("web: no such asset: %s", name)
	}
	return StaticPrefix + name + "?v=" + a.hash, nil
}

// GzipSize は、静的ファイルの gzip 後の大きさを返す(軽さの確かめ用)。
func (wb *Web) GzipSize(name string) (int, bool) {
	a, ok := wb.assets[name]
	if !ok {
		return 0, false
	}
	return len(a.gz), true
}

// Assets は、埋め込んだ静的ファイルの名前を返す。
func (wb *Web) Assets() []string {
	names := make([]string, 0, len(wb.assets))
	for n := range wb.assets {
		names = append(names, n)
	}
	return names
}

// ServeStatic は、GET /static/ の処理。
//
//   - ?v= が今の中身のハッシュと合えば長く残させる。合わない(古い HTML から来た)ときは毎回確かめさせる。
//   - gzip を受け付けるなら、縮めておいたものを返す。
func (wb *Web) ServeStatic(w http.ResponseWriter, r *http.Request) {
	name, ok := strings.CutPrefix(r.URL.Path, StaticPrefix)
	a := wb.assets[name]
	if !ok || a == nil {
		http.NotFound(w, r)
		return
	}
	cc := "no-cache"
	if r.URL.Query().Get("v") == a.hash {
		cc = ImmutableCacheControl
	}
	serveAsset(w, r, a, cc)
}

// serveAsset は、縮めておいたもの(gzip を受け付けるとき)かそのままを、ETag を付けて返す。
func serveAsset(w http.ResponseWriter, r *http.Request, a *asset, cacheControl string) {
	h := w.Header()
	h.Set("Content-Type", a.ctype)
	h.Add("Vary", "Accept-Encoding")
	h.Set("Cache-Control", cacheControl)
	body, etag := a.body, `"`+a.hash+`"`
	if acceptsGzip(r.Header.Get("Accept-Encoding")) {
		body, etag = a.gz, `"`+a.hash+`-gz"`
		h.Set("Content-Encoding", "gzip")
	}
	h.Set("ETag", etag)
	if inm := r.Header.Get("If-None-Match"); inm != "" && etagMatches(inm, etag) {
		h.Del("Content-Type")
		h.Del("Content-Encoding")
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

// acceptsGzip は、Accept-Encoding が gzip(または *)を q=0 でなく含むかを返す。
func acceptsGzip(header string) bool {
	for part := range strings.SplitSeq(header, ",") {
		coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		coding = strings.ToLower(strings.TrimSpace(coding))
		if coding != "gzip" && coding != "*" {
			continue
		}
		q := 1.0
		for p := range strings.SplitSeq(params, ";") {
			k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
			if strings.EqualFold(k, "q") {
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					q = f
				}
			}
		}
		if q > 0 {
			return true
		}
	}
	return false
}

func etagMatches(header, etag string) bool {
	for t := range strings.SplitSeq(header, ",") {
		t = strings.TrimPrefix(strings.TrimSpace(t), "W/")
		if t == etag || t == "*" {
			return true
		}
	}
	return false
}

// Tab は、持ち方のタブの 1 つ。
type Tab struct {
	Label   string
	Href    string
	Current bool
	// Count は、タブの横に出す件数。0 なら出さない。
	Count int
}

// Page は、共通の枠に渡すもの。Data は、それぞれの画面のもの。
type Page struct {
	Title string
	// Nav は、見出しの帯で今いる所("books"・"series"・"new"・"releases"・"scan"・"settings")。
	Nav string
	// NewReleases は、答えていない新刊の数(§15: 見出しの帯に数字で出す)。0 なら出さない。
	NewReleases int
	// Notice は、上に出す短い知らせ(保存した、など)。
	Notice string
	// Heading は、タブの上に出す大きな見出し(明朝)。空なら出さない(画面が自分で見出しを書く)。
	Heading string
	// HeadingNote は、大きな見出しの横の短い補足(「9 冊」など)。
	HeadingNote string
	// Tabs が空なら、タブを出さない。
	Tabs []Tab
	// TabsLabel は、タブの並びの名前(読み上げ用)。空なら「持ち方」。
	TabsLabel string
	// Scripts は、その画面でだけ読む static/ の JS(例 "js/scan.js")。共通の js/app.js の後に読む。
	Scripts []string
	Data    any
}

// RenderPart は、画面 page のテンプレートの中の部品 part だけを返す(共通の枠なし)。
// JS が画面の一部を差し替えるのに使う。
func (wb *Web) RenderPart(w http.ResponseWriter, status int, page, part string, data any) error {
	t, ok := wb.pages[page]
	if !ok {
		return fmt.Errorf("web: no such page: %s", page)
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, part, data); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(status)
	_, err := w.Write(buf.Bytes())
	return err
}

// Render は、画面を HTML で返す。描き終えてから書くので、途中で誤りが起きても半端な HTML は返さない。
func (wb *Web) Render(w http.ResponseWriter, status int, name string, p Page) error {
	t, ok := wb.pages[name]
	if !ok {
		return fmt.Errorf("web: no such page: %s", name)
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout.html", p); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(status)
	_, err := w.Write(buf.Bytes())
	return err
}

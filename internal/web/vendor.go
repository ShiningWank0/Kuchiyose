package web

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"

	"kuchiyose/internal/web/thirdparty"
)

// VendorPrefix は、外の部品を配るパスの頭。/vendor/<名前>/<版>/<部品の中のパス>。
// 版がパスに入り、中身は一覧の SHA-256 で確かめてあるので、どれも長く残させる。
const VendorPrefix = "/vendor/"

var vendorTypes = map[string]string{
	".js":   "text/javascript; charset=utf-8",
	".wasm": "application/wasm",
	"":      "text/plain; charset=utf-8", // LICENSE など
}

// VendorPackage は、外の部品の 1 つ(「このアプリについて」の画面にも出す)。
type VendorPackage struct {
	Name, Version, Published, License, Homepage, Purpose string
	// Available は、ファイルが全部そろって埋め込まれていること。go test やコンテナの外のビルドでは false。
	Available bool
	// Includes は、この部品の中に入っている別の OSS(著作権表示のファイルは Path)。
	Includes []thirdparty.Include
}

// URL は、部品の中のパス p を配る URL を返す。
func (v VendorPackage) URL(p string) string {
	return VendorPrefix + v.Name + "/" + v.Version + "/" + p
}

type vendorSet struct {
	pkgs  []VendorPackage
	files map[string]*asset // 鍵は "<名前>/<版>/<パス>"
}

// loadVendor は、一覧と、埋め込んだファイルを読む。置いてあるファイルのハッシュが一覧と違えば誤り
// (取ってきた後に変わったものを配らない)。部品のファイルが 1 つでも無ければ、その部品は使えないものにする。
func loadVendor() (*vendorSet, error) {
	m, err := thirdparty.Load()
	if err != nil {
		return nil, err
	}
	return loadVendorFrom(m, thirdparty.FS)
}

func loadVendorFrom(m *thirdparty.Manifest, fsys fs.FS) (*vendorSet, error) {
	vs := &vendorSet{files: map[string]*asset{}}
	for _, p := range m.Packages {
		vp := VendorPackage{Name: p.Name, Version: p.Version, Published: p.Published, License: p.License,
			Homepage: p.Homepage, Purpose: p.Purpose, Available: true, Includes: p.Includes}
		found := map[string]*asset{}
		for _, f := range p.Files {
			body, err := fs.ReadFile(fsys, p.Dest(f))
			if errors.Is(err, fs.ErrNotExist) {
				vp.Available = false
				continue
			}
			if err != nil {
				return nil, err
			}
			sum := sha256.Sum256(body)
			if hex.EncodeToString(sum[:]) != f.SHA256 {
				return nil, fmt.Errorf("web: %s %s does not match its sha256 in the manifest", p.Name, f.Path)
			}
			ctype, ok := vendorTypes[path.Ext(f.Path)]
			if !ok {
				return nil, fmt.Errorf("web: unknown file type: %s %s", p.Name, f.Path)
			}
			gz, err := gzipBytes(body)
			if err != nil {
				return nil, err
			}
			found[p.Name+"/"+p.Version+"/"+f.Path] = &asset{body: body, gz: gz, hash: f.SHA256[:16], ctype: ctype}
		}
		if vp.Available {
			for k, a := range found {
				vs.files[k] = a
			}
		}
		vs.pkgs = append(vs.pkgs, vp)
	}
	return vs, nil
}

// Vendor は、名前 name の外の部品を返す。
func (wb *Web) Vendor(name string) (VendorPackage, bool) {
	for _, p := range wb.vendor.pkgs {
		if p.Name == name {
			return p, true
		}
	}
	return VendorPackage{}, false
}

// VendorPackages は、外の部品の一覧を返す。
func (wb *Web) VendorPackages() []VendorPackage {
	return append([]VendorPackage(nil), wb.vendor.pkgs...)
}

// ServeVendor は、GET /vendor/ の処理。
func (wb *Web) ServeVendor(w http.ResponseWriter, r *http.Request) {
	key, ok := strings.CutPrefix(r.URL.Path, VendorPrefix)
	a := wb.vendor.files[key]
	if !ok || a == nil {
		http.NotFound(w, r)
		return
	}
	serveAsset(w, r, a, ImmutableCacheControl)
}

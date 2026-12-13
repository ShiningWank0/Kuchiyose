// Package thirdparty は、Web の外の部品(§21.3)の一覧(manifest.json)と、ビルドのときに取ってきたファイルを持つ。
//
// ファイルは cmd/fetchassets が manifest.json の url から取ってきて sha256 を確かめ、このフォルダーの
// <name>/<path> に置く。リポジトリには入れない(.gitignore)。置いていなければ、その部品は使えないものとして扱う
// (go test やコンテナの外のビルドでは無い)。
package thirdparty

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// FS は、このフォルダー(manifest.json と、取ってきたファイル)。
//
//go:embed *
var FS embed.FS

// Manifest は manifest.json の形。
type Manifest struct {
	Packages []Package `json:"packages"`
}

// Package は、1 つの部品。
type Package struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Published string `json:"published"`
	License   string `json:"license"`
	Homepage  string `json:"homepage"`
	Purpose   string `json:"purpose"`
	Files     []File `json:"files"`
}

// File は、部品の 1 つのファイル。
type File struct {
	// 部品の中のパス(置く場所と、配るパスに使う)。
	Path   string `json:"path"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Dest は、このフォルダーの中の置き場所(<name>/<path>)。
func (p Package) Dest(f File) string { return p.Name + "/" + f.Path }

var (
	nameRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	versionRE = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	shaRE     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	dateRE    = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	// GitHub のリリースのファイル(このリポジトリの CI で作った OpenCV.js など)。タグの名前は <名前>-<版>-<作り直しの番号>。
	releaseRE = regexp.MustCompile(`^https://github\.com/[A-Za-z0-9-]+/[A-Za-z0-9._-]+/releases/download/([a-z0-9._-]+)/[A-Za-z0-9._-]+$`)
)

// urlNamesVersion は、url が版 p.Version のファイルを指すか。npm の CDN の形(<名前>@<版>/…)か、
// GitHub のリリースの形(タグが <名前>-<版>-<番号>)のどちらか。
func urlNamesVersion(p Package, url string) bool {
	if strings.Contains(url, "@"+p.Version+"/") {
		return true
	}
	m := releaseRE.FindStringSubmatch(url)
	if m == nil {
		return false
	}
	rest, ok := strings.CutPrefix(m[1], p.Name+"-"+p.Version+"-")
	return ok && rest != "" && strings.Trim(rest, "0123456789") == ""
}

// Parse は、manifest.json を読んで確かめる。版は範囲でなく 1 つに固定し、URL は https で、その版を指すこと
// (urlNamesVersion)。
func Parse(data []byte) (*Manifest, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var raw struct {
		Comment string `json:"_comment"`
		Manifest
	}
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	m := raw.Manifest
	seen := map[string]bool{}
	for _, p := range m.Packages {
		if !nameRE.MatchString(p.Name) || seen[p.Name] {
			return nil, fmt.Errorf("manifest: bad or duplicate name %q", p.Name)
		}
		seen[p.Name] = true
		if !versionRE.MatchString(p.Version) || !dateRE.MatchString(p.Published) || p.License == "" {
			return nil, fmt.Errorf("manifest: %s: version must be exact, published YYYY-MM-DD, license set", p.Name)
		}
		if len(p.Files) == 0 {
			return nil, fmt.Errorf("manifest: %s: no files", p.Name)
		}
		paths := map[string]bool{}
		for _, f := range p.Files {
			clean := path.Clean(f.Path)
			if f.Path == "" || clean != f.Path || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") || paths[clean] {
				return nil, fmt.Errorf("manifest: %s: bad path %q", p.Name, f.Path)
			}
			paths[clean] = true
			if !strings.HasPrefix(f.URL, "https://") || !urlNamesVersion(p, f.URL) {
				return nil, fmt.Errorf("manifest: %s: url must be https and name the version: %q", p.Name, f.URL)
			}
			if !shaRE.MatchString(f.SHA256) || f.Size <= 0 {
				return nil, fmt.Errorf("manifest: %s: bad sha256 or size for %s", p.Name, f.Path)
			}
		}
	}
	return &m, nil
}

// Load は、埋め込んだ manifest.json を読む。
func Load() (*Manifest, error) {
	data, err := FS.ReadFile("manifest.json")
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

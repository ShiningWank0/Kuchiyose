package server

import (
	"net/http"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"

	"kuchiyose/internal/web"
)

type moduleRow struct{ Path, Version string }

type aboutData struct {
	Version   string
	GoVersion string
	Vendor    []web.VendorPackage
	Modules   []moduleRow
}

// handleAbout は、設定の中の「このアプリについて」(§5.3: NDL サーチの API を使っていることと、使っている外の部品)。
func (s *Server) handleAbout(w http.ResponseWriter, r *http.Request) {
	d := aboutData{Version: s.version, GoVersion: runtime.Version(), Vendor: s.ui.VendorPackages()}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, m := range bi.Deps {
			if m.Replace != nil {
				m = m.Replace
			}
			d.Modules = append(d.Modules, moduleRow{Path: m.Path, Version: m.Version})
		}
	}
	slices.SortFunc(d.Modules, func(a, b moduleRow) int { return strings.Compare(a.Path, b.Path) })
	s.render(w, r, http.StatusOK, "about", web.Page{Title: "このアプリについて", Data: d})
}

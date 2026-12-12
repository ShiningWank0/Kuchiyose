package server

import (
	"net/http"
	"net/url"

	"kuchiyose/internal/web"
)

// 持ち方のタブ(§11)。値は books.ownership と同じ。
var ownershipTabs = []struct {
	value, label string
	empty        emptyState
}{
	{"owned", "持っている", emptyState{
		Title:  "まだ本がありません",
		Text:   "バーコードを読むと、持っている本として登録します。",
		Action: &link{Label: "スキャンして登録", Href: "/scan"},
	}},
	{"wanted", "買う予定", emptyState{
		Title: "買う予定の本はありません",
		Text:  "書名で探して、買う予定に入れられます。",
	}},
	{"released", "手放した", emptyState{
		Title: "手放した本はありません",
		Text:  "手放した本は消さずに、ここに残ります。",
	}},
}

type link struct{ Label, Href string }

type emptyState struct {
	Title, Text string
	Action      *link
}

// homeData は、トップの画面に渡すもの。Books は本の一覧の PR で中身を入れる。
type homeData struct {
	Books []any
	Empty emptyState
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	current := r.URL.Query().Get("ownership")
	tabs := make([]web.Tab, len(ownershipTabs))
	data := homeData{Empty: ownershipTabs[0].empty}
	found := false
	for i, t := range ownershipTabs {
		href := "/"
		if i > 0 {
			href = "/?ownership=" + url.QueryEscape(t.value)
		}
		on := t.value == current || (current == "" && i == 0)
		if on {
			data.Empty, found = t.empty, true
		}
		tabs[i] = web.Tab{Label: t.label, Href: href, Current: on}
	}
	if !found {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if err := s.ui.Render(w, http.StatusOK, "home", web.Page{Tabs: tabs, Data: data}); err != nil {
		s.log.Error("render home", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

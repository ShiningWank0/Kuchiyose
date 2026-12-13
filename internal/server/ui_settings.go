package server

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"kuchiyose/internal/books"
	"kuchiyose/internal/config"
	"kuchiyose/internal/refresh"
	"kuchiyose/internal/web"
)

type settingsData struct {
	// 毎日の引き直し(§7)。Refresher が無ければ出さない。
	HasRefresh  bool
	RefreshTime string
	NextRun     string
	TimeZone    string
	Tags        int
	// サーバーの鍵の指紋(§19)。
	Fingerprint string
	// APK を登録できるか(公開するアドレスが決めてあるか、§19.3)。
	CanPair bool
	// 公開するアドレスを決める環境変数の名前(決めていないときの説明に出す)。
	OriginEnv string
}

// handleSettings は、設定の画面(毎日の引き直しの時刻・タグ・このアプリについて)。
func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d := settingsData{Fingerprint: s.Fingerprint(), TimeZone: time.Local.String(), CanPair: s.origin != "",
		OriginEnv: config.EnvPublicOrigin}
	if s.refresh != nil {
		t, err := s.refresh.Time(ctx)
		if err != nil {
			s.serverError(w, "refresh time", err)
			return
		}
		d.HasRefresh, d.RefreshTime = true, t
		if h, m, err := refresh.ParseTime(t); err == nil {
			d.NextRun = refresh.NextRun(s.now(), h, m, time.Local).Format("2006-01-02 15:04")
		}
	}
	tags, err := s.books.Tags(ctx)
	if err != nil {
		s.serverError(w, "tags", err)
		return
	}
	d.Tags = len(tags)
	s.render(w, r, http.StatusOK, "settings", web.Page{Title: "設定", Nav: "settings", Notice: noticeOf(r),
		Scripts: []string{"js/pair.js"}, Data: d})
}

// handleRefreshTime は、毎日の引き直しの時刻を変える(§7)。
func (s *Server) handleRefreshTime(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	if s.refresh == nil {
		http.Error(w, "refresh is not running", http.StatusNotFound)
		return
	}
	err := s.refresh.SetTime(r.Context(), r.PostForm.Get("time"))
	switch {
	case isInvalid(err):
		http.Redirect(w, r, "/settings?n=badtime", http.StatusSeeOther)
	case err != nil:
		s.serverError(w, "set refresh time", err)
	default:
		http.Redirect(w, r, "/settings?n=saved", http.StatusSeeOther)
	}
}

type tagRow struct {
	Name  string
	Books int
	Href  string
}

// handleTags は、タグの一覧と、名前の変更(§16.4)。
func (s *Server) handleTags(w http.ResponseWriter, r *http.Request) {
	tags, err := s.books.Tags(r.Context())
	if err != nil {
		s.serverError(w, "tags", err)
		return
	}
	var rows []tagRow
	for _, t := range tags {
		rows = append(rows, tagRow{Name: t.Name, Books: t.Books, Href: "/?" + url.Values{"tag": {t.Name}}.Encode()})
	}
	s.render(w, r, http.StatusOK, "tags", web.Page{Title: "タグ", Nav: "settings", Notice: noticeOf(r), Data: rows})
}

// handleTagRename は、タグの名前を変える(§16.4)。付けた本はそのまま。
func (s *Server) handleTagRename(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	err := s.books.RenameTag(r.Context(), r.PostForm.Get("old"), r.PostForm.Get("new"))
	n := "tagrenamed"
	switch {
	case errors.Is(err, books.ErrExists):
		n = "tagexists"
	case errors.Is(err, books.ErrNotFound):
		n = "tagmissing"
	case isInvalid(err):
		n = "badtag"
	case err != nil:
		s.serverError(w, "rename tag", err)
		return
	}
	http.Redirect(w, r, "/settings/tags?n="+n, http.StatusSeeOther)
}

package server

import (
	"errors"
	"net/http"
	"strconv"

	"kuchiyose/internal/books"
	"kuchiyose/internal/web"
)

// releaseRow は、新刊の一覧の 1 行。
type releaseRow struct {
	ID          int64
	Title       string
	Series      string
	Volume      string
	ReleaseDate string
	ISBN        string
	// 答えた新刊の画面だけ。
	AnswerLabel string
	AnsweredAt  string
	BookHref    string
	CanAdd      bool
}

type releasesData struct {
	Answered bool
	Rows     []releaseRow
	Empty    *emptyState
}

func releaseRowOf(r books.ListedRelease) releaseRow {
	row := releaseRow{ID: r.ID, Title: r.Title, Series: r.Series, Volume: r.Volume, ReleaseDate: r.ReleaseDate, ISBN: r.ISBN}
	if row.Title == "" {
		row.Title = r.Series
		if r.Volume != "" {
			row.Title += " " + r.Volume
		}
	}
	switch r.Answer {
	case books.ReleaseAdded:
		row.AnswerLabel = "買う予定に入れた"
		if r.BookID != "" {
			row.BookHref = bookHref(r.BookID, "")
		}
	case books.ReleaseDeclined:
		row.AnswerLabel = "入れない"
		row.CanAdd = true
	default:
		row.CanAdd = true
	}
	if !r.AnsweredAt.IsZero() {
		row.AnsweredAt = r.AnsweredAt.Local().Format("2006-01-02")
	}
	return row
}

// handleReleases は、新刊の一覧(§15)。?answered=1 なら答えた新刊。
func (s *Server) handleReleases(w http.ResponseWriter, r *http.Request) {
	answered := r.URL.Query().Get("answered") == "1"
	list, err := s.books.NewReleases(r.Context(), answered)
	if err != nil {
		s.serverError(w, "new releases", err)
		return
	}
	d := releasesData{Answered: answered}
	for _, nr := range list {
		d.Rows = append(d.Rows, releaseRowOf(nr))
	}
	if len(d.Rows) == 0 {
		if answered {
			d.Empty = &emptyState{Title: "答えた新刊はありません", Text: "新刊の一覧で「買う予定に入れる」か「入れない」を押した本が、ここに並びます。"}
		} else {
			d.Empty = &emptyState{Title: "答えていない新刊はありません",
				Text: "毎日の引き直しのついでに、持っているシリーズの、持っている最大の巻より後の巻を探します。"}
		}
	}
	tabs := []web.Tab{
		{Label: "まだ答えていない", Href: "/releases", Current: !answered},
		{Label: "答えた新刊", Href: "/releases?answered=1", Current: answered},
	}
	s.render(w, r, http.StatusOK, "releases", web.Page{Title: "新刊", Nav: "releases", Notice: noticeOf(r), Tabs: tabs, TabsLabel: "新刊", Data: d})
}

// handleReleaseAnswer は、新刊の「買う予定に入れる」「入れない」(§15)。
// 答えた新刊の画面からは、「入れない」にした本を買う予定に入れ直せる。
func (s *Server) handleReleaseAnswer(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.notFound(w, r)
		return
	}
	back := "/releases?"
	if r.PostForm.Get("from") == "answered" {
		back = "/releases?answered=1&"
	}
	var n string
	switch r.PostForm.Get("action") {
	case "add":
		_, err = s.books.AddReleaseToWanted(r.Context(), id)
		n = "releaseadded"
	case "decline":
		err = s.books.DeclineRelease(r.Context(), id)
		n = "releasedeclined"
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	switch {
	case errors.Is(err, books.ErrNotFound):
		s.notFound(w, r)
		return
	case errors.Is(err, books.ErrExists):
		n = "releaseanswered"
	case err != nil:
		s.serverError(w, "answer new release", err)
		return
	}
	http.Redirect(w, r, back+"n="+n, http.StatusSeeOther)
}

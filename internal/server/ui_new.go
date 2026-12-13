package server

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"kuchiyose/internal/books"
	"kuchiyose/internal/web"
)

// handleNewForm は、手入力の登録の画面(§8)。
func (s *Server) handleNewForm(w http.ResponseWriter, r *http.Request) {
	v := bookValues{Ownership: string(books.Owned), FormatPaper: true, Copies: "1"}
	if r.URL.Query().Get("ownership") == string(books.Wanted) {
		v.Ownership = string(books.Wanted)
	}
	s.renderNew(w, r, http.StatusOK, formData{V: v})
}

func (s *Server) renderNew(w http.ResponseWriter, r *http.Request, status int, d formData) {
	d.New = true
	d.Action = "/books"
	d.Cancel = "/"
	d.Owners = newOwnerships
	s.render(w, r, status, "form", web.Page{Title: "手動で登録", Nav: "new", Heading: addHeading, Tabs: addTabs("new"), TabsLabel: addTabsLabel, Data: d})
}

// handleCreate は、手入力の本を登録する。
// 持っている本・別の版・手放した本が見つかれば、先にそう出し、「それでも登録する」を押したときだけ登録する(§8 の 3)。
func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	v := valuesFromForm(r.PostForm)
	in, err := v.input()
	if err == nil && strings.TrimSpace(in.Title) == "" {
		err = fmt.Errorf("%w: title is required", books.ErrInvalid)
	}
	if err != nil {
		s.renderNew(w, r, http.StatusBadRequest, formData{V: v, Error: inputMessage(err)})
		return
	}
	if r.PostForm.Get("confirm") != "1" {
		c, err := s.books.Check(r.Context(), books.Probe{
			ISBN: in.ISBN, Title: in.Title, TitleReading: in.TitleReading,
			Series: in.Series, Volume: in.Volume, FirstAuthor: firstAuthor(in.Authors),
		})
		switch {
		case isInvalid(err):
			s.renderNew(w, r, http.StatusBadRequest, formData{V: v, Error: inputMessage(err)})
			return
		case err != nil:
			s.serverError(w, "check", err)
			return
		case c.Status != books.StatusNotOwned:
			s.renderNew(w, r, http.StatusOK, formData{V: v, Check: checkViewOf(c), Confirm: true})
			return
		}
	}
	res, err := s.books.AddManual(r.Context(), in)
	switch {
	case err == nil && res.MovedFromWanted:
		http.Redirect(w, r, bookHref(res.Book.ID, "moved"), http.StatusSeeOther)
	case err == nil:
		http.Redirect(w, r, bookHref(res.Book.ID, "added"), http.StatusSeeOther)
	case isInvalid(err):
		s.renderNew(w, r, http.StatusBadRequest, formData{V: v, Error: inputMessage(err)})
	default:
		s.serverError(w, "add book", err)
	}
}

func firstAuthor(as []books.Author) string {
	if len(as) == 0 {
		return ""
	}
	return as[0].Name
}

// seriesRow は、シリーズの一覧の 1 行と、シリーズの画面の見出し。
type seriesRow struct {
	Href, Name  string
	Owned       int
	OwnedMax    int
	KnownLatest int
	Missing     string // "2・5〜7" の形。抜けが無ければ空
	MissingMore int
}

// formatMissing は、抜けた巻の番号を、続く番号をまとめた形にする("2・5〜7")。
func formatMissing(ns []int) string {
	var parts []string
	for i := 0; i < len(ns); {
		j := i
		for j+1 < len(ns) && ns[j+1] == ns[j]+1 {
			j++
		}
		switch {
		case j == i:
			parts = append(parts, strconv.Itoa(ns[i]))
		case j == i+1:
			parts = append(parts, strconv.Itoa(ns[i]), strconv.Itoa(ns[j]))
		default:
			parts = append(parts, strconv.Itoa(ns[i])+"〜"+strconv.Itoa(ns[j]))
		}
		i = j + 1
	}
	return strings.Join(parts, "・")
}

type seriesListData struct {
	Rows  []seriesRow
	Empty *emptyState
}

type seriesData struct {
	S     seriesRow
	Books []bookRow
}

// handleSeries は、シリーズの一覧(key が無いとき)と、1 つのシリーズの画面(§12)。
func (s *Server) handleSeries(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	if key == "" {
		all, err := s.books.AllSeries(r.Context())
		if err != nil {
			s.serverError(w, "all series", err)
			return
		}
		d := seriesListData{}
		for _, x := range all {
			d.Rows = append(d.Rows, seriesRow{Href: seriesHref(x.Key), Name: x.Name, Owned: x.Owned, OwnedMax: x.OwnedMax,
				KnownLatest: x.KnownLatest, Missing: formatMissing(x.Missing), MissingMore: x.MissingMore})
		}
		if len(d.Rows) == 0 {
			d.Empty = &emptyState{Title: "シリーズはまだありません", Text: "シリーズ名の入った本を所持すると、ここに巻が並びます。"}
		}
		s.render(w, r, http.StatusOK, "series_list", web.Page{Title: "シリーズ", Nav: "series", Data: d})
		return
	}
	x, err := s.books.SeriesByKey(r.Context(), key)
	switch {
	case err == nil:
	case isNotFound(err):
		s.notFound(w, r)
		return
	default:
		s.serverError(w, "series", err)
		return
	}
	d := seriesData{S: seriesRow{Name: x.Name, Owned: len(x.Books), OwnedMax: x.OwnedMax, KnownLatest: x.KnownLatest,
		Missing: formatMissing(x.Missing), MissingMore: x.MissingMore}}
	for _, b := range x.Books {
		d.Books = append(d.Books, rowOf(b))
	}
	s.render(w, r, http.StatusOK, "series", web.Page{Title: x.Name, Nav: "series", Data: d})
}

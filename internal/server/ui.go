package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"kuchiyose/internal/books"
	"kuchiyose/internal/web"
)

// 持ち方のタブ(§11)。値は books.Ownership。
var ownershipTabs = []struct {
	value books.Ownership
	empty emptyState
}{
	{books.Owned, emptyState{
		Title: "まだ本がありません",
		Text:  "バーコードを読むか、手で入力して登録します。",
		Actions: []link{
			{Label: "スキャンして登録", Href: "/scan", Primary: true, Icon: "scan"},
			{Label: "手で入力して登録", Href: "/books/new"},
		},
	}},
	{books.Wanted, emptyState{
		Title: "買う予定の本はありません",
		Text:  "書名で探すか、手で入力して、買う予定に入れられます。",
		Actions: []link{
			{Label: "書名で探して入れる", Href: "/search", Primary: true},
			{Label: "手で入力して入れる", Href: "/books/new?ownership=wanted"},
		},
	}},
	{books.Released, emptyState{
		Title: "手放した本はありません",
		Text:  "手放した本は消さずに、ここに残ります。",
	}},
}

type link struct {
	Label, Href string
	Primary     bool
	Icon        string
}

type emptyState struct {
	Title, Text string
	Actions     []link
}

// listQuery は、一覧の URL の条件。知らない値は、絞り込まない値として読む。
type listQuery struct {
	Ownership books.Ownership
	Text      string
	Format    books.Format
	Read      string // "" ・ "0"(まだ読んでいない)・ "1"(読んだ)
	Tags      []string
	Sort      books.SortKey
	Desc      bool
	Page      int // 1 から
}

func parseListQuery(q url.Values) (listQuery, bool) {
	lq := listQuery{Ownership: books.Owned, Text: q.Get("q"), Tags: q["tag"], Sort: books.SortTitle, Page: 1}
	if o := q.Get("ownership"); o != "" {
		if _, ok := ownershipLabels[books.Ownership(o)]; !ok {
			return lq, false
		}
		lq.Ownership = books.Ownership(o)
	}
	switch f := books.Format(q.Get("format")); f {
	case books.FormatPaper, books.FormatEbook:
		lq.Format = f
	}
	switch r := q.Get("read"); r {
	case "0", "1":
		lq.Read = r
	}
	switch s := books.SortKey(q.Get("sort")); s {
	case books.SortAuthor, books.SortCreated, books.SortReleased:
		lq.Sort = s
	}
	lq.Desc = q.Get("desc") == "1"
	if p, err := strconv.Atoi(q.Get("page")); err == nil && p > 1 {
		lq.Page = p
	}
	return lq, true
}

// values は、条件を URL の形に戻す。既定の値は書かない。
func (lq listQuery) values() url.Values {
	v := url.Values{}
	if lq.Ownership != books.Owned {
		v.Set("ownership", string(lq.Ownership))
	}
	if lq.Text != "" {
		v.Set("q", lq.Text)
	}
	if lq.Format != books.FormatAny {
		v.Set("format", string(lq.Format))
	}
	if lq.Read != "" {
		v.Set("read", lq.Read)
	}
	for _, t := range lq.Tags {
		v.Add("tag", t)
	}
	if lq.Sort != "" && lq.Sort != books.SortTitle {
		v.Set("sort", string(lq.Sort))
	}
	if lq.Desc {
		v.Set("desc", "1")
	}
	if lq.Page > 1 {
		v.Set("page", strconv.Itoa(lq.Page))
	}
	return v
}

func (lq listQuery) href() string {
	if v := lq.values().Encode(); v != "" {
		return "/?" + v
	}
	return "/"
}

func (lq listQuery) filtered() bool {
	return lq.Text != "" || lq.Format != "" || lq.Read != "" || len(lq.Tags) > 0
}

type tagOption struct {
	Name    string
	Books   int
	Checked bool
}

type bookRow struct {
	ID, Href, Title, Series, Volume, EditionName string
	// 表紙の URL。無ければ空(タイトルの文字で作った無地の表紙を出す)。
	Cover string
	Marks []string
}

func rowOf(b *books.Book) bookRow {
	r := bookRow{ID: b.ID, Href: bookHref(b.ID, ""), Title: b.Title, Series: b.Series, Volume: b.Volume,
		EditionName: b.EditionName, Cover: books.CoverURL(b)}
	if r.Title == "" {
		r.Title = "(タイトルなし)"
	}
	if b.FormatEbook {
		r.Marks = append(r.Marks, formatLabel(b))
	}
	if b.Ownership == books.Owned && b.IsRead {
		r.Marks = append(r.Marks, "読んだ")
	}
	if b.InfoStatus == books.Pending {
		r.Marks = append(r.Marks, "情報待ち")
	}
	return r
}

// listData は、一覧の画面に渡すもの。
type listData struct {
	Q                  listQuery
	Ownership          string
	Tags               []tagOption
	Books              []bookRow
	Total, From, To    int
	PrevHref, NextHref string
	Empty              *emptyState
	Sorts              []option
	Filtered           bool
}

type option struct{ Value, Label string }

var sortOptions = []option{
	{string(books.SortTitle), "タイトル"},
	{string(books.SortAuthor), "著者"},
	{string(books.SortCreated), "登録日"},
	{string(books.SortReleased), "発売日"},
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	lq, ok := parseListQuery(r.URL.Query())
	if !ok {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	query := books.Query{
		Text: lq.Text, Ownership: lq.Ownership, Format: lq.Format, Tags: lq.Tags,
		Sort: lq.Sort, Desc: lq.Desc, Limit: books.DefaultLimit, Offset: (lq.Page - 1) * books.DefaultLimit,
	}
	if lq.Read != "" {
		read := lq.Read == "1"
		query.Read = &read
	}
	page, err := s.books.List(r.Context(), query)
	if err != nil {
		s.serverError(w, "list books", err)
		return
	}
	// ページが終わりを越えていたら、最後のページへ。
	if len(page.Books) == 0 && page.Total > 0 && lq.Page > 1 {
		lq.Page = (page.Total + books.DefaultLimit - 1) / books.DefaultLimit
		http.Redirect(w, r, lq.href(), http.StatusSeeOther)
		return
	}
	tags, err := s.books.Tags(r.Context())
	if err != nil {
		s.serverError(w, "list tags", err)
		return
	}

	d := listData{Q: lq, Ownership: string(lq.Ownership), Total: page.Total, Sorts: sortOptions, Filtered: lq.filtered()}
	for _, t := range tags {
		d.Tags = append(d.Tags, tagOption{Name: t.Name, Books: t.Books, Checked: slices.Contains(lq.Tags, t.Name)})
	}
	for _, b := range page.Books {
		d.Books = append(d.Books, rowOf(b))
	}
	if len(page.Books) > 0 {
		d.From = query.Offset + 1
		d.To = query.Offset + len(page.Books)
		if lq.Page > 1 {
			prev := lq
			prev.Page--
			d.PrevHref = prev.href()
		}
		if d.To < page.Total {
			next := lq
			next.Page++
			d.NextHref = next.href()
		}
	}

	tabs := make([]web.Tab, len(ownershipTabs))
	for i, t := range ownershipTabs {
		tq := lq
		tq.Ownership, tq.Page = t.value, 1
		tabs[i] = web.Tab{Label: ownershipLabels[t.value], Href: tq.href(), Current: t.value == lq.Ownership}
		if t.value == lq.Ownership && page.Total == 0 {
			e := t.empty
			if d.Filtered {
				e = emptyState{Title: "条件に合う本はありません", Text: "検索の言葉や絞り込みを変えてみてください。",
					Actions: []link{{Label: "条件を外す", Href: listQuery{Ownership: lq.Ownership, Page: 1}.href()}}}
			}
			d.Empty = &e
		}
	}
	s.render(w, r, http.StatusOK, "home", web.Page{Nav: "books", Tabs: tabs, Notice: noticeOf(r), Data: d})
}

// render は、画面を返す。描けなければ 500。
func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, name string, p web.Page) {
	// 答えていない新刊の数は、どの画面でも見出しの帯に出す(§15)。数えられなくても画面は出す。
	if r != nil {
		n, err := s.books.UnansweredReleases(r.Context())
		if err != nil {
			s.log.Warn("count new releases", "err", err)
		}
		p.NewReleases = n
	}
	if err := s.ui.Render(w, status, name, p); err != nil {
		s.log.Error("render", "page", name, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}

func (s *Server) serverError(w http.ResponseWriter, what string, err error) {
	s.log.Error(what, "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

// errorPage は、見つからないときなどの画面。
func (s *Server) errorPage(w http.ResponseWriter, r *http.Request, status int, title, text string) {
	s.render(w, r, status, "error", web.Page{Title: title, Data: emptyState{Title: title, Text: text,
		Actions: []link{{Label: "一覧へ戻る", Href: "/"}}}})
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.errorPage(w, r, http.StatusNotFound, "見つかりません", "消されたか、アドレスが違うようです。")
}

// bookOr404 は、本を読む。無ければ 404 の画面を返して nil。
func (s *Server) bookOr404(w http.ResponseWriter, r *http.Request) *books.Book {
	b, err := s.books.Get(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, books.ErrNotFound):
		s.notFound(w, r)
		return nil
	case err != nil:
		s.serverError(w, "get book", err)
		return nil
	}
	return b
}

func bookHref(id, notice string) string {
	if notice == "" {
		return "/books/" + url.PathEscape(id)
	}
	return fmt.Sprintf("/books/%s?n=%s", url.PathEscape(id), notice)
}

func isNotFound(err error) bool { return errors.Is(err, books.ErrNotFound) }

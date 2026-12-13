package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"kuchiyose/internal/books"
	"kuchiyose/internal/sources"
	"kuchiyose/internal/web"
)

// maxTitleQuery は、書名で探すときの書名の長さの上限(文字)。
const maxTitleQuery = 200

// titleSource は、書名で探す情報源(sources.Client.SearchTitle と同じ選び方)。
func titleSource(q string) string {
	if sources.ContainsJapanese(q) {
		return sources.NDL
	}
	return sources.OpenLibrary
}

// searchHit は、書名で探した結果の 1 冊。
type searchHit struct {
	Index       int
	Title       string
	Subtitle    string
	Series      string
	Volume      string
	Authors     string
	Publisher   string
	ReleaseDate string
	ISBN        string
	Check       *checkView
}

type searchData struct {
	Q string
	// 入れ方(§14・§16.1)。電子版で持っている本を入れるときは、持っている・電子を選ぶ。
	Ownership   string
	FormatPaper bool
	FormatEbook bool
	Searched    bool
	Hits        []searchHit
	Note        string
	Error       string
	NoSources   bool
}

// searchPrefs は、入れ方(持ち方と形)を読む。形を 1 つも選んでいなければ紙。
func searchPrefs(v url.Values) (books.Ownership, bool, bool) {
	o := books.Wanted
	if books.Ownership(v.Get("ownership")) == books.Owned {
		o = books.Owned
	}
	paper, ebook := v.Get("paper") == "1", v.Get("ebook") == "1"
	if !paper && !ebook {
		paper = true
	}
	return o, paper, ebook
}

// handleSearch は、書名で探して入れる画面(§14・§16.1)。外への問い合わせは「探す」を押したときだけ
// (?q= が付いたとき)。少し前に同じ書名で探した結果があれば、問い合わせずにそれを使う。
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	o, paper, ebook := searchPrefs(v)
	d := searchData{Q: strings.TrimSpace(v.Get("q")), Ownership: string(o), FormatPaper: paper, FormatEbook: ebook,
		NoSources: s.src == nil}
	if d.Q != "" && !d.NoSources {
		d.Searched = true
		if len([]rune(d.Q)) > maxTitleQuery {
			d.Error = "書名が長すぎます。"
		} else {
			recs, note := s.searchTitle(r.Context(), d.Q)
			d.Note = note
			for i, rec := range recs {
				d.Hits = append(d.Hits, s.searchHitOf(r.Context(), i, rec))
			}
		}
	}
	s.render(w, r, http.StatusOK, "search", web.Page{Title: "書名から検索", Nav: "scan", Heading: addHeading, Tabs: addTabs("search"), TabsLabel: addTabsLabel, Notice: noticeOf(r), Data: d})
}

// searchTitle は、書名で探す。少し前(storedFresh)に保存した結果があればそれを使い、無ければ問い合わせて保存する。
func (s *Server) searchTitle(ctx context.Context, q string) ([]sources.Record, string) {
	if recs, ok := s.storedTitleSearch(ctx, q); ok {
		if len(recs) == 0 {
			return nil, "見つかりませんでした。書名の一部だけで検索すると見つかることがあります。"
		}
		return recs, ""
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	res := s.src.SearchTitle(ctx, q)
	if err := s.books.SaveSourceResult(context.WithoutCancel(ctx), res); err != nil {
		s.log.Error("save source result", "source", res.Source, "err", err)
	}
	switch res.Outcome {
	case sources.Found:
		return res.Records, ""
	case sources.NotFound:
		return nil, "見つかりませんでした。書名の一部だけで検索すると見つかることがあります。"
	}
	s.log.Warn("title search failed", "source", res.Source, "err", res.Err)
	if errors.Is(res.Err, sources.ErrThrottled) {
		return nil, sourceLabel(res.Source) + "が混雑しています。しばらく待ってから、もう一度検索してください。"
	}
	return nil, sourceLabel(res.Source) + "への問い合わせに失敗しました。しばらく待ってから、もう一度検索してください。"
}

// storedTitleSearch は、少し前に保存した、書名 q で探した結果を読む。使える結果が無ければ ok = false。
func (s *Server) storedTitleSearch(ctx context.Context, q string) ([]sources.Record, bool) {
	src := titleSource(q)
	sr, err := s.books.SourceResult(ctx, src, "title", q)
	if err != nil || time.Since(sr.FetchedAt) > storedFresh || sr.Outcome == sources.Failed {
		return nil, false
	}
	if sr.Outcome != sources.Found {
		return nil, true
	}
	recs, err := sources.RecordsFromPayload(src, "title", q, sr.Payload)
	if err != nil {
		return nil, false
	}
	return recs, true
}

func (s *Server) searchHitOf(ctx context.Context, i int, rec sources.Record) searchHit {
	as := make([]books.Author, len(rec.Authors))
	for j, a := range rec.Authors {
		as[j] = books.Author{Name: a.Name, Role: a.Role}
	}
	h := searchHit{Index: i, Title: rec.Title, Subtitle: rec.Subtitle, Series: rec.Series, Volume: rec.Volume,
		Authors: formatAuthors(as, "、"), Publisher: rec.Publisher, ReleaseDate: rec.ReleaseDate, ISBN: rec.ISBN}
	c, err := s.books.Check(ctx, books.Probe{ISBN: rec.ISBN, Title: rec.Title, TitleReading: rec.TitleReading,
		Series: rec.Series, Volume: rec.Volume, FirstAuthor: firstAuthor(as)})
	if err != nil {
		s.log.Warn("check", "err", err)
	} else if c.Status != books.StatusNotOwned {
		h.Check = checkViewOf(c)
		h.Check.Books = nil // 一覧では言葉だけ
	}
	return h
}

// handleSearchAdd は、書名で探した結果の 1 冊を入れる(§14・§16.1)。もう一度は問い合わせず、
// 保存した結果から読む。書誌は情報源から取ったものとして書く(手で直した印は付けない)。
// ISBN があれば、買う予定の本を持っている本として入れたときは移す。
func (s *Server) handleSearchAdd(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	q := strings.TrimSpace(r.PostForm.Get("q"))
	o, paper, ebook := searchPrefs(r.PostForm)
	back := "/search?" + url.Values{"q": {q}, "ownership": {string(o)}, "paper": {boolValue(paper)}, "ebook": {boolValue(ebook)}}.Encode()
	i, err := strconv.Atoi(r.PostForm.Get("i"))
	recs, ok := s.storedTitleSearch(r.Context(), q)
	if err != nil || !ok || i < 0 || i >= len(recs) {
		http.Redirect(w, r, back+"&n=searchagain", http.StatusSeeOther)
		return
	}
	rec := recs[i]
	res, err := s.books.AddFromSource(r.Context(), books.Input{Ownership: o, FormatPaper: paper, FormatEbook: ebook}, &rec)
	if isInvalid(err) {
		http.Redirect(w, r, back+"&n=searchinvalid", http.StatusSeeOther)
		return
	}
	if err != nil {
		s.serverError(w, "add from title search", err)
		return
	}
	n := "added"
	if res.MovedFromWanted {
		n = "moved"
	}
	http.Redirect(w, r, bookHref(res.Book.ID, n), http.StatusSeeOther)
}

func boolValue(b bool) string {
	if b {
		return "1"
	}
	return ""
}

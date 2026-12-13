package server

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"kuchiyose/internal/books"
	"kuchiyose/internal/sources"
	"kuchiyose/internal/web"
)

// checkView は、持っているかの確認の結果(§10)。Tone は画面の色。
type checkView struct {
	Label string
	Tone  string // "warning"(注意の色)・"primary"(主の色)・"ok"(面の色に成功の印)
	Books []bookRow
}

func checkViewOf(c *books.CheckResult) *checkView {
	v := &checkView{}
	for _, b := range c.Books {
		v.Books = append(v.Books, rowOf(b))
	}
	switch c.Status {
	case books.StatusOwnedPaper:
		v.Label, v.Tone = "所持しています（紙）", "warning"
	case books.StatusOwnedEbook:
		v.Label, v.Tone = "所持しています（電子）", "warning"
	case books.StatusOtherEdition:
		v.Label, v.Tone = "別の版を所持しています", "primary"
		if len(c.EditionNames) > 0 {
			v.Label = "別の版を所持しています（" + joinJa(c.EditionNames) + "）"
		}
	case books.StatusPreviouslyOwned:
		v.Label, v.Tone = "以前に所持していました", "primary"
	default:
		v.Label, v.Tone = "未所持です", "ok"
	}
	return v
}

func joinJa(ss []string) string {
	out := ""
	for i, s := range ss {
		if i > 0 {
			out += "・"
		}
		out += s
	}
	return out
}

// field は、本の画面の 1 項目。
type field struct {
	Label, Value string
	Mono         bool
	Manual       bool // 手で直した印
	Href         string
}

type bookData struct {
	B          *books.Book
	Title      string
	Fields     []field
	Ownership  string
	Format     string
	SeriesHref string
	Editions   []bookRow
	Check      *checkView
	Version    int
	AnyManual  bool
	// Primary は、その本でいちばん使う動き(主のボタン、DESIGN.md の 4)。無ければ nil。
	Primary *quickBtn
	// More は、右上の「…」のメニューに入れる動き。
	More                 []quickBtn
	DistinctBtn, SameBtn quickBtn
	// 書名の下に出す著者と、出版社・発売日。
	Authors, Publisher, ReleaseDate string
	// HeroManual は、書名の周りに出した項目のうち、手で直したものの名前。
	HeroManual []string
	// 表紙が無いときの布装の色と、題名が日本語でないときの言語(bookRow と同じ)。
	Cloth, Lang string
	AllTags     []string
	// 表紙の URL。無ければ空。
	Cover string
	// 最後に引いた日時と情報源(§7)。引いたことが無ければ空。
	FetchedAt   time.Time
	FetchedFrom string
	// 最後に引き直しを試した日時と結果(毎日の引き直し・今すぐ引き直す)。試したことが無ければ空。
	TriedAt      time.Time
	TriedOutcome string
	// 情報待ちのまま PendingDays 日を過ぎ、毎日の引き直しを止めたこと(§7)。
	GaveUp      bool
	PendingDays int
}

// refreshOutcomeLabels は、引き直しの結果の画面の言葉。
var refreshOutcomeLabels = map[sources.Outcome]string{
	sources.Found:    "見つかりました",
	sources.NotFound: "見つかりませんでした",
	sources.Failed:   "取得に失敗しました",
}

// quickBtn は、本の画面のボタン 1 つの操作(handleQuick)。
type quickBtn struct {
	ID      string
	Version int
	Action  string
	Label   string
}

func (s *Server) handleBook(w http.ResponseWriter, r *http.Request) {
	b := s.bookOr404(w, r)
	if b == nil {
		return
	}
	ctx := r.Context()
	manual, err := s.books.ManualFields(ctx, b.ID)
	if err != nil {
		s.serverError(w, "manual fields", err)
		return
	}
	isManual := map[string]bool{}
	for _, f := range manual {
		isManual[f] = true
	}
	recs, err := s.books.FieldRecords(ctx, b.ID)
	if err != nil {
		s.serverError(w, "field records", err)
		return
	}
	var froms []string
	var fetchedAt time.Time
	for _, fr := range recs {
		if fr.Source == "" {
			continue
		}
		if fr.FetchedAt.After(fetchedAt) {
			fetchedAt = fr.FetchedAt
		}
		if l := sourceLabel(fr.Source); !slices.Contains(froms, l) {
			froms = append(froms, l)
		}
	}
	var triedAt time.Time
	var tried string
	switch lr, err := s.books.LastRefresh(ctx, b.ID); {
	case err == nil:
		triedAt, tried = lr.AttemptedAt, refreshOutcomeLabels[lr.Outcome]
	case !errors.Is(err, books.ErrNotFound):
		s.serverError(w, "last refresh", err)
		return
	}
	eds, err := s.books.Editions(ctx, b.ID)
	if err != nil {
		s.serverError(w, "editions", err)
		return
	}

	d := bookData{B: b, Title: b.Title, Cover: books.CoverURL(b), Ownership: ownershipLabels[b.Ownership], Format: formatLabel(b),
		Version: b.Version, AnyManual: len(manual) > 0, FetchedAt: fetchedAt, FetchedFrom: joinJa(froms),
		TriedAt: triedAt, TriedOutcome: tried,
		GaveUp: books.PendingExpired(b, s.now()), PendingDays: books.PendingRefreshDays}
	if d.Title == "" {
		d.Title = "（タイトルなし）"
	}
	q := func(action, label string) quickBtn {
		return quickBtn{ID: b.ID, Version: b.Version, Action: action, Label: label}
	}
	switch {
	case b.Ownership == books.Owned && b.IsRead:
		// 読み終えた本には、いつも使う動きが無いので、主のボタンを出さない。
		d.More = []quickBtn{q("unread", "未読に戻す"), q("release", "手放す")}
	case b.Ownership == books.Owned:
		p := q("read", "既読にする")
		d.Primary, d.More = &p, []quickBtn{q("release", "手放す")}
	default:
		p := q("own", "所持へ移す")
		d.Primary = &p
	}
	d.Cloth, d.Lang = clothOf(b.ID), foreignLang(b.Language)
	d.Authors, d.Publisher, d.ReleaseDate = formatAuthors(b.Authors, "、"), b.Publisher, b.ReleaseDate
	for _, h := range []struct{ key, label string }{{"title", "タイトル"}, {"authors", "著者"}, {"publisher", "出版社"}, {"release_date", "発売日"}} {
		if isManual[h.key] {
			d.HeroManual = append(d.HeroManual, h.label)
		}
	}
	d.DistinctBtn, d.SameBtn = q("distinct", "別の本として扱う"), q("same", "版違いの警告を戻す")
	tags, err := s.books.Tags(ctx)
	if err != nil {
		s.serverError(w, "tags", err)
		return
	}
	for _, t := range tags {
		d.AllTags = append(d.AllTags, t.Name)
	}
	if b.SeriesKey != "" {
		d.SeriesHref = seriesHref(b.SeriesKey)
	}
	add := func(label, value, key string, mono bool, href string) {
		if value == "" {
			return
		}
		d.Fields = append(d.Fields, field{Label: label, Value: value, Mono: mono, Manual: isManual[key], Href: href})
	}
	// タイトル・著者・出版社・発売日は書名の周りに出すので、項目の面には入れない。
	add("読み", b.TitleReading, "title_reading", false, "")
	add("サブタイトル", b.Subtitle, "subtitle", false, "")
	add("シリーズ", b.Series, "series", false, d.SeriesHref)
	add("巻", b.Volume, "volume", false, "")
	add("版", b.EditionName, "edition_name", false, "")
	add("言語", languageName(b.Language), "language", false, "")
	add("ISBN", b.ISBN, "isbn", true, "")
	for _, e := range eds {
		d.Editions = append(d.Editions, rowOf(e))
	}
	// 買う予定の本は、持っているか(別の版・前に持っていた)を出す。買う予定の本どうしは結果に出ない。
	if b.Ownership == books.Wanted && (b.ISBN != "" || b.Title != "") {
		c, err := s.books.Check(ctx, books.ProbeOf(b))
		if err != nil {
			s.serverError(w, "check", err)
			return
		}
		d.Check = checkViewOf(c)
	}
	s.render(w, r, http.StatusOK, "book", web.Page{Title: d.Title, Nav: "books", Notice: noticeOf(r), Data: d})
}

// formData は、本の編集と手入力の登録の画面に渡すもの。
type formData struct {
	New     bool
	Action  string
	Cancel  string
	V       bookValues
	Version int
	Error   string
	// Conflict は、ほかで先に変わっていたときの、今の値(入れた値と違う項目だけ)。
	Conflict []field
	// Check と Confirm は、登録の前の確認(§8 の 3)。
	Check   *checkView
	Confirm bool
	Owners  []option
}

var newOwnerships = []option{{string(books.Owned), "所持"}, {string(books.Wanted), "購入予定"}}
var editOwnerships = []option{{string(books.Owned), "所持"}, {string(books.Wanted), "購入予定"}, {string(books.Released), "手放した"}}

func (s *Server) handleEditForm(w http.ResponseWriter, r *http.Request) {
	b := s.bookOr404(w, r)
	if b == nil {
		return
	}
	s.renderEdit(w, r, http.StatusOK, b, formData{V: valuesFromBook(b), Version: b.Version})
}

func (s *Server) renderEdit(w http.ResponseWriter, r *http.Request, status int, b *books.Book, d formData) {
	d.Action = bookHref(b.ID, "")
	d.Cancel = bookHref(b.ID, "")
	d.Owners = editOwnerships
	s.render(w, r, status, "form", web.Page{Title: "編集", Nav: "books", Data: d})
}

func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	b := s.bookOr404(w, r)
	if b == nil || !parseForm(w, r) {
		return
	}
	v := valuesFromForm(r.PostForm)
	base, err := strconv.Atoi(r.PostForm.Get("version"))
	if err != nil || base < 1 {
		http.Error(w, "bad version", http.StatusBadRequest)
		return
	}
	p, err := v.patch()
	if err == nil {
		_, err = s.books.Update(r.Context(), b.ID, base, p)
	}
	switch {
	case err == nil:
		http.Redirect(w, r, bookHref(b.ID, "saved"), http.StatusSeeOther)
	case errors.Is(err, books.ErrConflict):
		// 入れた値は残し、今の値と違う項目を並べる。版は今のものにするので、もう一度保存すれば入れた値で上書きする。
		s.renderEdit(w, r, http.StatusConflict, b, formData{V: v, Version: b.Version, Conflict: diffValues(v, valuesFromBook(b))})
	case isInvalid(err):
		s.renderEdit(w, r, http.StatusBadRequest, b, formData{V: v, Version: base, Error: inputMessage(err)})
	case errors.Is(err, books.ErrNotFound):
		s.notFound(w, r)
	default:
		s.serverError(w, "update book", err)
	}
}

// diffValues は、入れた値 mine と今の値 now で違う項目の、今の値を返す。
func diffValues(mine, now bookValues) []field {
	yesNo := func(b bool) string {
		if b {
			return "あり"
		}
		return "なし"
	}
	pairs := []struct {
		label, a, b string
	}{
		{"ISBN", mine.ISBN, now.ISBN}, {"タイトル", mine.Title, now.Title}, {"読み", mine.TitleReading, now.TitleReading},
		{"サブタイトル", mine.Subtitle, now.Subtitle}, {"シリーズ", mine.Series, now.Series}, {"巻", mine.Volume, now.Volume},
		{"版", mine.EditionName, now.EditionName}, {"著者", formatAuthors(parseAuthors(mine.Authors), "、"), formatAuthors(parseAuthors(now.Authors), "、")},
		{"出版社", mine.Publisher, now.Publisher}, {"発売日", mine.ReleaseDate, now.ReleaseDate}, {"言語", languageName(mine.Language), languageName(now.Language)},
		{"状態", ownershipLabels[books.Ownership(mine.Ownership)], ownershipLabels[books.Ownership(now.Ownership)]},
		{"紙", yesNo(mine.FormatPaper), yesNo(now.FormatPaper)}, {"電子", yesNo(mine.FormatEbook), yesNo(now.FormatEbook)},
		{"既読", yesNo(mine.IsRead), yesNo(now.IsRead)}, {"冊数", mine.Copies, now.Copies},
		{"置き場所", mine.Location, now.Location}, {"メモ", mine.Memo, now.Memo},
	}
	var out []field
	for _, p := range pairs {
		if p.a != p.b {
			v := p.b
			if v == "" {
				v = "（空）"
			}
			out = append(out, field{Label: p.label, Value: v})
		}
	}
	return out
}

// handleQuick は、本の画面のボタン 1 つで変える操作(手放す・読んだ・別の本として扱う など)。
func (s *Server) handleQuick(w http.ResponseWriter, r *http.Request) {
	b := s.bookOr404(w, r)
	if b == nil || !parseForm(w, r) {
		return
	}
	base, err := strconv.Atoi(r.PostForm.Get("version"))
	if err != nil || base < 1 {
		http.Error(w, "bad version", http.StatusBadRequest)
		return
	}
	t, f := true, false
	var p books.Patch
	switch r.PostForm.Get("action") {
	case "release":
		o := books.Released
		p.Ownership = &o
	case "own":
		o := books.Owned
		p.Ownership = &o
	case "read":
		p.IsRead = &t
	case "unread":
		p.IsRead = &f
	case "distinct":
		p.DistinctEdition = &t
	case "same":
		p.DistinctEdition = &f
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	_, err = s.books.Update(r.Context(), b.ID, base, p)
	switch {
	case err == nil:
		http.Redirect(w, r, bookHref(b.ID, "saved"), http.StatusSeeOther)
	case errors.Is(err, books.ErrConflict):
		http.Redirect(w, r, bookHref(b.ID, "conflict"), http.StatusSeeOther)
	case errors.Is(err, books.ErrNotFound):
		s.notFound(w, r)
	default:
		s.serverError(w, "quick update", err)
	}
}

type deleteData struct {
	ID, Title, Back string
}

// handleDeleteConfirm は、本を消す前に確かめる画面。
func (s *Server) handleDeleteConfirm(w http.ResponseWriter, r *http.Request) {
	b := s.bookOr404(w, r)
	if b == nil {
		return
	}
	d := deleteData{ID: b.ID, Title: b.Title, Back: bookHref(b.ID, "")}
	if d.Title == "" {
		d.Title = "（タイトルなし）"
	}
	s.render(w, r, http.StatusOK, "delete", web.Page{Title: "本を削除", Nav: "books", Data: d})
}

// handleDelete は、本を消して本棚に戻る。表紙のファイルも消え、同期では消えた本(removed)として伝わる。
func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	switch err := s.books.Delete(r.Context(), r.PathValue("id")); {
	case err == nil:
		http.Redirect(w, r, "/?n=deleted", http.StatusSeeOther)
	case errors.Is(err, books.ErrNotFound):
		s.notFound(w, r)
	default:
		s.serverError(w, "delete book", err)
	}
}

// handleTag は、タグを付ける・外す(§16.4)。
func (s *Server) handleTag(w http.ResponseWriter, r *http.Request) {
	b := s.bookOr404(w, r)
	if b == nil || !parseForm(w, r) {
		return
	}
	name := r.PostForm.Get("name")
	var err error
	switch r.PostForm.Get("action") {
	case "add":
		err = s.books.AddTag(r.Context(), b.ID, name)
	case "remove":
		err = s.books.RemoveTag(r.Context(), b.ID, name)
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	switch {
	case err == nil:
		http.Redirect(w, r, bookHref(b.ID, "saved")+"#tags", http.StatusSeeOther)
	case isInvalid(err):
		http.Redirect(w, r, bookHref(b.ID, "badtag")+"#tags", http.StatusSeeOther)
	case errors.Is(err, books.ErrNotFound):
		s.notFound(w, r)
	default:
		s.serverError(w, "tag", err)
	}
}

func seriesHref(key string) string { return "/series?key=" + url.QueryEscape(key) }

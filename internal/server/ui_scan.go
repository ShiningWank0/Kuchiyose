package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"kuchiyose/internal/books"
	"kuchiyose/internal/isbn"
	"kuchiyose/internal/refresh"
	"kuchiyose/internal/sources"
	"kuchiyose/internal/web"
)

// lookupTimeout は、1 冊を情報源に問い合わせる時間の上限。NDL の 429 で待ち続けて、
// サーバーの書き込みの時間切れ(60 秒)を超えないようにする。
const lookupTimeout = 30 * time.Second

// storedFresh は、登録のときに、スキャンで引いた結果を使い回す長さ(§5.2: 同じ ISBN を何度も問い合わせない)。
const storedFresh = time.Hour

// 情報源の、画面に出す名前。
var sourceLabels = map[string]string{
	sources.NDL:         "NDLサーチ",
	sources.OpenBD:      "openBD",
	sources.OpenLibrary: "Open Library",
}

func sourceLabel(s string) string {
	if l, ok := sourceLabels[s]; ok {
		return l
	}
	return s
}

// isbnMessage は、ISBN を受け付けないわけを画面に出す言葉にする(§5.1)。
func isbnMessage(err error) string {
	switch {
	case errors.Is(err, isbn.ErrSecondRow):
		return "下段のバーコード（191 / 192始まり）です。上段のバーコードを読み取ってください。"
	case errors.Is(err, isbn.ErrMagazine):
		return "雑誌のバーコードです。雑誌は登録できません。"
	case errors.Is(err, isbn.ErrNotBook):
		return "本のバーコード（978 / 979始まり）ではありません。"
	case errors.Is(err, isbn.ErrChecksum):
		return "ISBNのチェックディジットが一致しません。読み取り直すか、入力し直してください。"
	}
	return "ISBNは10桁か13桁の数字で入力してください。"
}

// scanResult は、1 冊を引いた結果の札(スキャンの画面に積む)。
type scanResult struct {
	Input string
	ISBN  string
	Error string

	Found                          bool
	Title, Subtitle, Authors       string
	Publisher, ReleaseDate, Series string
	Volume, EditionName            string
	Cover                          string   // 情報源の表紙の道(取れなければ画面で隠す)。空なら出さない
	Notes                          []string // 情報源ごとの結果
	Check                          *checkView
	Owned                          bool // 持っている・別の版・前に持っていた(「それでも登録する」にする)

	// 登録した後。
	Registered *bookRow
	Moved      bool
}

type scanData struct {
	ZXingJS, ZXingWasm string
	Input              string
	Result             *scanResult
}

func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	d := scanData{Input: r.URL.Query().Get("isbn")}
	if vp, ok := s.ui.Vendor("zxing-wasm"); ok && vp.Available {
		d.ZXingJS, d.ZXingWasm = vp.URL("dist/es/reader/index.js"), vp.URL("dist/reader/zxing_reader.wasm")
	}
	if d.Input != "" {
		res := s.lookupForScan(r.Context(), d.Input)
		d.Result = &res
	}
	s.render(w, r, http.StatusOK, "scan", web.Page{Title: "バーコードで登録", Nav: "scan", Heading: addHeading, Tabs: addTabs("scan"), TabsLabel: addTabsLabel, Scripts: []string{"js/scan.js"}, Data: d})
}

// handleScanLookup は、JS から呼ぶ。1 冊を引いた札だけを返す。
func (s *Server) handleScanLookup(w http.ResponseWriter, r *http.Request) {
	res := s.lookupForScan(r.Context(), r.URL.Query().Get("isbn"))
	s.renderPart(w, "scan", "scan-result", res)
}

func (s *Server) renderPart(w http.ResponseWriter, page, part string, data any) {
	if err := s.ui.RenderPart(w, http.StatusOK, page, part, data); err != nil {
		s.serverError(w, "render part", err)
	}
}

// lookupForScan は、ISBN を確かめ、情報源に問い合わせ(結果は保存する)、持っているかを確かめる(§8・§10)。
func (s *Server) lookupForScan(ctx context.Context, raw string) scanResult {
	res := scanResult{Input: raw}
	code, err := isbn.Parse(raw)
	if err != nil {
		res.Error = isbnMessage(err)
		return res
	}
	res.ISBN = code
	rec, notes := s.lookup(ctx, code)
	res.Notes = notes
	probe := books.Probe{ISBN: code}
	if rec != nil {
		res.Found = true
		res.Cover = s.scanCoverURL(code)
		res.Title, res.Subtitle, res.Publisher = rec.Title, rec.Subtitle, rec.Publisher
		res.ReleaseDate, res.Series, res.Volume, res.EditionName = rec.ReleaseDate, rec.Series, rec.Volume, rec.EditionName
		as := make([]books.Author, len(rec.Authors))
		for i, a := range rec.Authors {
			as[i] = books.Author{Name: a.Name, Role: a.Role}
		}
		res.Authors = formatAuthors(as, "、")
		probe = books.Probe{ISBN: code, Title: rec.Title, TitleReading: rec.TitleReading, Series: rec.Series,
			Volume: rec.Volume, FirstAuthor: firstAuthor(as)}
	}
	c, err := s.books.Check(ctx, probe)
	if err != nil {
		s.log.Error("check", "err", err)
		res.Error = "所持状況を確認できませんでした。"
		return res
	}
	res.Check = checkViewOf(c)
	res.Owned = c.Status != books.StatusNotOwned
	return res
}

// lookup は、ISBN を情報源に問い合わせ、結果を保存する。情報源ごとの結果を画面の言葉で返す。
func (s *Server) lookup(ctx context.Context, code string) (*sources.Record, []string) {
	if s.src == nil {
		return nil, []string{"書誌データベースに問い合わせない設定です。"}
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	l, err := s.src.LookupISBN(ctx, code)
	if err != nil {
		return nil, nil // ISBN は確かめてあるので起きない
	}
	var notes []string
	for _, r := range l.Results {
		if err := s.books.SaveSourceResult(context.WithoutCancel(ctx), r); err != nil {
			s.log.Error("save source result", "source", r.Source, "err", err)
		}
		switch r.Outcome {
		case sources.Found:
			notes = append(notes, sourceLabel(r.Source)+"：見つかりました")
		case sources.NotFound:
			notes = append(notes, sourceLabel(r.Source)+"：見つかりませんでした")
		default:
			msg := sourceLabel(r.Source) + "：取得に失敗しました"
			if errors.Is(r.Err, sources.ErrThrottled) {
				msg = sourceLabel(r.Source) + "：混雑しています。しばらく待ってから再取得してください"
			}
			s.log.Warn("source lookup failed", "source", r.Source, "err", r.Err)
			notes = append(notes, msg)
		}
	}
	return l.Record, notes
}

// storedRecord は、少し前に保存した問い合わせの結果から本の情報を作る。使える結果が無ければ ok = false。
func (s *Server) storedRecord(ctx context.Context, code string) (rec *sources.Record, ok bool) {
	order := []string{sources.OpenLibrary}
	if isbn.IsJapanese(code) {
		order = []string{sources.NDL, sources.OpenBD}
	}
	var recs []*sources.Record
	for _, src := range order {
		sr, err := s.books.SourceResult(ctx, src, "isbn", code)
		if err != nil || time.Since(sr.FetchedAt) > storedFresh {
			continue
		}
		ok = true
		if sr.Outcome != sources.Found {
			continue
		}
		rs, err := sources.RecordsFromPayload(src, "isbn", code, sr.Payload)
		if err != nil || len(rs) == 0 {
			continue
		}
		r := rs[0]
		r.ISBN = code
		recs = append(recs, &r)
	}
	return sources.Merge(recs...), ok
}

// handleScanRegister は、引いた ISBN を登録する(§8)。AddByISBN で「情報待ち」の本を作り、引いた情報を書く。
// 買う予定の本を持っている本で登録すれば、移す。fragment=1 なら札だけを返し、そうでなければ本の画面へ移る。
func (s *Server) handleScanRegister(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	fragment := r.PostForm.Get("fragment") == "1"
	fail := func(status int, msg string) {
		if fragment {
			s.renderPart(w, "scan", "scan-result", scanResult{Input: r.PostForm.Get("isbn"), Error: msg})
			return
		}
		s.errorPage(w, r, status, "登録できませんでした", msg)
	}
	code, err := isbn.Parse(r.PostForm.Get("isbn"))
	if err != nil {
		fail(http.StatusBadRequest, isbnMessage(err))
		return
	}
	o := books.Ownership(r.PostForm.Get("ownership"))
	if o != books.Owned && o != books.Wanted {
		fail(http.StatusBadRequest, "状態を選択してください。")
		return
	}
	ctx := r.Context()
	rec, ok := s.storedRecord(ctx, code)
	if !ok {
		rec, _ = s.lookup(ctx, code)
	}
	res, err := s.books.AddByISBN(ctx, books.Input{ISBN: code, Ownership: o})
	if err != nil {
		s.serverError(w, "add by isbn", err)
		return
	}
	b := res.Book
	if rec != nil {
		if b, err = s.books.ApplyFetched(ctx, b.ID, rec); err != nil {
			s.serverError(w, "apply fetched", err)
			return
		}
	}
	// 表紙が無ければ、情報源の表紙を後ろで取る(§5.2・§8 の 2)。待たずに返す。
	if b.CoverPath == "" && s.refresh != nil && s.src != nil {
		s.refresh.QueueCover(b.ID, s.src.CoverURLs(code, rec))
	}
	if !fragment {
		n := "added"
		if res.MovedFromWanted {
			n = "moved"
		}
		http.Redirect(w, r, bookHref(b.ID, n), http.StatusSeeOther)
		return
	}
	row := rowOf(b)
	s.renderPart(w, "scan", "scan-result", scanResult{ISBN: code, Registered: &row, Moved: res.MovedFromWanted})
}

// handleRefetch は、本の画面の「今すぐ引き直す」(§7)。毎日の引き直しと同じ処理(refresh.RefreshBook)で
// 1 冊を引き、手で直した項目を除いて書く。情報待ちのまま日数を過ぎて毎日の引き直しを止めた本も引ける。
func (s *Server) handleRefetch(w http.ResponseWriter, r *http.Request) {
	b := s.bookOr404(w, r)
	if b == nil {
		return
	}
	if b.ISBN == "" {
		http.Redirect(w, r, bookHref(b.ID, "noisbn"), http.StatusSeeOther)
		return
	}
	if s.refresh == nil {
		http.Redirect(w, r, bookHref(b.ID, "fetchfailed"), http.StatusSeeOther)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), lookupTimeout)
	defer cancel()
	_, outcome, err := s.refresh.RefreshBook(ctx, b.ID)
	var n string
	switch {
	case errors.Is(err, refresh.ErrNoISBN):
		n = "noisbn"
	case errors.Is(err, books.ErrNotFound):
		s.notFound(w, r)
		return
	case outcome == sources.Failed || ctx.Err() != nil:
		s.log.Warn("refetch failed", "book", b.ID, "err", err)
		n = "fetchfailed"
	case err != nil:
		s.serverError(w, "refetch", err)
		return
	case outcome == sources.Found:
		n = "refetched"
	default:
		n = "notfound"
	}
	http.Redirect(w, r, bookHref(b.ID, n), http.StatusSeeOther)
}

// 本の登録の 3 つの画面(バーコード・書名検索・手動登録)の上に出す、共通の見出しと下線のタブ。
// スマホの下のタブには書名検索と手動登録が無いので、ここから 1 回で行き来できるようにする。
const (
	addHeading   = "本の登録"
	addTabsLabel = "登録方法"
)

func addTabs(current string) []web.Tab {
	return []web.Tab{
		{Label: "バーコード", Href: "/scan", Current: current == "scan"},
		{Label: "書名検索", Href: "/search", Current: current == "search"},
		{Label: "手動登録", Href: "/books/new", Current: current == "new"},
	}
}

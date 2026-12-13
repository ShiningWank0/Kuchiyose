package server

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"kuchiyose/internal/books"
	"kuchiyose/internal/isbn"
	"kuchiyose/internal/sources"
)

// APK がオンラインのときに使う JSON の API(§4 の「APK(オンライン)」の列)。
// 画面(HTML)と同じ判定・同じ処理を、books の同じ関数で行い、形だけ JSON にする。
//
//	GET  /api/check?isbn=         持っているかの確認(§10)
//	GET  /api/books/{id}          本の詳しい情報
//	GET  /api/search?q=           書名で探す(§14)
//	POST /api/search/add          探した結果の 1 冊を入れる(既定は買う予定)
//	GET  /api/releases            新刊の一覧(§15)
//	POST /api/releases/{id}/add   新刊を買う予定に入れる
//	POST /api/releases/{id}/decline 新刊を見送る
//	GET  /api/tags                タグの一覧
//	GET  /api/books               本の一覧(買う予定の一覧に使う)
//
// 認証と CSRF は、ほかの道筋と同じ(auth.Guard と http.CrossOriginProtection の内側)。
// 本文のある POST は application/json だけを受け付ける(ブラウザーのフォームからは送れない形)。

// 応答の上限。
const (
	// apiMaxBooks は、確認の結果・別の版など、1 つの応答に入れる本の数の上限。
	apiMaxBooks = 20
	// apiMaxTags は、タグの一覧の数の上限。タグは手で作るので、ふつうはずっと少ない。
	apiMaxTags = 2000
	// apiMaxBody は、POST の本文の大きさの上限。
	apiMaxBody = 4 << 10
)

// apiAuthor は、著者。
type apiAuthor struct {
	Name string `json:"name"`
	Role string `json:"role"`
}

func apiAuthors(as []books.Author) []apiAuthor {
	out := make([]apiAuthor, len(as))
	for i, a := range as {
		out[i] = apiAuthor{Name: a.Name, Role: a.Role}
	}
	return out
}

func recordAuthors(as []sources.Author) []apiAuthor {
	out := make([]apiAuthor, len(as))
	for i, a := range as {
		out[i] = apiAuthor{Name: a.Name, Role: a.Role}
	}
	return out
}

// apiBookSummary は、一覧に出す本(確認の結果・別の版)。
type apiBookSummary struct {
	ID          string          `json:"id"`
	ISBN        string          `json:"isbn"`
	Title       string          `json:"title"`
	Series      string          `json:"series"`
	Volume      string          `json:"volume"`
	EditionName string          `json:"edition_name"`
	Ownership   books.Ownership `json:"ownership"`
	FormatPaper bool            `json:"format_paper"`
	FormatEbook bool            `json:"format_ebook"`
	IsRead      bool            `json:"is_read"`
	// 表紙の URL(サーバーの中のパス)。無ければ空。
	CoverURL string `json:"cover_url"`
}

func summaryOf(b *books.Book) apiBookSummary {
	return apiBookSummary{ID: b.ID, ISBN: b.ISBN, Title: b.Title, Series: b.Series, Volume: b.Volume,
		EditionName: b.EditionName, Ownership: b.Ownership, FormatPaper: b.FormatPaper, FormatEbook: b.FormatEbook,
		IsRead: b.IsRead, CoverURL: books.CoverURL(b)}
}

// summaries は、本の並びを最大 apiMaxBooks 冊にする(空でも [] にする)。
func summaries(bs []*books.Book) []apiBookSummary {
	out := []apiBookSummary{}
	for _, b := range bs[:min(len(bs), apiMaxBooks)] {
		out = append(out, summaryOf(b))
	}
	return out
}

// apiBook は、本の詳しい情報。
type apiBook struct {
	ID              string           `json:"id"`
	ISBN            string           `json:"isbn"`
	Title           string           `json:"title"`
	TitleReading    string           `json:"title_reading"`
	Subtitle        string           `json:"subtitle"`
	Series          string           `json:"series"`
	Volume          string           `json:"volume"`
	EditionName     string           `json:"edition_name"`
	Publisher       string           `json:"publisher"`
	ReleaseDate     string           `json:"release_date"`
	Language        string           `json:"language"`
	Authors         []apiAuthor      `json:"authors"`
	Tags            []string         `json:"tags"`
	CoverURL        string           `json:"cover_url"`
	Ownership       books.Ownership  `json:"ownership"`
	FormatPaper     bool             `json:"format_paper"`
	FormatEbook     bool             `json:"format_ebook"`
	IsRead          bool             `json:"is_read"`
	Copies          int              `json:"copies"`
	Location        string           `json:"location"`
	Memo            string           `json:"memo"`
	InfoStatus      books.InfoStatus `json:"info_status"`
	DistinctEdition bool             `json:"distinct_edition"`
	// 手で直した書誌の項目の名前(毎日の引き直しで書き換えない)。
	ManualFields []string  `json:"manual_fields"`
	Version      int       `json:"version"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func apiBookOf(b *books.Book, manual []string) apiBook {
	tags := b.Tags
	if tags == nil {
		tags = []string{}
	}
	if manual == nil {
		manual = []string{}
	}
	return apiBook{ID: b.ID, ISBN: b.ISBN, Title: b.Title, TitleReading: b.TitleReading, Subtitle: b.Subtitle,
		Series: b.Series, Volume: b.Volume, EditionName: b.EditionName, Publisher: b.Publisher,
		ReleaseDate: b.ReleaseDate, Language: b.Language, Authors: apiAuthors(b.Authors), Tags: tags,
		CoverURL: books.CoverURL(b), Ownership: b.Ownership, FormatPaper: b.FormatPaper, FormatEbook: b.FormatEbook,
		IsRead: b.IsRead, Copies: b.Copies, Location: b.Location, Memo: b.Memo, InfoStatus: b.InfoStatus,
		DistinctEdition: b.DistinctEdition, ManualFields: manual, Version: b.Version,
		CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt}
}

// apiCheck は、持っているかの確認の結果(§10)。
type apiCheck struct {
	// owned_paper・owned_ebook・other_edition・previously_owned・not_owned。
	Status books.Status `json:"status"`
	// 画面と同じ言葉(「所持しています（紙）」など)。
	Label string `json:"label"`
	// 別の版の名前(other_edition のとき)。
	EditionNames []string `json:"edition_names"`
	// 結果のもとになった本(最大 20 冊)と、その全部の数。
	Books      []apiBookSummary `json:"books"`
	BooksTotal int              `json:"books_total"`
}

func apiCheckOf(c *books.CheckResult) apiCheck {
	names := c.EditionNames
	if names == nil {
		names = []string{}
	}
	return apiCheck{Status: c.Status, Label: checkViewOf(c).Label, EditionNames: names,
		Books: summaries(c.Books), BooksTotal: len(c.Books)}
}

// apiRecord は、情報源から引いた本の情報。
type apiRecord struct {
	ISBN        string      `json:"isbn"`
	Title       string      `json:"title"`
	Subtitle    string      `json:"subtitle"`
	Series      string      `json:"series"`
	Volume      string      `json:"volume"`
	EditionName string      `json:"edition_name"`
	Authors     []apiAuthor `json:"authors"`
	Publisher   string      `json:"publisher"`
	ReleaseDate string      `json:"release_date"`
	// 情報源の表紙の道(GET /api/check/cover?isbn=)。表紙を取らない設定なら空。
	// 表紙が無いことは、取ってみるまで分からない(無ければ 404)。
	CoverURL string `json:"cover_url"`
}

// apiRecordOf は、引いた本 r を返す形にする。coverURL は表紙の道(空でもよい)。
func apiRecordOf(r *sources.Record, coverURL string) *apiRecord {
	if r == nil {
		return nil
	}
	return &apiRecord{ISBN: r.ISBN, Title: r.Title, Subtitle: r.Subtitle, Series: r.Series, Volume: r.Volume,
		EditionName: r.EditionName, Authors: recordAuthors(r.Authors), Publisher: r.Publisher, ReleaseDate: r.ReleaseDate,
		CoverURL: coverURL}
}

// isbnErrorCode は、ISBN を受け付けないわけの符号(APK が言葉を選べるように)。
func isbnErrorCode(err error) string {
	switch {
	case errors.Is(err, isbn.ErrSecondRow):
		return "second_row"
	case errors.Is(err, isbn.ErrMagazine):
		return "magazine"
	case errors.Is(err, isbn.ErrNotBook):
		return "not_book"
	case errors.Is(err, isbn.ErrChecksum):
		return "checksum"
	}
	return "format"
}

type apiCheckResponse struct {
	ISBN string `json:"isbn"`
	// 情報源から引いた本の情報。見つからなければ null。
	Record *apiRecord `json:"record"`
	// 情報源ごとの結果(画面と同じ言葉)。
	Notes []string `json:"notes"`
	Check apiCheck `json:"check"`
}

// handleAPICheck は、ISBN の本を持っているかを確かめる(§10)。画面のスキャンと同じく、情報源に問い合わせ
// (結果は保存する。最大 lookupTimeout)、引いた書誌(シリーズ・巻・著者)も使って別の版を探す。
func (s *Server) handleAPICheck(w http.ResponseWriter, r *http.Request) {
	code, err := isbn.Parse(r.URL.Query().Get("isbn"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": isbnMessage(err), "code": isbnErrorCode(err)})
		return
	}
	ctx := r.Context()
	rec, notes := s.lookup(ctx, code)
	probe := books.Probe{ISBN: code}
	if rec != nil {
		as := make([]books.Author, len(rec.Authors))
		for i, a := range rec.Authors {
			as[i] = books.Author{Name: a.Name, Role: a.Role}
		}
		probe = books.Probe{ISBN: code, Title: rec.Title, TitleReading: rec.TitleReading, Series: rec.Series,
			Volume: rec.Volume, FirstAuthor: firstAuthor(as)}
	}
	c, err := s.books.Check(ctx, probe)
	if err != nil {
		s.apiError(w, "check", err)
		return
	}
	if notes == nil {
		notes = []string{}
	}
	writeJSON(w, http.StatusOK, apiCheckResponse{ISBN: code, Record: apiRecordOf(rec, s.scanCoverURL(code)), Notes: notes, Check: apiCheckOf(c)})
}

type apiBookResponse struct {
	Book apiBook `json:"book"`
	// 別の版の本(§13。最大 20 冊)。「別の本として扱う」の印があれば空。
	Editions []apiBookSummary `json:"editions"`
}

// handleAPIBook は、本の詳しい情報を返す。
func (s *Server) handleAPIBook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	b, err := s.books.Get(ctx, id)
	if errors.Is(err, books.ErrNotFound) {
		writeError(w, http.StatusNotFound, "book not found")
		return
	}
	if err != nil {
		s.apiError(w, "get book", err)
		return
	}
	manual, err := s.books.ManualFields(ctx, id)
	if err != nil {
		s.apiError(w, "manual fields", err)
		return
	}
	eds, err := s.books.Editions(ctx, id)
	if err != nil {
		s.apiError(w, "editions", err)
		return
	}
	writeJSON(w, http.StatusOK, apiBookResponse{Book: apiBookOf(b, manual), Editions: summaries(eds)})
}

// apiSearchHit は、書名で探した結果の 1 冊。
type apiSearchHit struct {
	// Index は、入れるときに POST /api/search/add に渡す番号。
	Index int `json:"index"`
	apiRecord
	// 持っているかの確認(持っていなければ null)。本の並びは入れない。
	Check *apiCheck `json:"check"`
}

type apiSearchResponse struct {
	Q string `json:"q"`
	// 最大 sources.SearchMaxRecords 件。
	Results []apiSearchHit `json:"results"`
	// 見つからない・問い合わせに失敗したときの言葉(画面と同じ)。
	Note string `json:"note"`
}

// handleAPISearch は、書名で探す(§14)。少し前に同じ書名で探した結果があれば、問い合わせずにそれを使う。
func (s *Server) handleAPISearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	switch {
	case q == "":
		writeError(w, http.StatusBadRequest, "q is required")
		return
	case len([]rune(q)) > maxTitleQuery:
		writeError(w, http.StatusBadRequest, "q is longer than "+strconv.Itoa(maxTitleQuery)+" characters")
		return
	case s.src == nil:
		writeError(w, http.StatusServiceUnavailable, "title search is not configured")
		return
	}
	ctx := r.Context()
	recs, note := s.searchTitle(ctx, q)
	out := apiSearchResponse{Q: q, Results: []apiSearchHit{}, Note: note}
	for i, rec := range recs[:min(len(recs), sources.SearchMaxRecords)] {
		hit := apiSearchHit{Index: i, apiRecord: *apiRecordOf(&rec, "")}
		c, err := s.books.Check(ctx, books.Probe{ISBN: rec.ISBN, Title: rec.Title, TitleReading: rec.TitleReading,
			Series: rec.Series, Volume: rec.Volume, FirstAuthor: firstAuthor(searchAuthors(rec))})
		if err != nil {
			s.log.Warn("check", "err", err)
		} else if c.Status != books.StatusNotOwned {
			v := apiCheckOf(c)
			v.Books = []apiBookSummary{}
			hit.Check = &v
		}
		out.Results = append(out.Results, hit)
	}
	writeJSON(w, http.StatusOK, out)
}

func searchAuthors(rec sources.Record) []books.Author {
	as := make([]books.Author, len(rec.Authors))
	for i, a := range rec.Authors {
		as[i] = books.Author{Name: a.Name, Role: a.Role}
	}
	return as
}

// apiSearchAdd は、POST /api/search/add の本文。
type apiSearchAdd struct {
	Q     string `json:"q"`
	Index *int   `json:"index"`
	// 空なら wanted(買う予定)。owned も選べる(電子版で持っている本を入れるとき。§16.1)。
	Ownership   books.Ownership `json:"ownership"`
	FormatPaper bool            `json:"format_paper"`
	FormatEbook bool            `json:"format_ebook"`
}

type apiAddResponse struct {
	Book apiBook `json:"book"`
	// 買う予定の本を「持っている」に移したとき true(§8)。
	MovedFromWanted bool `json:"moved_from_wanted"`
}

// handleAPISearchAdd は、書名で探した結果の 1 冊を入れる。もう一度は問い合わせず、保存した結果
// (同じ q で GET /api/search したもの。storedFresh の間)から読む。
func (s *Server) handleAPISearchAdd(w http.ResponseWriter, r *http.Request) {
	var req apiSearchAdd
	if !decodeAPIBody(w, r, &req) {
		return
	}
	q := strings.TrimSpace(req.Q)
	switch {
	case req.Index == nil || q == "":
		writeError(w, http.StatusBadRequest, "q and index are required")
		return
	case req.Ownership == "":
		req.Ownership = books.Wanted
	case req.Ownership != books.Wanted && req.Ownership != books.Owned:
		writeError(w, http.StatusBadRequest, "ownership must be wanted or owned")
		return
	}
	if !req.FormatPaper && !req.FormatEbook {
		req.FormatPaper = true
	}
	ctx := r.Context()
	recs, ok := s.storedTitleSearch(ctx, q)
	if i := *req.Index; !ok || i < 0 || i >= len(recs) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "search results are gone; search again", "code": "search_again"})
		return
	}
	rec := recs[*req.Index]
	res, err := s.books.AddFromSource(ctx, books.Input{Ownership: req.Ownership, FormatPaper: req.FormatPaper,
		FormatEbook: req.FormatEbook}, &rec)
	if isInvalid(err) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error(), "code": "invalid"})
		return
	}
	if err != nil {
		s.apiError(w, "add from title search", err)
		return
	}
	s.writeAdded(w, r, res.Book, res.MovedFromWanted)
}

// writeAdded は、入れた本を 201 で返す。
func (s *Server) writeAdded(w http.ResponseWriter, r *http.Request, b *books.Book, moved bool) {
	manual, err := s.books.ManualFields(r.Context(), b.ID)
	if err != nil {
		s.apiError(w, "manual fields", err)
		return
	}
	writeJSON(w, http.StatusCreated, apiAddResponse{Book: apiBookOf(b, manual), MovedFromWanted: moved})
}

// apiRelease は、新刊の一覧の 1 冊。
type apiRelease struct {
	ID          int64  `json:"id"`
	ISBN        string `json:"isbn"`
	Title       string `json:"title"`
	Series      string `json:"series"`
	Volume      string `json:"volume"`
	ReleaseDate string `json:"release_date"`
	// unanswered・added(買う予定に入れた)・declined(見送った)。
	Answer     books.ReleaseAnswer `json:"answer"`
	FoundAt    time.Time           `json:"found_at"`
	AnsweredAt *time.Time          `json:"answered_at"`
	// 買う予定に入れて作った本(消していなければ)。
	BookID string `json:"book_id"`
}

type apiReleasesResponse struct {
	Total    int          `json:"total"`
	Releases []apiRelease `json:"releases"`
	// 次のページの offset。続きが無ければ null。
	NextOffset *int `json:"next_offset"`
}

// handleAPIReleases は、新刊の一覧(§15)。?answered=1 なら答えた新刊。limit は 1〜books.MaxLimit(既定 50)。
func (s *Server) handleAPIReleases(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	answered := v.Get("answered") == "1"
	limit, offset := books.DefaultLimit, 0
	if v.Has("limit") {
		n, err := strconv.Atoi(v.Get("limit"))
		if err != nil || n < 1 || n > books.MaxLimit {
			writeError(w, http.StatusBadRequest, "limit must be 1 to "+strconv.Itoa(books.MaxLimit))
			return
		}
		limit = n
	}
	if v.Has("offset") {
		n, err := strconv.Atoi(v.Get("offset"))
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "offset must be 0 or more")
			return
		}
		offset = n
	}
	list, err := s.books.NewReleases(r.Context(), answered, limit, offset)
	if err != nil {
		s.apiError(w, "new releases", err)
		return
	}
	out := apiReleasesResponse{Total: list.Total, Releases: []apiRelease{}}
	for _, nr := range list.Releases {
		ar := apiRelease{ID: nr.ID, ISBN: nr.ISBN, Title: nr.Title, Series: nr.Series, Volume: nr.Volume,
			ReleaseDate: nr.ReleaseDate, Answer: nr.Answer, FoundAt: nr.FoundAt, BookID: nr.BookID}
		if !nr.AnsweredAt.IsZero() {
			t := nr.AnsweredAt
			ar.AnsweredAt = &t
		}
		out.Releases = append(out.Releases, ar)
	}
	if next := offset + len(list.Releases); len(list.Releases) > 0 && next < list.Total {
		out.NextOffset = &next
	}
	writeJSON(w, http.StatusOK, out)
}

// handleAPIReleaseAdd は、新刊を買う予定に入れる(§15)。見送った新刊も入れ直せる。
func (s *Server) handleAPIReleaseAdd(w http.ResponseWriter, r *http.Request) {
	id, ok := releaseID(w, r)
	if !ok {
		return
	}
	b, err := s.books.AddReleaseToWanted(r.Context(), id)
	switch {
	case errors.Is(err, books.ErrNotFound):
		writeError(w, http.StatusNotFound, "new release not found")
	case errors.Is(err, books.ErrExists):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "already added", "code": "already_answered"})
	case err != nil:
		s.apiError(w, "add new release", err)
	default:
		s.writeAdded(w, r, b, false)
	}
}

// handleAPIReleaseDecline は、新刊を見送る(§15)。答えていない新刊だけ。
func (s *Server) handleAPIReleaseDecline(w http.ResponseWriter, r *http.Request) {
	id, ok := releaseID(w, r)
	if !ok {
		return
	}
	err := s.books.DeclineRelease(r.Context(), id)
	switch {
	case errors.Is(err, books.ErrNotFound):
		writeError(w, http.StatusNotFound, "new release not found")
	case errors.Is(err, books.ErrExists):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "already answered", "code": "already_answered"})
	case err != nil:
		s.apiError(w, "decline new release", err)
	default:
		writeJSON(w, http.StatusOK, map[string]string{"answer": string(books.ReleaseDeclined)})
	}
}

func releaseID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusNotFound, "new release not found")
		return 0, false
	}
	return id, true
}

type apiTag struct {
	Name  string `json:"name"`
	Books int    `json:"books"`
}

type apiTagsResponse struct {
	Tags []apiTag `json:"tags"`
	// 全部の数(apiMaxTags を超えたら、tags は頭の apiMaxTags 個)。
	Total int `json:"total"`
}

// handleAPITags は、タグの一覧(名前の順と、付けた本の数)。
func (s *Server) handleAPITags(w http.ResponseWriter, r *http.Request) {
	tags, err := s.books.Tags(r.Context())
	if err != nil {
		s.apiError(w, "tags", err)
		return
	}
	out := apiTagsResponse{Tags: []apiTag{}, Total: len(tags)}
	for _, t := range tags[:min(len(tags), apiMaxTags)] {
		out.Tags = append(out.Tags, apiTag{Name: t.Name, Books: t.Books})
	}
	writeJSON(w, http.StatusOK, out)
}

// decodeAPIBody は、application/json の本文を 1 つ読む。知らない項目・大きすぎる本文は断る。
func decodeAPIBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "content type must be application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, apiMaxBody))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil && dec.Decode(&struct{}{}) != io.EOF {
		err = errors.New("body must be one JSON object")
	}
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return false
		}
		writeError(w, http.StatusBadRequest, "bad request body: "+err.Error())
		return false
	}
	return true
}

func (s *Server) apiError(w http.ResponseWriter, what string, err error) {
	s.log.Error(what, "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

// apiMaxListTags は、本の一覧の絞り込みに渡せるタグの数の上限。
const apiMaxListTags = 20

// apiListBook は、本の一覧の 1 冊。
type apiListBook struct {
	ID          string          `json:"id"`
	ISBN        string          `json:"isbn"`
	Title       string          `json:"title"`
	Series      string          `json:"series"`
	Volume      string          `json:"volume"`
	EditionName string          `json:"edition_name"`
	Authors     []apiAuthor     `json:"authors"`
	Publisher   string          `json:"publisher"`
	ReleaseDate string          `json:"release_date"`
	CoverURL    string          `json:"cover_url"`
	Ownership   books.Ownership `json:"ownership"`
	FormatPaper bool            `json:"format_paper"`
	FormatEbook bool            `json:"format_ebook"`
	// 版(送信の操作の base_version に使う)。
	Version int `json:"version"`
}

type apiListResponse struct {
	Total int           `json:"total"`
	Books []apiListBook `json:"books"`
	// 次のページの offset。続きが無ければ null。
	NextOffset *int `json:"next_offset"`
}

// handleAPIBooks は、本の一覧(Web の一覧と同じ条件・同じ並び。§11)。
// APK は、手元の写しに無い買う予定の本の一覧(ownership=wanted)に使う。
//
//	ownership  owned(既定)・wanted・released。空の値は省いたのと同じ
//	q          タイトル・読み・著者・シリーズ・ISBN・置き場所のどれかに含む本(最大 maxTitleQuery 文字)
//	format     paper・ebook
//	read       0・1
//	tag        全部のタグが付いた本(複数可、最大 apiMaxListTags)
//	sort       title(既定)・author・created・released。desc=1 で逆順
//	limit      1〜books.MaxLimit(既定 books.DefaultLimit)。offset は 0 から
//
// 画面と違い、知らない引数・値は無視せずに 400 にする(APK の誤りに気づけるように)。
func (s *Server) handleAPIBooks(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	for k, vals := range v {
		switch k {
		case "tag":
		case "ownership", "q", "format", "read", "sort", "desc", "limit", "offset":
			if len(vals) > 1 {
				writeError(w, http.StatusBadRequest, "parameter "+strconv.Quote(k)+" appears more than once")
				return
			}
		default:
			writeError(w, http.StatusBadRequest, "unknown parameter "+strconv.Quote(k))
			return
		}
	}
	q := books.Query{Ownership: books.Owned, Text: strings.TrimSpace(v.Get("q")), Tags: v["tag"],
		Sort: books.SortTitle, Limit: books.DefaultLimit}
	switch o := books.Ownership(v.Get("ownership")); o {
	case "":
	case books.Owned, books.Wanted, books.Released:
		q.Ownership = o
	default:
		writeError(w, http.StatusBadRequest, "ownership must be owned, wanted or released")
		return
	}
	if len([]rune(q.Text)) > maxTitleQuery {
		writeError(w, http.StatusBadRequest, "q is longer than "+strconv.Itoa(maxTitleQuery)+" characters")
		return
	}
	if len(q.Tags) > apiMaxListTags {
		writeError(w, http.StatusBadRequest, "at most "+strconv.Itoa(apiMaxListTags)+" tags")
		return
	}
	switch f := books.Format(v.Get("format")); f {
	case books.FormatAny, books.FormatPaper, books.FormatEbook:
		q.Format = f
	default:
		writeError(w, http.StatusBadRequest, "format must be paper or ebook")
		return
	}
	switch rd := v.Get("read"); rd {
	case "":
	case "0", "1":
		read := rd == "1"
		q.Read = &read
	default:
		writeError(w, http.StatusBadRequest, "read must be 0 or 1")
		return
	}
	switch sk := books.SortKey(v.Get("sort")); sk {
	case "":
	case books.SortTitle, books.SortAuthor, books.SortCreated, books.SortReleased:
		q.Sort = sk
	default:
		writeError(w, http.StatusBadRequest, "sort must be title, author, created or released")
		return
	}
	switch d := v.Get("desc"); d {
	case "", "0":
	case "1":
		q.Desc = true
	default:
		writeError(w, http.StatusBadRequest, "desc must be 0 or 1")
		return
	}
	if v.Has("limit") {
		n, err := strconv.Atoi(v.Get("limit"))
		if err != nil || n < 1 || n > books.MaxLimit {
			writeError(w, http.StatusBadRequest, "limit must be 1 to "+strconv.Itoa(books.MaxLimit))
			return
		}
		q.Limit = n
	}
	if v.Has("offset") {
		n, err := strconv.Atoi(v.Get("offset"))
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "offset must be 0 or more")
			return
		}
		q.Offset = n
	}
	page, err := s.books.List(r.Context(), q)
	if err != nil {
		s.apiError(w, "list books", err)
		return
	}
	out := apiListResponse{Total: page.Total, Books: []apiListBook{}}
	for _, b := range page.Books {
		out.Books = append(out.Books, apiListBook{ID: b.ID, ISBN: b.ISBN, Title: b.Title, Series: b.Series,
			Volume: b.Volume, EditionName: b.EditionName, Authors: apiAuthors(b.Authors), Publisher: b.Publisher,
			ReleaseDate: b.ReleaseDate, CoverURL: books.CoverURL(b), Ownership: b.Ownership,
			FormatPaper: b.FormatPaper, FormatEbook: b.FormatEbook, Version: b.Version})
	}
	if next := q.Offset + len(page.Books); len(page.Books) > 0 && next < page.Total {
		out.NextOffset = &next
	}
	writeJSON(w, http.StatusOK, out)
}

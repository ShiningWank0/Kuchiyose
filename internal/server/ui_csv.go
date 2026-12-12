package server

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"kuchiyose/internal/books"
	"kuchiyose/internal/web"
)

// CSV の書き出し・取り込み(§16.5、Web だけ)。
//
//	取り込み:  POST /settings/import(CSV を受け取る)
//	             → 計画を作り、確かめの画面を出す(CSV はサーバーに一時的に持つ)
//	           POST /settings/import/apply(一時的な鍵と、確かめた計画の指紋)
//	             → 持っていた CSV でもう一度計画を作り、指紋が同じときだけ反映する

// 受け取った CSV を、確かめの画面から反映までの間に持っておく上限。
// 1 人で使うアプリなので少しでよい。1 つは books.MaxImportBytes まで、全部で 3 倍まで。
const (
	pendingImportMax = 3
	pendingImportTTL = 30 * time.Minute
)

// 確かめの画面に出す、追加・更新・取り込まない行の数の上限(件数は全部数える)。
const importShowMax = 200

type pendingImport struct {
	data     []byte
	fileName string
	created  time.Time
}

// importStore は、受け取った CSV を一時的に持つ。数と時間に上限がある。
type importStore struct {
	mu      sync.Mutex
	entries map[string]*pendingImport
}

func newImportStore() *importStore { return &importStore{entries: map[string]*pendingImport{}} }

// put は、CSV を持ち、鍵を返す。古いものから捨てて、数の上限に収める。
func (st *importStore) put(now time.Time, data []byte, fileName string) string {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.expire(now)
	for len(st.entries) >= pendingImportMax {
		var oldest string
		for k, e := range st.entries {
			if oldest == "" || e.created.Before(st.entries[oldest].created) {
				oldest = k
			}
		}
		delete(st.entries, oldest)
	}
	var b [16]byte
	rand.Read(b[:])
	token := hex.EncodeToString(b[:])
	st.entries[token] = &pendingImport{data: data, fileName: fileName, created: now}
	return token
}

func (st *importStore) get(now time.Time, token string) *pendingImport {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.expire(now)
	return st.entries[token]
}

func (st *importStore) remove(token string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	delete(st.entries, token)
}

func (st *importStore) expire(now time.Time) {
	for k, e := range st.entries {
		if now.Sub(e.created) > pendingImportTTL {
			delete(st.entries, k)
		}
	}
}

// handleExportCSV は、全部の本を CSV で返す。行ごとに書くので、本の数に比例してメモリーを使わない。
func (s *Server) handleExportCSV(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="kuchiyose-books-`+s.now().Format("20060102")+`.csv"`)
	h.Set("Cache-Control", "no-store")
	if err := s.books.ExportCSV(r.Context(), w); err != nil {
		// 書き始めた後の誤りは、もう 500 を返せない(途中で切れた CSV になる)。記録だけする。
		s.log.Error("export csv", "err", err)
	}
}

// 画面に出す列の名前。
var csvFieldLabels = map[string]string{
	"isbn": "ISBN", "title": "タイトル", "title_reading": "読み", "subtitle": "副題", "series": "シリーズ",
	"volume": "巻", "edition_name": "版の名前", "publisher": "出版社", "release_date": "発売日", "language": "言語",
	"authors": "著者", "ownership": "持ち方", "format_paper": "紙", "format_ebook": "電子", "is_read": "読んだ",
	"copies": "冊数", "location": "置き場所", "memo": "メモ", "tags": "タグ", "info_status": "情報の状態",
	"distinct_edition": "別の版として持つ",
}

type importChangeView struct {
	Label string
	Old   string
	New   string
}

type importUpdateView struct {
	Line    int
	Title   string
	Href    string
	Changes []importChangeView
}

type importData struct {
	// Stage は "upload"(CSV を選ぶ)か "confirm"(確かめる)。
	Stage    string
	Error    string
	MaxMB    int
	MaxRows  int
	Added    string // 反映した後に出す数(GET の ?added=)
	Updated  string
	FileName string
	Token    string
	Plan     *books.ImportPlan
	// Changed は、確かめた後に中身が変わっていて、新しい計画を出し直したこと。
	Changed      bool
	Adds         []books.ImportAdd
	AddsMore     int
	Updates      []importUpdateView
	UpdatesMore  int
	Skipped      []books.ImportIssue
	SkippedMore  int
	SkippedTotal int
}

func (s *Server) renderImport(w http.ResponseWriter, r *http.Request, status int, d importData) {
	d.MaxMB, d.MaxRows = books.MaxImportBytes>>20, books.MaxImportRows
	if d.Stage == "" {
		d.Stage = "upload"
	}
	s.render(w, r, status, "import", web.Page{Title: "CSV の取り込み", Nav: "settings", Notice: noticeOf(r), Data: d})
}

// handleImportForm は、取り込む CSV を選ぶ画面。反映した後はここに戻り、数を出す。
func (s *Server) handleImportForm(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d := importData{}
	if _, err := strconv.Atoi(q.Get("added")); err == nil {
		d.Added = q.Get("added")
	}
	if _, err := strconv.Atoi(q.Get("updated")); err == nil {
		d.Updated = q.Get("updated")
	}
	s.renderImport(w, r, http.StatusOK, d)
}

// handleImportUpload は、CSV を受け取り、計画を作って確かめの画面を出す。まだ何も書かない。
func (s *Server) handleImportUpload(w http.ResponseWriter, r *http.Request) {
	data, name, msg := readImportFile(w, r)
	if msg != "" {
		s.renderImport(w, r, http.StatusBadRequest, importData{Error: msg})
		return
	}
	plan, err := s.books.PlanImport(r.Context(), data)
	if errors.Is(err, books.ErrBadCSV) {
		s.renderImport(w, r, http.StatusBadRequest, importData{Error: "この CSV は読めません(" + err.Error() + ")。"})
		return
	}
	if err != nil {
		s.serverError(w, "plan import", err)
		return
	}
	token := s.imports.put(s.now(), data, name)
	s.renderImport(w, r, http.StatusOK, s.confirmData(plan, token, name, false))
}

// handleImportApply は、確かめた計画を反映する。
func (s *Server) handleImportApply(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	token := r.PostForm.Get("token")
	pi := s.imports.get(s.now(), token)
	if pi == nil {
		s.renderImport(w, r, http.StatusGone, importData{Error: "確かめてから時間がたったので、受け取った CSV を捨てました。もう一度選んでください。"})
		return
	}
	res, plan, err := s.books.ApplyImport(r.Context(), pi.data, r.PostForm.Get("fingerprint"))
	switch {
	case errors.Is(err, books.ErrImportChanged):
		// 確かめた後に本が変わった。新しい計画を出し、確かめ直してもらう。
		s.renderImport(w, r, http.StatusConflict, s.confirmData(plan, token, pi.fileName, true))
		return
	case errors.Is(err, books.ErrBadCSV):
		s.imports.remove(token)
		s.renderImport(w, r, http.StatusBadRequest, importData{Error: "この CSV は読めません(" + err.Error() + ")。"})
		return
	case err != nil:
		s.serverError(w, "apply import", err)
		return
	}
	s.imports.remove(token)
	v := url.Values{"added": {strconv.Itoa(res.Added)}, "updated": {strconv.Itoa(res.Updated)}}
	http.Redirect(w, r, "/settings/import?"+v.Encode(), http.StatusSeeOther)
}

// readImportFile は、multipart の "file" の中身を、大きさの上限まで読む。誤りなら画面に出す文を返す。
func readImportFile(w http.ResponseWriter, r *http.Request) ([]byte, string, string) {
	tooLarge := "ファイルが大きすぎます(" + strconv.Itoa(books.MaxImportBytes>>20) + "MB まで)。"
	// 本文の全体にも上限を付ける(ファイルの外の部分のための余り)。
	r.Body = http.MaxBytesReader(w, r.Body, books.MaxImportBytes+64<<10)
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, "", "CSV のファイルを選んでください。"
	}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return nil, "", "CSV のファイルを選んでください。"
		}
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return nil, "", tooLarge
		}
		if err != nil {
			return nil, "", "ファイルを受け取れませんでした。もう一度選んでください。"
		}
		if part.FormName() != "file" {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(part, books.MaxImportBytes+1))
		if errors.As(err, &mbe) || len(data) > books.MaxImportBytes {
			return nil, "", tooLarge
		}
		if err != nil {
			return nil, "", "ファイルを受け取れませんでした。もう一度選んでください。"
		}
		if len(data) == 0 {
			return nil, "", "CSV のファイルを選んでください。"
		}
		return data, part.FileName(), ""
	}
}

// confirmData は、計画を確かめの画面の形にする。多いときは頭の importShowMax 件だけ出す。
func (s *Server) confirmData(p *books.ImportPlan, token, name string, changed bool) importData {
	d := importData{Stage: "confirm", Plan: p, Token: token, FileName: name, Changed: changed}
	d.Adds, d.AddsMore = headOf(p.Adds, importShowMax)
	ups, more := headOf(p.Updates, importShowMax)
	d.UpdatesMore = more
	for _, u := range ups {
		v := importUpdateView{Line: u.Line, Title: u.Title, Href: "/books/" + u.ID}
		for _, c := range u.Changes {
			label := csvFieldLabels[c.Field]
			if label == "" {
				label = c.Field
			}
			v.Changes = append(v.Changes, importChangeView{Label: label, Old: c.Old, New: c.New})
		}
		d.Updates = append(d.Updates, v)
	}
	d.SkippedTotal = len(p.Conflicts) + len(p.Errors)
	d.Skipped, d.SkippedMore = headOf(append(append([]books.ImportIssue{}, p.Conflicts...), p.Errors...), importShowMax)
	return d
}

func headOf[T any](s []T, n int) ([]T, int) {
	if len(s) <= n {
		return s, 0
	}
	return s[:n], len(s) - n
}

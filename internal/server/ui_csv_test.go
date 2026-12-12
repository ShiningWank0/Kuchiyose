package server

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"kuchiyose/internal/books"
)

// upload は、CSV を multipart で POST /settings/import に送る。
func (f *fixture) upload(t *testing.T, name string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(data)
	mw.Close()
	return f.do(req{method: http.MethodPost, target: "/settings/import", body: buf.String(),
		headers: map[string]string{"Content-Type": mw.FormDataContentType(), "Sec-Fetch-Site": "same-origin"}})
}

var hiddenRe = regexp.MustCompile(`name="(token|fingerprint)" value="([0-9a-f]+)"`)

// confirmForm は、確かめの画面から、反映のフォームの値を取り出す。
func confirmForm(t *testing.T, html string) url.Values {
	t.Helper()
	v := url.Values{}
	for _, m := range hiddenRe.FindAllStringSubmatch(html, -1) {
		v.Set(m[1], m[2])
	}
	if v.Get("token") == "" || v.Get("fingerprint") == "" {
		t.Fatalf("no apply form in:\n%s", html)
	}
	return v
}

func TestExportCSVHandler(t *testing.T) {
	f := newFixture(t, origin)
	f.add(t, books.Input{Title: "本の題", Memo: "=1+1"})
	w := f.do(req{target: "/settings/export.csv"})
	if w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	h := w.Header()
	if h.Get("Content-Type") != "text/csv; charset=utf-8" || h.Get("Cache-Control") != "no-store" ||
		!strings.HasPrefix(h.Get("Content-Disposition"), `attachment; filename="kuchiyose-books-`) {
		t.Errorf("headers = %v", h)
	}
	body := w.Body.String()
	if !strings.HasPrefix(body, "\uFEFFid,isbn,title,") || !strings.Contains(body, "'=1+1") {
		t.Errorf("body = %q", body)
	}
	mustContain(t, f.do(req{target: "/settings"}).Body.String(), `href="/settings/export.csv"`, `href="/settings/import"`)
}

func TestImportHandlers(t *testing.T) {
	f := newFixture(t, origin)
	a := f.add(t, books.Input{Title: "本の題"})
	data := []byte("id,title,version\n" + a.ID + ",新しい題," + strconv.Itoa(a.Version) + "\n,追加する本,\n")

	mustContain(t, f.do(req{target: "/settings/import"}).Body.String(), `enctype="multipart/form-data"`)

	w := f.upload(t, "books.csv", data)
	if w.Code != http.StatusOK {
		t.Fatalf("upload status %d: %s", w.Code, w.Body)
	}
	html := w.Body.String()
	mustContain(t, html, "追加 <span class=\"num\">1</span> 冊", "更新 <span class=\"num\">1</span> 冊",
		"新しい題", "追加する本", "まだ何も変えていません")
	form := confirmForm(t, html)
	if got := f.get(t, a.ID); got.Title != "本の題" {
		t.Fatalf("changed before confirm: %+v", got)
	}

	w = f.post("/settings/import/apply", form)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/settings/import?added=1&updated=1" {
		t.Fatalf("apply: %d %v", w.Code, w.Header())
	}
	if got := f.get(t, a.ID); got.Title != "新しい題" {
		t.Errorf("not applied: %+v", got)
	}
	mustContain(t, f.do(req{target: "/settings/import?added=1&updated=1"}).Body.String(), "取り込みました")
	// 反映した後は、同じ鍵では反映できない。
	if w := f.post("/settings/import/apply", form); w.Code != http.StatusGone {
		t.Errorf("second apply: %d", w.Code)
	}
}

// 確かめた後に本が変わったら、反映せず、作り直した計画を出す。
func TestImportApplyChanged(t *testing.T) {
	f := newFixture(t, origin)
	a := f.add(t, books.Input{Title: "本の題"})
	form := confirmForm(t, f.upload(t, "b.csv", []byte("id,title\n"+a.ID+",新しい題\n")).Body.String())
	if _, err := f.srv.books.Update(context.Background(), a.ID, 0, books.Patch{Memo: ptrTo("変えた")}); err != nil {
		t.Fatal(err)
	}
	w := f.post("/settings/import/apply", form)
	if w.Code != http.StatusConflict {
		t.Fatalf("status %d", w.Code)
	}
	mustContain(t, w.Body.String(), "確かめている間に本が変わった")
	if got := f.get(t, a.ID); got.Title != "本の題" {
		t.Errorf("applied: %+v", got)
	}
	// 出し直した計画なら反映できる。
	if w := f.post("/settings/import/apply", confirmForm(t, w.Body.String())); w.Code != http.StatusSeeOther {
		t.Errorf("reconfirmed apply: %d", w.Code)
	}
}

func ptrTo[T any](v T) *T { return &v }

func TestImportUploadErrors(t *testing.T) {
	f := newFixture(t, origin)
	for name, data := range map[string][]byte{
		"empty":   nil,
		"unknown": []byte("title,price\nx,1\n"),
		"large":   bytes.Repeat([]byte("a"), books.MaxImportBytes+1),
	} {
		if w := f.upload(t, "b.csv", data); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	// 時間がたつと、受け取った CSV を捨てる。
	form := confirmForm(t, f.upload(t, "b.csv", []byte("title\nx\n")).Body.String())
	f.clock.t = f.clock.t.Add(pendingImportTTL + time.Minute)
	if w := f.post("/settings/import/apply", form); w.Code != http.StatusGone {
		t.Errorf("expired: %d", w.Code)
	}
	if n, _ := f.srv.books.PlanImport(context.Background(), []byte("title\nx\n")); len(n.Adds) != 1 {
		t.Errorf("expired upload was applied")
	}
}

func TestImportStoreLimits(t *testing.T) {
	st := newImportStore()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var tokens []string
	for i := range pendingImportMax + 2 {
		tokens = append(tokens, st.put(now.Add(time.Duration(i)*time.Second), []byte("x"), ""))
	}
	if len(st.entries) != pendingImportMax {
		t.Errorf("entries = %d", len(st.entries))
	}
	if st.get(now, tokens[0]) != nil || st.get(now, tokens[len(tokens)-1]) == nil {
		t.Error("oldest should go first")
	}
	if st.get(now.Add(pendingImportTTL+time.Hour), tokens[len(tokens)-1]) != nil {
		t.Error("expired entry was kept")
	}
}

package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"kuchiyose/internal/books"
)

var jsonHeader = map[string]string{"Content-Type": "application/json"}

func decodeAs[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return v
}

func postOp(f *fixture, body string, headers map[string]string) (int, string) {
	if headers == nil {
		headers = jsonHeader
	}
	w := f.do(req{method: http.MethodPost, target: "/api/sync/operations", body: body, headers: headers})
	return w.Code, w.Body.String()
}

const addOp = `{"op_id":"00000000-0000-4000-8000-000000000001","kind":"add_manual","book":{"title":"本","tags":["漫画"]}}`

// APK の HttpURLConnection は Origin も Sec-Fetch-Site も付けないので通る。
func TestSyncOperationFromAPK(t *testing.T) {
	f := newFixture(t, origin)
	code, body := postOp(f, addOp, nil)
	if code != http.StatusOK {
		t.Fatalf("add: %d %s", code, body)
	}
	res := decodeAs[books.OpResult](t, body)
	if res.Status != books.OpApplied || res.Book == nil || res.Book.TitleNorm == "" || res.Replayed {
		t.Fatalf("add result = %+v", res)
	}
	// 同じ op_id は 1 回だけ反映し、同じ結果を返す。
	code, body = postOp(f, addOp, nil)
	again := decodeAs[books.OpResult](t, body)
	if code != http.StatusOK || !again.Replayed || again.BookID != res.BookID {
		t.Fatalf("replay: %d %+v", code, again)
	}
	// 食い違い(§17.5)も 200 で、status で分かる。
	code, body = postOp(f, `{"op_id":"00000000-0000-4000-8000-000000000002","kind":"set_read","book_id":"`+
		res.BookID+`","base_version":9,"is_read":true}`, nil)
	changed := decodeAs[books.OpResult](t, body)
	if code != http.StatusOK || changed.Status != books.OpChanged || changed.Book.Version != res.Book.Version {
		t.Fatalf("conflict: %d %+v", code, changed)
	}
}

func TestSyncOperationRejectsCrossSiteAndNoUser(t *testing.T) {
	f := newFixture(t, origin)
	w := f.do(req{method: http.MethodPost, target: "/api/sync/operations", body: addOp, headers: map[string]string{
		"Content-Type": "application/json", "Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example.net"}})
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST: %d", w.Code)
	}
	w = f.do(req{method: http.MethodPost, target: "/api/sync/operations", body: addOp, headers: jsonHeader, noUser: true})
	if w.Code != http.StatusForbidden {
		t.Fatalf("without user: %d", w.Code)
	}
	if w := f.do(req{target: "/api/sync/changes?since=0", noUser: true}); w.Code != http.StatusForbidden {
		t.Fatalf("changes without user: %d", w.Code)
	}
	// 断った操作は反映も記録もしていないので、APK からの同じ操作は 1 回目として反映する。
	code, body := postOp(f, addOp, nil)
	if res := decodeAs[books.OpResult](t, body); code != http.StatusOK || res.Replayed {
		t.Fatalf("after rejected: %d %+v", code, res)
	}
}

func TestSyncOperationBadRequests(t *testing.T) {
	f := newFixture(t, origin)
	for _, tc := range []struct {
		name    string
		body    string
		headers map[string]string
		want    int
	}{
		{"no content type", addOp, map[string]string{}, http.StatusUnsupportedMediaType},
		{"form", addOp, map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, http.StatusUnsupportedMediaType},
		{"unknown field", `{"op_id":"00000000-0000-4000-8000-000000000003","kind":"delete","extra":1}`, nil, http.StatusBadRequest},
		{"unknown book field", `{"op_id":"00000000-0000-4000-8000-000000000003","kind":"add_manual","book":{"title":"x","cover":"a"}}`, nil, http.StatusBadRequest},
		{"two objects", addOp + addOp, nil, http.StatusBadRequest},
		{"not json", `op`, nil, http.StatusBadRequest},
		{"empty", ``, nil, http.StatusBadRequest},
		{"bad shape", `{"op_id":"00000000-0000-4000-8000-000000000003","kind":"set_read"}`, nil, http.StatusBadRequest},
		{"too large", `{"op_id":"00000000-0000-4000-8000-000000000003","kind":"add_manual","book":{"title":"` +
			strings.Repeat("あ", maxOperationBody/3+1) + `"}}`, nil, http.StatusRequestEntityTooLarge},
		{"cover not yet", `{"op_id":"00000000-0000-4000-8000-000000000003","kind":"cover"}`, nil, http.StatusUnprocessableEntity},
	} {
		if code, body := postOp(f, tc.body, tc.headers); code != tc.want {
			t.Errorf("%s: %d %s, want %d", tc.name, code, body, tc.want)
		}
	}
	if w := f.do(req{target: "/api/sync/operations"}); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET operations: %d", w.Code)
	}
}

func TestSyncChanges(t *testing.T) {
	f := newFixture(t, origin)
	for i := range 3 {
		body := `{"op_id":"00000000-0000-4000-8000-00000000001` + string(rune('0'+i)) + `","kind":"add_manual","book":{"title":"本"}}`
		if code, b := postOp(f, body, nil); code != http.StatusOK {
			t.Fatalf("add: %d %s", code, b)
		}
	}
	// 2 冊ずつ取る。
	w := f.do(req{target: "/api/sync/changes?since=0&limit=2"})
	first := decodeAs[books.Changes](t, w.Body.String())
	if w.Code != http.StatusOK || len(first.Books) != 2 || !first.HasMore || first.Next == "" || first.ChangeSeq != nil {
		t.Fatalf("first page: %d %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content type %q", ct)
	}
	w = f.do(req{target: "/api/sync/changes?limit=2&cursor=" + url.QueryEscape(first.Next)})
	second := decodeAs[books.Changes](t, w.Body.String())
	if w.Code != http.StatusOK || len(second.Books) != 1 || second.HasMore || second.ChangeSeq == nil {
		t.Fatalf("second page: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"removed":[]`) || !strings.Contains(w.Body.String(), `"tags":[]`) {
		t.Fatalf("empty lists must be [] not null: %s", w.Body.String())
	}

	for _, q := range []string{
		"", "since=0&cursor=d.1.", "since=-1", "since=x", "cursor=bad", "since=0&limit=0",
		"since=0&limit=1001", "since=0&since=1", "since=0&page=2",
	} {
		if w := f.do(req{target: "/api/sync/changes?" + q}); w.Code != http.StatusBadRequest {
			t.Errorf("query %q: %d", q, w.Code)
		}
	}
}

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"kuchiyose/internal/books"
	"kuchiyose/internal/normalize"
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
		{"cover as json", `{"op_id":"00000000-0000-4000-8000-000000000003","kind":"cover"}`, nil, http.StatusBadRequest},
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
		body := `{"op_id":"00000000-0000-4000-8000-00000000001` + string(rune('0'+i)) + `","kind":"add_manual","book":{"title":"本 ` + string(rune('0'+i)) + `"}}`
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
	if !strings.Contains(w.Body.String(), `"removed":[]`) || !strings.Contains(w.Body.String(), `"tags":[]`) ||
		!strings.Contains(w.Body.String(), `"title":"本 2","series":""`) {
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

// 消した本の印を消した後、その範囲にかかる since で取り直すと、reset と全部の写しを返す(§17.6)。
func TestSyncChangesReset(t *testing.T) {
	f := newFixture(t, origin)
	keep := f.add(t, books.Input{Title: "残る本"})
	gone := f.add(t, books.Input{Title: "消す本"})
	w := f.do(req{target: "/api/sync/changes?since=0"})
	since := *decodeAs[books.Changes](t, w.Body.String()).ChangeSeq
	if err := f.srv.books.Delete(context.Background(), gone.ID); err != nil {
		t.Fatal(err)
	}
	target := "/api/sync/changes?since=" + strconv.FormatInt(since, 10)
	if ch := decodeAs[books.Changes](t, f.do(req{target: target}).Body.String()); ch.Reset || len(ch.Removed) != 1 {
		t.Fatalf("before purge: %+v", ch)
	}
	// 印の時刻はデータベースの時計で付くので、181 日先の時刻で消す。
	if _, err := f.srv.books.PurgeSyncRecords(context.Background(), time.Now().Add(books.SyncRetention+24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	w = f.do(req{target: target})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"reset":true`) {
		t.Fatalf("after purge: %d %s", w.Code, w.Body.String())
	}
	ch := decodeAs[books.Changes](t, w.Body.String())
	if len(ch.Books) != 1 || ch.Books[0].ID != keep.ID || len(ch.Removed) != 0 || ch.ChangeSeq == nil {
		t.Fatalf("after purge: %+v", ch)
	}
	// 新しい番号からは、ふつうの差分。
	w = f.do(req{target: "/api/sync/changes?since=" + strconv.FormatInt(*ch.ChangeSeq, 10)})
	if !strings.Contains(w.Body.String(), `"reset":false`) {
		t.Fatalf("next sync: %s", w.Body.String())
	}
}

func TestSyncSeries(t *testing.T) {
	f := newFixture(t, origin)
	ctx := context.Background()
	w := f.do(req{target: "/api/sync/series"})
	if w.Code != http.StatusOK || w.Body.String() != "{\"series\":[]}\n" || w.Header().Get("ETag") == "" {
		t.Fatalf("empty: %d %q %v", w.Code, w.Body.String(), w.Header())
	}
	f.add(t, books.Input{Title: "月の船 1", Series: "月の船", Volume: "1"})
	f.add(t, books.Input{Title: "風の門 1", Series: "風の門", Volume: "1"})
	for _, nr := range []books.NewRelease{
		{Title: "月の船 7", Series: "月の船", Volume: "7"},
		{Title: "知らない 3", Series: "知らないシリーズ", Volume: "3"},
	} {
		if _, err := f.srv.books.AddNewRelease(ctx, nr); err != nil {
			t.Fatal(err)
		}
	}
	w = f.do(req{target: "/api/sync/series"})
	key := normalize.SeriesKey("月の船")
	if w.Code != http.StatusOK || w.Body.String() != `{"series":[{"series_norm":"`+key+`","known_latest":7}]}`+"\n" {
		t.Fatalf("series: %d %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("content type = %q", ct)
	}
	// 写しの本の series_norm と同じ形。
	sr, err := f.srv.books.SeriesByKey(ctx, key)
	if err != nil || sr.KnownLatest != 7 {
		t.Fatalf("web: %+v, %v", sr, err)
	}

	// 変わっていなければ 304(本文なし)。変われば ETag も変わる。
	etag := w.Header().Get("ETag")
	if w := f.do(req{target: "/api/sync/series", headers: map[string]string{"If-None-Match": etag}}); w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Fatalf("not modified: %d %q", w.Code, w.Body.String())
	}
	if _, err := f.srv.books.AddNewRelease(ctx, books.NewRelease{Title: "風の門 2", Series: "風の門", Volume: "2"}); err != nil {
		t.Fatal(err)
	}
	w = f.do(req{target: "/api/sync/series", headers: map[string]string{"If-None-Match": etag}})
	if w.Code != http.StatusOK || w.Header().Get("ETag") == etag || !strings.Contains(w.Body.String(), `"known_latest":2`) {
		t.Fatalf("changed: %d %s", w.Code, w.Body.String())
	}

	wantStatus(t, f.do(req{target: "/api/sync/series?since=0"}), http.StatusBadRequest)
	if w := f.do(req{target: "/api/sync/series", noUser: true}); w.Code != http.StatusForbidden {
		t.Errorf("no user: %d", w.Code)
	}
}

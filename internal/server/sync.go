package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"

	"kuchiyose/internal/books"
)

// APK と送受信する API(§17.1・§17.4・§17.5・§17.6)。
// 認証(forward-auth)と、ブラウザーからの別のサイトの POST を断る守りは、server.go の外側の処理が受け持つ。

// maxOperationBody は、操作 1 件の本文の大きさの上限。手入力の追加でも数 KB なので、十分に大きい。
const maxOperationBody = 64 << 10

// handleSyncChanges は、写しの取り直し(§17.6)。
//
//	GET /api/sync/changes?since=<変更番号>[&limit=<数>]   … 始め(since=0 なら全部)
//	GET /api/sync/changes?cursor=<next>[&limit=<数>]      … 続き
func (s *Server) handleSyncChanges(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad query")
		return
	}
	for k, v := range q {
		if (k != "since" && k != "cursor" && k != "limit") || len(v) != 1 {
			writeError(w, http.StatusBadRequest, "query may have since or cursor, and limit, each once")
			return
		}
	}
	var from books.Cursor
	switch {
	case q.Has("since") == q.Has("cursor"):
		writeError(w, http.StatusBadRequest, "give exactly one of since and cursor")
		return
	case q.Has("since"):
		n, err := strconv.ParseInt(q.Get("since"), 10, 64)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "since must be a change number (0 or more)")
			return
		}
		from = books.StartCursor(n)
	default:
		if from, err = books.ParseCursor(q.Get("cursor")); err != nil {
			writeError(w, http.StatusBadRequest, "bad cursor")
			return
		}
	}
	limit := books.DefaultChangesLimit
	if q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > books.MaxChangesLimit {
			writeError(w, http.StatusBadRequest, "limit must be 1 to "+strconv.Itoa(books.MaxChangesLimit))
			return
		}
	}
	ch, err := s.books.Changes(r.Context(), from, limit)
	if err != nil {
		s.log.Error("sync changes", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, ch)
}

// handleSyncOperation は、APK が貯めた操作を 1 件受け取る(§17.4 の 4)。
// 反映した(または前に反映した)操作は 200 と結果を返す。食い違い(§17.5)も 200 で、結果の status で分かる。
func (s *Server) handleSyncOperation(w http.ResponseWriter, r *http.Request) {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "content type must be application/json")
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxOperationBody))
	dec.DisallowUnknownFields()
	var op books.Operation
	err := dec.Decode(&op)
	if err == nil && dec.Decode(&struct{}{}) != io.EOF {
		err = errors.New("body must be one JSON object")
	}
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeError(w, http.StatusBadRequest, "bad operation: "+err.Error())
		return
	}

	res, err := s.books.ApplyOperation(r.Context(), op)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, res)
	case errors.Is(err, books.ErrBadOperation):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		s.log.Error("sync operation", "kind", op.Kind, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

// seriesLatestResponse は、GET /api/sync/series の応答。
type seriesLatestResponse struct {
	// 持っている本のあるシリーズのうち、知っている最新の巻があるもの(series_norm の順)。
	Series []books.SeriesLatest `json:"series"`
}

// handleSyncSeries は、シリーズごとの「知っている最新の巻」を返す(§12・§17.6)。
// APK は写しの取り直しの後にこれを取り、オフラインの抜けた巻の計算(持っている最大の巻と、知っている最新の巻の
// 大きいほうまで)に使う。値は Web のシリーズの画面と同じ(books.KnownLatestBySeries)。
//
//	GET /api/sync/series   (If-None-Match に前の ETag を付ければ、変わっていないとき 304)
//
// 中身は毎回まるごと(差分にしない)。シリーズ 1 つ 40 バイトほどなので、写しの本(1 冊 150 バイトほど)より
// ずっと小さく、変わっていなければ 304 で本文を送らない。
func (s *Server) handleSyncSeries(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		writeError(w, http.StatusBadRequest, "no query parameters")
		return
	}
	ls, err := s.books.KnownLatestBySeries(r.Context())
	if err != nil {
		s.log.Error("sync series", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	body, err := json.Marshal(seriesLatestResponse{Series: ls})
	if err != nil {
		s.log.Error("sync series", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	body = append(body, '\n')
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(body)
}

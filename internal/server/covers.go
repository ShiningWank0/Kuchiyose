package server

import (
	"errors"
	"mime"
	"net/http"
	"net/url"

	"kuchiyose/internal/books"
	"kuchiyose/internal/covers"
	"kuchiyose/internal/web"
)

// 表紙を配る・受け取る(§9)。どれも認証の内側。
//
//	GET  /covers/{id}?v=<ハッシュ>       … 表紙の画像(JPEG)
//	POST /api/books/{id}/cover           … Web の切り取りの画面から(本文は画像そのもの)
//	POST /api/sync/covers?op_id=&book_id= … APK の操作の cover(本文は画像そのもの。op_id で 1 回だけ)

// MaxCoverUploadBytes は、受け取る画像の本文の大きさの上限。切り取った表紙は数百 KB だが、
// 端末が縮める前の写真を送ることもあるので、スマートフォンの写真 1 枚が入る大きさにする。
const MaxCoverUploadBytes = 8 << 20

// handleCover は、本の表紙を配る。v が今の表紙のハッシュと同じなら、長くキャッシュしてよい
// (中身が変われば URL が変わる)。v が違うか無ければ、毎回確かめさせる。
func (s *Server) handleCover(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	f, v, err := s.books.OpenCover(r.Context(), id)
	if errors.Is(err, books.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, "open cover", err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		s.serverError(w, "stat cover", err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("ETag", `"`+v+`"`)
	if r.URL.Query().Get("v") == v {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "private, no-cache")
	}
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// imageBody は、本文が JPEG か PNG の画像であることを確かめる。違えば 415 を返して false。
func imageBody(w http.ResponseWriter, r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || (mt != "image/jpeg" && mt != "image/png") {
		writeError(w, http.StatusUnsupportedMediaType, "content type must be image/jpeg or image/png")
		return false
	}
	return true
}

// readCover は、本文の画像を読んで書き直す。大きすぎれば 413 を返して ok = false。
// 画像として使えないときは、badImage にわけを入れて ok = true(呼ぶ側が 400 にするか、rejected を記録する)。
func (s *Server) readCover(w http.ResponseWriter, r *http.Request) (jpeg []byte, badImage error, ok bool) {
	body := http.MaxBytesReader(w, r.Body, MaxCoverUploadBytes)
	jpeg, err := covers.Process(r.Context(), body, MaxCoverUploadBytes)
	if _, isMax := errors.AsType[*http.MaxBytesError](err); isMax || errors.Is(err, covers.ErrTooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "image too large")
		return nil, nil, false
	}
	if covers.IsBadImage(err) {
		return nil, err, true
	}
	if err != nil {
		if r.Context().Err() == nil {
			s.log.Error("read cover", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
		}
		return nil, nil, false
	}
	return jpeg, nil, true
}

type coverResponse struct {
	CoverURL string `json:"cover_url"`
}

// handleCoverUpload は、Web の切り取りの画面から、自分で撮った表紙を受け取る(§9)。
func (s *Server) handleCoverUpload(w http.ResponseWriter, r *http.Request) {
	if !imageBody(w, r) {
		return
	}
	jpeg, bad, ok := s.readCover(w, r)
	if !ok {
		return
	}
	if bad != nil {
		writeError(w, http.StatusBadRequest, bad.Error())
		return
	}
	b, err := s.books.SetCover(r.Context(), r.PathValue("id"), jpeg, books.OwnCover)
	switch {
	case errors.Is(err, books.ErrNotFound):
		writeError(w, http.StatusNotFound, "book not found")
	case err != nil:
		s.log.Error("set cover", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	default:
		writeJSON(w, http.StatusOK, coverResponse{CoverURL: books.CoverURL(b)})
	}
}

// handleSyncCover は、APK の操作の cover を 1 件受け取る(§17.1・§17.4)。結果の形は /api/sync/operations と同じ。
// 前に受け取った op_id なら、画像を読まずに記録した結果を返す。
func (s *Server) handleSyncCover(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) != 2 || len(q["op_id"]) != 1 || len(q["book_id"]) != 1 {
		writeError(w, http.StatusBadRequest, "query must be exactly op_id and book_id")
		return
	}
	op := books.CoverOp{OpID: q.Get("op_id"), BookID: q.Get("book_id")}
	if !imageBody(w, r) {
		return
	}
	ctx := r.Context()
	prev, err := s.books.StoredResult(ctx, op.OpID, books.OpCover)
	switch {
	case errors.Is(err, books.ErrBadOperation):
		writeError(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		s.log.Error("sync cover", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	case prev != nil:
		writeJSON(w, http.StatusOK, prev)
		return
	}
	var ok bool
	if op.JPEG, op.Invalid, ok = s.readCover(w, r); !ok {
		return
	}
	res, err := s.books.ApplyCover(ctx, op)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, res)
	case errors.Is(err, books.ErrBadOperation):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		s.log.Error("sync cover", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

type cropData struct {
	ID, Title, Back string
	// OpenCV は、四隅の自動検出に使う OpenCV.js の URL。ビルドに入っていなければ空(手で合わせるだけ)。
	OpenCV string
}

// handleCropPage は、表紙の切り取りの画面(§9)。切り取りは画面の中(js/crop.js)で行い、
// 切り出した画像を POST /api/books/{id}/cover に送る。
func (s *Server) handleCropPage(w http.ResponseWriter, r *http.Request) {
	b := s.bookOr404(w, r)
	if b == nil {
		return
	}
	d := cropData{ID: b.ID, Title: b.Title, Back: bookHref(b.ID, "")}
	if vp, ok := s.ui.Vendor("opencv-js"); ok && vp.Available {
		d.OpenCV = vp.URL("opencv.js")
	}
	s.render(w, r, http.StatusOK, "crop", web.Page{Title: "表紙を設定", Nav: "books", Scripts: []string{"js/crop.js"}, Data: d})
}

// Package server は、HTTP の道筋(ルート)と応答をまとめる。
package server

import (
	"crypto/ecdsa"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"kuchiyose/internal/auth"
	"kuchiyose/internal/books"
	"kuchiyose/internal/identity"
	"kuchiyose/internal/ratelimit"
	"kuchiyose/internal/refresh"
	"kuchiyose/internal/sources"
	"kuchiyose/internal/web"
)

// 認証なしで通すパスの回数の制限(§19.7): 送り元ごとに 1 分 10 回。
const (
	identityLimit  = 10
	identityWindow = time.Minute
)

// Options は、New に渡すもの。
type Options struct {
	DB *sql.DB
	// Key は、サーバーの鍵(ECDSA P-256)。
	Key *ecdsa.PrivateKey
	// PublicOrigin は、正規化した公開のオリジン。空なら確かめと登録を止める。
	PublicOrigin string
	Auth         auth.Config
	Logger       *slog.Logger
	// Now は、時刻を返す関数(テスト用)。nil なら time.Now。
	Now func() time.Time
	// Sources は、本の情報を引く情報源(§5.2)。nil なら問い合わせない(テスト用)。
	Sources *sources.Client
	// Refresher は、本の画面の「今すぐ引き直す」で 1 冊を引く(§7)。Sources と同じ Client を使うこと。
	// nil なら引き直さない(テスト用)。
	Refresher *refresh.Refresher
	// Covers は、スキャンした本(まだ登録していない本)の表紙を情報源から取ってくるもの(§8 の 2)。
	// 情報源の間隔を守るため、Refresher と同じ *covers.Fetcher を渡すこと。nil なら取らない(テスト用)。
	Covers CoverFetcher
	// Version は、アプリの版(「このアプリについて」に出す)。
	Version string
	// DataDir は、データのフォルダー。表紙はその covers/ に置く。空なら表紙を扱わない(テスト用)。
	DataDir string
	// RateLimitMaxEntries は、回数の制限で覚える送り元の数の上限(テスト用)。0 なら既定の値。
	RateLimitMaxEntries int
}

// Server は、kuchiyose の HTTP の処理。
type Server struct {
	key     *ecdsa.PrivateKey
	pub     []byte // 公開鍵の SubjectPublicKeyInfo の DER
	origin  string
	pairing *identity.PairingStore
	limiter *ratelimit.Limiter
	log     *slog.Logger
	ui      *web.Web
	books   *books.Store
	src     *sources.Client
	refresh *refresh.Refresher
	// coverFetch と scanCovers は、スキャンした本の表紙(scan_cover.go)。
	coverFetch CoverFetcher
	scanCovers *scanCoverCache
	imports    *importStore
	version    string
	now        func() time.Time
	handler    http.Handler
}

// New は Server を作る。
func New(o Options) *Server {
	log := o.Logger
	if log == nil {
		log = slog.Default()
	}
	if o.Auth.Logger == nil {
		o.Auth.Logger = log
	}
	ui, err := web.New()
	if err != nil {
		panic(err) // 埋め込んだファイルの誤りなので、テストで見つかる
	}
	pub, err := identity.PublicKeyDER(&o.Key.PublicKey)
	if err != nil {
		panic(err) // LoadOrCreateKey は P-256 の鍵しか返さない
	}
	s := &Server{
		key:        o.Key,
		pub:        pub,
		origin:     o.PublicOrigin,
		pairing:    &identity.PairingStore{DB: o.DB, Now: o.Now},
		limiter:    ratelimit.New(identityLimit, identityWindow, o.RateLimitMaxEntries, o.Now),
		log:        log,
		ui:         ui,
		books:      books.New(o.DB).WithCoverDir(o.DataDir),
		src:        o.Sources,
		refresh:    o.Refresher,
		coverFetch: o.Covers,
		scanCovers: newScanCoverCache(),
		imports:    newImportStore(),
		version:    o.Version,
		now:        o.Now,
	}
	if s.now == nil {
		s.now = time.Now
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/session", s.handleSession)
	mux.HandleFunc("POST /api/pair/codes", s.handlePairCreate)
	mux.HandleFunc("POST /api/pair/complete", s.handlePairComplete)
	// APK との送受信(sync.go)。
	mux.HandleFunc("GET /api/sync/changes", s.handleSyncChanges)
	mux.HandleFunc("GET /api/sync/series", s.handleSyncSeries)
	mux.HandleFunc("POST /api/sync/operations", s.handleSyncOperation)
	// 表紙を配る・受け取る(covers.go)。
	mux.HandleFunc("GET /covers/{id}", s.handleCover)
	mux.HandleFunc("POST /api/books/{id}/cover", s.handleCoverUpload)
	mux.HandleFunc("POST /api/sync/covers", s.handleSyncCover)
	// APK がオンラインのときの JSON の API(api_online.go)。
	mux.HandleFunc("GET /api/check", s.handleAPICheck)
	mux.HandleFunc("GET /api/check/cover", s.handleScanCover)
	mux.HandleFunc("GET /api/books/{id}", s.handleAPIBook)
	mux.HandleFunc("GET /api/search", s.handleAPISearch)
	mux.HandleFunc("POST /api/search/add", s.handleAPISearchAdd)
	mux.HandleFunc("GET /api/releases", s.handleAPIReleases)
	mux.HandleFunc("POST /api/releases/{id}/add", s.handleAPIReleaseAdd)
	mux.HandleFunc("POST /api/releases/{id}/decline", s.handleAPIReleaseDecline)
	mux.HandleFunc("GET /api/tags", s.handleAPITags)
	mux.HandleFunc("GET /api/books", s.handleAPIBooks)
	// Web の画面(ui.go)。静的ファイルも認証の内側で配る。
	mux.HandleFunc("GET "+web.StaticPrefix, ui.ServeStatic)
	mux.HandleFunc("GET /{$}", s.handleHome)
	mux.HandleFunc("GET /books/new", s.handleNewForm)
	mux.HandleFunc("POST /books", s.handleCreate)
	mux.HandleFunc("GET /books/{id}", s.handleBook)
	mux.HandleFunc("POST /books/{id}", s.handleUpdate)
	mux.HandleFunc("GET /books/{id}/edit", s.handleEditForm)
	mux.HandleFunc("GET /books/{id}/cover", s.handleCropPage)
	mux.HandleFunc("POST /books/{id}/quick", s.handleQuick)
	mux.HandleFunc("POST /books/{id}/tags", s.handleTag)
	mux.HandleFunc("GET /books/{id}/delete", s.handleDeleteConfirm)
	mux.HandleFunc("POST /books/{id}/delete", s.handleDelete)
	mux.HandleFunc("GET /series", s.handleSeries)
	mux.HandleFunc("POST /books/{id}/refetch", s.handleRefetch)
	mux.HandleFunc("GET /scan", s.handleScan)
	mux.HandleFunc("GET /scan/lookup", s.handleScanLookup)
	mux.HandleFunc("POST /scan/register", s.handleScanRegister)
	mux.HandleFunc("GET /settings/about", s.handleAbout)
	mux.HandleFunc("GET /settings", s.handleSettings)
	mux.HandleFunc("POST /settings/refresh-time", s.handleRefreshTime)
	mux.HandleFunc("GET /settings/tags", s.handleTags)
	mux.HandleFunc("POST /settings/tags", s.handleTagRename)
	// CSV の書き出し・取り込み(ui_csv.go)。
	mux.HandleFunc("GET /settings/export.csv", s.handleExportCSV)
	mux.HandleFunc("GET /settings/import", s.handleImportForm)
	mux.HandleFunc("POST /settings/import", s.handleImportUpload)
	mux.HandleFunc("POST /settings/import/apply", s.handleImportApply)
	mux.HandleFunc("GET /releases", s.handleReleases)
	mux.HandleFunc("POST /releases/{id}", s.handleReleaseAnswer)
	mux.HandleFunc("GET /search", s.handleSearch)
	mux.HandleFunc("POST /search/add", s.handleSearchAdd)
	mux.HandleFunc("GET "+web.VendorPrefix, ui.ServeVendor)

	// ブラウザーからの別のサイトの POST などを断る(標準の CSRF の守り)。
	// APK の HttpURLConnection は Sec-Fetch-Site も Origin も付けないので通る。
	cop := http.NewCrossOriginProtection()
	if s.origin != "" {
		if err := cop.AddTrustedOrigin(s.origin); err != nil {
			panic(err) // 正規化した値なので起きない
		}
	}

	guard := auth.New(o.Auth)
	public := s.rateLimited(guard, http.HandlerFunc(s.handleIdentity))
	s.handler = securityHeaders(guard.Wrap(public, cop.Handler(mux)))
	return s
}

// ServeHTTP は http.Handler を満たす。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

// Fingerprint は、サーバーの鍵の指紋を返す。
func (s *Server) Fingerprint() string { return identity.Fingerprint(s.pub) }

func (s *Server) rateLimited(g *auth.Guard, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok, retry := s.limiter.Allow(g.ClientKey(r))
		if !ok {
			secs := int((retry + time.Second - 1) / time.Second)
			w.Header().Set("Retry-After", strconv.Itoa(max(secs, 1)))
			writeError(w, http.StatusTooManyRequests, "too many requests")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// identityResponse は、GET /.well-known/kuchiyose/identity の応答(§19.5)。
// バイナリの値は base64url(パディングなし)。
type identityResponse struct {
	App       string `json:"app"`
	Protocol  int    `json:"protocol"`
	Origin    string `json:"origin"`
	PublicKey string `json:"public_key"`
	Signature string `json:"signature"`
	// PairProof は、有効な登録コードがあるときだけ付ける。
	PairProof string `json:"pair_proof,omitempty"`
}

func (s *Server) handleIdentity(w http.ResponseWriter, r *http.Request) {
	if s.origin == "" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	// クエリは nonce ちょうど 1 つだけを受け付ける。
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) != 1 || len(q["nonce"]) != 1 {
		writeError(w, http.StatusBadRequest, "query must be exactly one nonce")
		return
	}
	nonce, err := identity.ParseNonce(q["nonce"][0])
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	sig, err := identity.Sign(s.key, s.origin, nonce)
	if err != nil {
		s.log.Error("sign identity", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	resp := identityResponse{
		App:       identity.AppName,
		Protocol:  identity.ProtocolVersion,
		Origin:    s.origin,
		PublicKey: identity.Encoding.EncodeToString(s.pub),
		Signature: identity.Encoding.EncodeToString(sig),
	}
	code, ok, err := s.pairing.Active(r.Context())
	if err != nil {
		s.log.Error("read pairing code", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if ok {
		resp.PairProof = identity.Encoding.EncodeToString(identity.PairProof(code, s.origin, nonce, s.pub))
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.UserFromContext(r.Context())
	writeJSON(w, http.StatusOK, map[string]string{"user": user})
}

type pairCodeResponse struct {
	// Code は、区切りのない登録コード(QR コードに入れる形)。
	Code string `json:"code"`
	// Display は、4 文字ずつ区切った表示用の形。
	Display   string    `json:"display"`
	ExpiresAt time.Time `json:"expires_at"`
	Origin    string    `json:"origin"`
	// QR は、登録の QR コードの升目(中身は [identity.PairQRText])。
	QR *pairQR `json:"qr"`
}

func (s *Server) handlePairCreate(w http.ResponseWriter, r *http.Request) {
	if s.origin == "" {
		writeError(w, http.StatusConflict, "public origin is not configured; pairing is disabled")
		return
	}
	code, exp, err := s.pairing.Create(r.Context())
	if err != nil {
		s.log.Error("create pairing code", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	qrc, err := encodePairQR(identity.PairQRText(s.origin, code))
	if err != nil {
		s.log.Error("encode pairing QR code", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.log.Info("pairing code created", "expires_at", exp)
	writeJSON(w, http.StatusCreated, pairCodeResponse{
		Code:      code,
		Display:   identity.FormatCode(code),
		ExpiresAt: exp,
		Origin:    s.origin,
		QR:        qrc,
	})
}

// handlePairComplete は、ログインした APK が登録を終えたときに呼ぶ(§19.5 の 5)。
// 登録コードはサーバーへ送らない決まりなので、本文は受け付けない(空でなければ 400)。
func (s *Server) handlePairComplete(w http.ResponseWriter, r *http.Request) {
	if s.origin == "" {
		writeError(w, http.StatusConflict, "public origin is not configured; pairing is disabled")
		return
	}
	if n, _ := io.ReadFull(http.MaxBytesReader(w, r.Body, 1), make([]byte, 1)); n != 0 {
		writeError(w, http.StatusBadRequest, "request body must be empty")
		return
	}
	err := s.pairing.Complete(r.Context())
	switch {
	case err == nil:
		s.log.Info("pairing completed")
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, identity.ErrNoActiveCode):
		writeError(w, http.StatusConflict, err.Error())
	default:
		s.log.Error("complete pairing", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

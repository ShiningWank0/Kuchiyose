// kuchiyose のサーバー。設定は環境変数で渡す(internal/config を参照)。
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	// 時刻帯の表を埋め込む。distroless のイメージには /usr/share/zoneinfo が無いので、
	// これが無いと環境変数 TZ を付けても時刻帯が読めず、引き直しの時刻(§7)が UTC になる。
	_ "time/tzdata"

	"kuchiyose/internal/auth"
	"kuchiyose/internal/books"
	"kuchiyose/internal/config"
	"kuchiyose/internal/covers"
	"kuchiyose/internal/db"
	"kuchiyose/internal/identity"
	"kuchiyose/internal/refresh"
	"kuchiyose/internal/server"
	"kuchiyose/internal/sources"
)

// version は、アプリの版。コンテナのビルドで -ldflags "-X main.version=..." で入れる。
var version = "dev"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	slog.SetDefault(log)
	if err := run(log); err != nil {
		log.Error("exit", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	// 作るファイル(データベース・鍵・表紙)は、どれも持ち主だけが読み書きできるようにする。
	syscall.Umask(0o077)

	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	key, created, err := identity.LoadOrCreateKey(cfg.DataDir)
	if err != nil {
		return err
	}
	if created {
		log.Info("created server identity key", "file", identity.KeyFileName)
	}
	if identity.LegacyKeyExists(cfg.DataDir) {
		log.Info("ignoring the old Ed25519 identity key; it is no longer used", "file", identity.LegacyKeyFileName)
	}

	database, err := db.Open(ctx, filepath.Join(cfg.DataDir, db.FileName))
	if err != nil {
		return err
	}
	defer database.Close()

	if cfg.PublicOrigin == "" {
		log.Warn(config.EnvPublicOrigin + " is not set; the identity endpoint returns 404 and APK pairing is disabled")
	}

	// 情報源の問い合わせは 1 つの Client にまとめる。情報源ごとの間隔(§5.2)は Client が守るので、
	// 画面と毎日の引き直しで別々に作ると、合わせて間隔より速く問い合わせてしまう。
	// 情報源に名乗るのは、個人を特定しないアプリの名前と版だけ(§5.3)。
	src := sources.New(sources.Options{UserAgent: "kuchiyose/" + version})

	// 毎日の引き直しと新刊探し(§7・§15)。時刻はサーバーの時刻帯(TZ)で読む。
	// 表紙の無い本には、情報源の表紙を取ってきて付ける(§5.2)。表紙はデータのフォルダーの covers/ に置く。
	// 表紙を取るのも 1 つにまとめる(取り始める間隔を、引き直しとスキャンした本の表紙で合わせて守る)。
	coverFetcher := covers.NewFetcher(covers.FetcherOptions{UserAgent: "kuchiyose/" + version})
	refresher := refresh.New(refresh.Options{
		Store:  books.New(database).WithCoverDir(cfg.DataDir),
		Source: src,
		Covers: coverFetcher,
		Logger: log,
	})

	srv := server.New(server.Options{
		DB:           database,
		Key:          key,
		PublicOrigin: cfg.PublicOrigin,
		Auth: auth.Config{
			TrustedProxies: cfg.TrustedProxies,
			UserHeader:     cfg.UserHeader,
			AllowedUser:    cfg.AllowedUser,
			Logger:         log,
		},
		Sources:   src,
		Refresher: refresher,
		Covers:    coverFetcher,
		Version:   version,
		DataDir:   cfg.DataDir,
		Logger:    log,
	})
	var bg sync.WaitGroup
	bg.Go(func() { refresher.Run(ctx) })
	// 抜けるとき(HTTP のサーバーが失敗で止まったときも)は ctx を止め、データベースを閉じる前に終わるのを待つ。
	defer func() {
		stop()
		bg.Wait()
	}()

	hs := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}

	log.Info("starting",
		"listen", cfg.Listen,
		"public_origin", cfg.PublicOrigin,
		"user_header", cfg.UserHeader,
		"fingerprint", srv.Fingerprint())

	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := hs.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

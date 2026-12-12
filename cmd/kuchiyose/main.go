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
	"syscall"
	"time"

	"kuchiyose/internal/auth"
	"kuchiyose/internal/config"
	"kuchiyose/internal/db"
	"kuchiyose/internal/identity"
	"kuchiyose/internal/server"
)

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

	database, err := db.Open(ctx, filepath.Join(cfg.DataDir, db.FileName))
	if err != nil {
		return err
	}
	defer database.Close()

	if cfg.PublicOrigin == "" {
		log.Warn(config.EnvPublicOrigin + " is not set; the identity endpoint returns 404 and APK pairing is disabled")
	}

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
		Logger: log,
	})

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

// Command meadowboard-owncloud runs the Meadowboard ownCloud app: it serves
// the app manifest and, once the app is installed and configured, lets
// people and agents attach files from ownCloud Infinite Scale to items. See
// README.md for the configuration.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/meadowboard/app-owncloud/internal/config"
	"github.com/meadowboard/app-owncloud/internal/manifest"
	"github.com/meadowboard/app-owncloud/locales"
)

// version is set at build time with -ldflags "-X main.version=…".
var version = "0.0.0-dev"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("exiting", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	cat, err := locales.Load()
	if err != nil {
		return err
	}
	m, err := manifest.New(cfg.BaseURL, version, cat.Locales())
	if err != nil {
		return err
	}
	mux, err := newHandler(m, cat)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cfg.Install == nil {
		log.Info("serving only the manifest: set MEADOWBOARD_CLIENT_ID and the rest of the settings after installing the app")
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      40 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("listening", "addr", cfg.Addr, "version", version, "installed", cfg.Install != nil)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

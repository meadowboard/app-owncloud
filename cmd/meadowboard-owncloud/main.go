// Command meadowboard-owncloud runs the Meadowboard ownCloud app: it serves
// the app manifest and, once the app is installed and configured, lets
// people and agents attach files from ownCloud Infinite Scale to items. See
// README.md for the configuration.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/meadowboard/sdk-go/apptools"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/webhooks"

	"github.com/meadowboard/app-owncloud/internal/config"
	"github.com/meadowboard/app-owncloud/internal/connect"
	"github.com/meadowboard/app-owncloud/internal/manifest"
	"github.com/meadowboard/app-owncloud/internal/store"
	"github.com/meadowboard/app-owncloud/internal/tools"
	"github.com/meadowboard/app-owncloud/internal/web"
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
	} else {
		closeStore, err := setUp(ctx, cfg, cat, mux, log)
		if err != nil {
			return err
		}
		defer closeStore()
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

// setUp adds what needs the app to be installed.
func setUp(ctx context.Context, cfg *config.Config, cat *locales.Catalog, mux *http.ServeMux, log *slog.Logger) (closeStore func(), err error) {
	in := cfg.Install
	userAgent := "meadowboard-owncloud/" + version + " " + meadowboard.DefaultUserAgent
	st, err := store.Open(ctx, in.DatabaseURL, in.SecretKey)
	if err != nil {
		return nil, err
	}
	conn, err := connect.New(connect.Options{
		BaseURL:              cfg.BaseURL,
		MeadowboardURL:       in.MeadowboardURL,
		ClientID:             in.ClientID,
		ClientSecret:         in.ClientSecret,
		OwnCloudURL:          in.OwnCloudURL,
		Issuer:               in.Issuer,
		OwnCloudClientID:     in.OwnCloudClientID,
		OwnCloudClientSecret: in.OwnCloudClientSecret,
		SecretKey:            in.SecretKey,
		Store:                st,
		Catalog:              cat,
		HTTP:                 &http.Client{Timeout: 20 * time.Second},
		Logger:               log,
		UserAgent:            userAgent,
	})
	if err != nil {
		st.Close()
		return nil, err
	}
	conn.Handle(mux)
	picker, err := web.New(web.Options{Workspace: in.MeadowboardURL, People: conn, Logger: log})
	if err != nil {
		st.Close()
		return nil, err
	}
	picker.Handle(mux)

	verifier, err := webhooks.NewVerifier(in.SigningSecret)
	if err != nil {
		st.Close()
		return nil, fmt.Errorf("MEADOWBOARD_SIGNING_SECRET: %w", err)
	}
	// Agents read the answers, so they are in English like the tools.
	const locale = "en"
	mux.Handle(manifest.ToolsPath, &apptools.Handler{
		Verifier:      verifier,
		BaseURL:       in.MeadowboardURL + "/v1",
		Options:       []meadowboard.Option{meadowboard.WithUserAgent(userAgent)},
		Tools:         (&tools.Tools{People: conn, Catalog: cat, Locale: locale}).All(),
		FailedMessage: cat.Format(locale, "tools.error.failed", nil),
		Logger:        log,
	})
	return st.Close, nil
}

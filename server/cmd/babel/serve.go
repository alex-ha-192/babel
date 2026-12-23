package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"babel/internal/api"
)

// newHTTPServer sets the limits from S-25. Request and response deadlines are
// set per request, by api.Protect and the handlers that move files.
func newHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		// Go adds 4 KiB of slack, so this allows 16 KiB of headers.
		MaxHeaderBytes: 12 << 10,
		HTTP2:          &http.HTTP2Config{MaxConcurrentStreams: 32},
		TLSConfig:      &tls.Config{MinVersion: tls.VersionTLS12},
		ErrorLog:       slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug),
	}
}

func serve(ctx context.Context, cfg config) error {
	db, a, err := openAuth(ctx, cfg)
	if err != nil {
		return err
	}
	defer db.Close()

	if cfg.dev {
		cfg.cert, cfg.key, err = devCertificate(cfg.data)
		if err != nil {
			return fmt.Errorf("development certificate: %w", err)
		}
		slog.Info("development mode", "authority", cfg.data+"/dev-ca.pem")
	}
	code, err := a.SetupCode(ctx)
	if err != nil {
		return err
	}
	if code != "" {
		// The one secret that is meant to be in the log (S-5).
		fmt.Fprintf(os.Stderr, "\n  First run. Open Babel in a browser and enter this setup code: %s\n\n", code)
	}

	mux := http.NewServeMux()
	mux.Handle("/api/", api.New(db, a).Handler())
	srv := newHTTPServer(api.Protect(mux))
	ln, err := net.Listen("tcp", cfg.listen)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() {
		if cfg.cert != "" {
			done <- srv.ServeTLS(limit(ln, maxConns), cfg.cert, cfg.key)
		} else {
			done <- srv.Serve(limit(ln, maxConns))
		}
	}()
	slog.Info("listening", "address", ln.Addr().String(), "tls", cfg.cert != "")
	select {
	case err = <-done:
	case <-ctx.Done():
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err = srv.Shutdown(stop)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

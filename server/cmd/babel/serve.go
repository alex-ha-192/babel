package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"babel/internal/api"
	"babel/internal/details"
	"babel/internal/library"
	"babel/internal/meta"
	"babel/internal/plain"
	"babel/internal/reading"
	"babel/internal/store"
	"babel/internal/web"
)

// newHTTPServer sets the limits from S-25. Request and response deadlines are
// set per request, by api.Protect and the handlers that move files.
func newHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		// Short, so idle connections can't hold the limit for long.
		IdleTimeout: 20 * time.Second,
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

	lib, err := library.Open(db, cfg.books, cfg.data, nil)
	if err != nil {
		return fmt.Errorf("library: %w", err)
	}
	defer lib.Close()
	if cfg.dev {
		if err := devBooks(cfg.books); err != nil {
			return fmt.Errorf("development books: %w", err)
		}
	}
	var client *meta.Client
	if cfg.metadata {
		client = meta.New(version, cfg.contact, cfg.googleKey)
	}
	find := details.New(lib, client)
	go find.Run(ctx)
	server := api.New(db, a, lib, find, freeSpace(cfg.data, cfg.books))
	go maintain(ctx, lib, server.Reading(), db, filepath.Join(cfg.data, "backups"))

	mux := http.NewServeMux()
	mux.Handle("/api/", server.Handler())
	mux.Handle("/opds", server.OPDS())
	mux.Handle("/opds/", server.OPDS())
	mux.Handle("/", web.Handler())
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
	slog.Info("listening", "version", version, "address", ln.Addr().String(), "tls", cfg.cert != "")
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

// maintain scans the books folder at start and every five minutes, empties old
// trash, forgets old sync records and backs the database up once a day.
func maintain(ctx context.Context, lib *library.Library, read *reading.Service, db *store.DB, backups string) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		if err := lib.Scan(ctx); err != nil && ctx.Err() == nil {
			slog.Error("scanning the books folder failed", "error", plain.Cause(err))
		}
		if err := lib.PurgeTrash(); err != nil {
			slog.Error("emptying the trash failed", "error", plain.Cause(err))
		}
		if err := db.Backup(ctx, backups, time.Now()); err != nil && ctx.Err() == nil {
			slog.Error("backing up the database failed", "error", plain.Cause(err))
		}
		if err := read.Purge(ctx); err != nil && ctx.Err() == nil {
			slog.Error("forgetting old records failed", "error", plain.Cause(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// freeSpace reports the smallest free space among the folders.
func freeSpace(dirs ...string) func() (uint64, error) {
	return func() (uint64, error) {
		least := uint64(math.MaxUint64)
		for _, d := range dirs {
			var st syscall.Statfs_t
			if err := syscall.Statfs(d, &st); err != nil {
				return 0, err
			}
			least = min(least, st.Bavail*uint64(st.Bsize))
		}
		return least, nil
	}
}

// Command babel is the library server.
//
//	babel serve [--dev]     run the server
//	babel healthcheck       ask a running server whether it is up
//	babel reset-password    read a new owner password from standard input
package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"babel/internal/auth"
	"babel/internal/store"
)

// version is set by the release build.
var version = "dev"

func main() {
	syscall.Umask(0o077)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "babel:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	cmd := ""
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet("babel "+cmd, flag.ContinueOnError)
	dev := false
	if cmd == "serve" {
		flags.BoolVar(&dev, "dev", false, "HTTPS on loopback with a throwaway certificate authority")
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig(os.Getenv, dev)
	if err != nil {
		return err
	}
	switch cmd {
	case "serve":
		return serve(ctx, cfg)
	case "healthcheck":
		return healthcheck(ctx, cfg)
	case "reset-password":
		return resetPassword(ctx, cfg)
	}
	return errors.New("usage: babel serve [--dev] | healthcheck | reset-password")
}

type config struct {
	listen, data, books, cert, key string
	dev                            bool
	metadata                       bool
	contact, googleKey             string
}

func loadConfig(env func(string) string, dev bool) (config, error) {
	get := func(key, def string) string {
		if v := env(key); v != "" {
			return v
		}
		return def
	}
	data, books := "/data", "/books"
	if dev {
		data, books = "dev-data", "dev-data/books"
	}
	c := config{
		listen: get("BABEL_LISTEN", "127.0.0.1:8080"),
		data:   get("BABEL_DATA", data),
		books:  get("BABEL_BOOKS", books),
		cert:   env("BABEL_TLS_CERT"),
		key:    env("BABEL_TLS_KEY"),
		dev:    dev,

		metadata:  env("BABEL_METADATA") != "off",
		contact:   env("BABEL_CONTACT"),
		googleKey: env("BABEL_GOOGLE_BOOKS_KEY"),
	}
	if (c.cert == "") != (c.key == "") {
		return c, errors.New("set both BABEL_TLS_CERT and BABEL_TLS_KEY, or neither")
	}
	loopback, err := isLoopback(c.listen)
	if err != nil {
		return c, fmt.Errorf("BABEL_LISTEN: %w", err)
	}
	// S-1: plain HTTP never leaves this machine, and there is no switch for it.
	if !loopback && c.cert == "" {
		return c, errors.New("refusing to listen on " + c.listen + " without BABEL_TLS_CERT and BABEL_TLS_KEY")
	}
	if dev && !loopback {
		return c, errors.New("--dev only listens on loopback")
	}
	return c, nil
}

// isLoopback accepts only literal loopback addresses, not names.
func isLoopback(listen string) (bool, error) {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false, err
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback(), nil
}

func openAuth(ctx context.Context, cfg config) (*store.DB, *auth.Service, error) {
	db, err := store.Open(ctx, cfg.data)
	if err != nil {
		return nil, nil, fmt.Errorf("database: %w", err)
	}
	a, err := auth.New(ctx, db, nil)
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	return db, a, nil
}

func resetPassword(ctx context.Context, cfg config) error {
	db, a, err := openAuth(ctx, cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	fmt.Fprintln(os.Stderr, "New password (12 characters or more), then Enter. It will show as you type:")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return errors.New("no password given")
	}
	err = a.ResetPassword(ctx, strings.TrimRight(line, "\r\n"))
	switch {
	case errors.Is(err, auth.ErrInvalid):
		return errors.New("the password must be 12 to 256 characters")
	case errors.Is(err, auth.ErrNotFound):
		return errors.New("there is no account yet")
	case err != nil:
		return err
	}
	fmt.Fprintln(os.Stderr, "Password changed. All web sessions have ended.")
	return nil
}

func healthcheck(ctx context.Context, cfg config) error {
	_, port, err := net.SplitHostPort(cfg.listen)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 5 * time.Second}
	url := "http://" + cfg.listen + "/api/v1/healthz"
	cert := cfg.cert
	if cfg.dev {
		cert = cfg.data + "/dev-cert.pem"
	}
	if cert != "" {
		// Verify against the server's own certificate, under its own name.
		raw, err := os.ReadFile(cert)
		if err != nil {
			return err
		}
		block, _ := pem.Decode(raw)
		if block == nil {
			return errors.New("certificate file holds no PEM")
		}
		leaf, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return err
		}
		pool := x509.NewCertPool()
		pool.AddCert(leaf)
		name := ""
		if len(leaf.DNSNames) > 0 {
			name = leaf.DNSNames[0]
		}
		client.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: name, MinVersion: tls.VersionTLS12}}
		host, _, _ := net.SplitHostPort(cfg.listen)
		if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
			host = "127.0.0.1"
		}
		url = "https://" + net.JoinHostPort(host, port) + "/api/v1/healthz"
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("server answered %d", res.StatusCode)
	}
	slog.Debug("healthy")
	return nil
}

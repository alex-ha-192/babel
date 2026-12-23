package main

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"babel/internal/api"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

// TestPlainHTTPStaysOnLoopback covers S-1.
func TestPlainHTTPStaysOnLoopback(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:8080", ":8080", "[::]:8080", "192.168.1.2:8080", "localhost:8080", "100.64.0.1:80", "nonsense"} {
		if _, err := loadConfig(env(map[string]string{"BABEL_LISTEN": addr}), false); err == nil {
			t.Error("accepted plain HTTP on", addr)
		}
	}
	for _, addr := range []string{"127.0.0.1:8080", "[::1]:8080", ""} {
		if _, err := loadConfig(env(map[string]string{"BABEL_LISTEN": addr}), false); err != nil {
			t.Error(addr, err)
		}
	}
	tlsEnv := map[string]string{"BABEL_LISTEN": "0.0.0.0:8443", "BABEL_TLS_CERT": "c", "BABEL_TLS_KEY": "k"}
	if _, err := loadConfig(env(tlsEnv), false); err != nil {
		t.Error(err)
	}
	if _, err := loadConfig(env(tlsEnv), true); err == nil {
		t.Error("--dev listened beyond loopback")
	}
	if _, err := loadConfig(env(map[string]string{"BABEL_TLS_CERT": "c"}), false); err == nil {
		t.Error("certificate without key accepted")
	}
	if err := run(context.Background(), []string{"serve", "--insecure"}); err == nil {
		t.Error("unknown flag accepted")
	}
}

func start(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := newHTTPServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().String()
}

// TestHeaderLimits covers the header half of S-25.
func TestHeaderLimits(t *testing.T) {
	addr := start(t)
	req, _ := http.NewRequest("GET", "http://"+addr, nil)
	req.Header.Set("X-Big", strings.Repeat("a", 17<<10))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
		t.Error("oversized headers got", res.StatusCode)
	}

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\n")
	began := time.Now()
	conn.SetReadDeadline(began.Add(15 * time.Second))
	_, err = io.ReadAll(bufio.NewReader(conn))
	if err != nil || time.Since(began) > 8*time.Second {
		t.Error("slow headers were not cut off after 5 s:", err, time.Since(began))
	}
}

// TestSlowBody covers the body half of S-25, with the real handler chain.
func TestSlowBody(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	read := make(chan error, 1)
	srv := newHTTPServer(api.Protect(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		read <- err
	})))
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 100\r\n\r\nabc")
	select {
	case err := <-read:
		if err == nil {
			t.Error("a body that never finished was accepted")
		}
	case <-time.After(20 * time.Second):
		t.Error("a slow body was not cut off after 15 s")
	}
}

func TestConnectionLimit(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := limit(ln, 1)
	accepted := make(chan net.Conn, 2)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				close(accepted)
				return
			}
			accepted <- c
		}
	}()
	for range 2 {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
	}
	first := <-accepted
	select {
	case <-accepted:
		t.Fatal("second connection accepted over the limit")
	case <-time.After(200 * time.Millisecond):
	}
	first.Close()
	select {
	case c := <-accepted:
		c.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("slot was not freed")
	}
	l.Close()
}

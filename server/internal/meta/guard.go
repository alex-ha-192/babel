// Package meta looks up book details and covers. Every outgoing request goes
// through the guard in this file (S-18).
package meta

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	maxResponse  = 20 << 20
	maxRedirects = 3
	timeout      = 10 * time.Second
)

var errBlocked = errors.New("address or host not allowed")

// Ranges that must never be reached, beyond what netip already classifies.
var blocked = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // carrier NAT, and Tailscale
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("64:ff9b::/96"), // NAT64 can reach private IPv4
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001::/32"), // Teredo
	netip.MustParsePrefix("2002::/16"), // 6to4
}

// publicAddress reports whether ip is an ordinary address on the internet.
func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
		return false
	}
	for _, p := range blocked {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// guard fetches from a fixed list of hosts and nowhere else.
type guard struct {
	client    *http.Client
	google    bool
	userAgent string

	mu   sync.Mutex
	last time.Time
	gap  time.Duration
}

func (g *guard) allowed(u *url.URL) error {
	host := strings.ToLower(u.Hostname())
	ok := host == "openlibrary.org" || host == "covers.openlibrary.org" || host == "archive.org" ||
		strings.HasSuffix(host, ".archive.org") ||
		(g.google && (host == "www.googleapis.com" || host == "books.google.com"))
	if u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") || !ok {
		return errBlocked
	}
	return nil
}

// checkDial runs on the address actually being connected to, after name
// lookup, so a name can't be re-pointed between check and use.
func checkDial(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || !publicAddress(ap.Addr()) {
		return errBlocked
	}
	return nil
}

func newGuard(userAgent string, google bool) *guard {
	g := &guard{google: google, userAgent: userAgent, gap: time.Second}
	dialer := &net.Dialer{Timeout: timeout, Control: checkDial}
	g.client = &http.Client{
		Timeout: timeout,
		// No proxy: a proxy would connect for us, past the address check.
		Transport: &http.Transport{
			Proxy: nil, DialContext: dialer.DialContext, ForceAttemptHTTP2: true,
			TLSHandshakeTimeout: timeout, MaxResponseHeaderBytes: 64 << 10, IdleConnTimeout: time.Minute,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return errors.New("too many redirects")
			}
			return g.allowed(req.URL)
		},
	}
	return g
}

// wait keeps to one request a second.
func (g *guard) wait(ctx context.Context) error {
	g.mu.Lock()
	at := g.last.Add(g.gap)
	if now := time.Now(); at.Before(now) {
		at = now
	}
	g.last = at
	g.mu.Unlock()
	select {
	case <-time.After(time.Until(at)):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *guard) get(ctx context.Context, raw string) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errBlocked
	}
	if err := g.allowed(u); err != nil {
		return nil, err
	}
	if err := g.wait(ctx); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", g.userAgent)
	res, err := g.client.Do(req)
	if err != nil {
		// The URL in the error holds a title; keep only the cause.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxResponse {
		return nil, errors.New("response too large")
	}
	return b, nil
}

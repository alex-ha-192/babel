package meta

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

// TestBlockedAddresses covers the address half of S-18.
func TestBlockedAddresses(t *testing.T) {
	for _, a := range []string{"127.0.0.1", "169.254.169.254", "100.100.100.100", "fd7a:115c:a1e0::1", "10.1.2.3", "172.16.0.1",
		"192.168.1.1", "0.0.0.0", "224.0.0.1", "255.255.255.255", "::1", "::", "fe80::1", "ff02::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "64:ff9b::a00:1", "2002:a00:1::"} {
		if publicAddress(netip.MustParseAddr(a)) {
			t.Error("allowed", a)
		}
		if checkDial("tcp", net.JoinHostPort(a, "443"), nil) == nil {
			t.Error("dialled", a)
		}
	}
	for _, a := range []string{"93.184.216.34", "2606:2800:220:1:248:1893:25c8:1946"} {
		if !publicAddress(netip.MustParseAddr(a)) {
			t.Error("refused", a)
		}
	}
}

func TestHosts(t *testing.T) {
	g := newGuard("x", false)
	for _, raw := range []string{"http://openlibrary.org/", "https://evil.example/", "https://openlibrary.org.evil.example/",
		"https://openlibrary.org:8443/", "https://user@openlibrary.org/", "https://127.0.0.1/", "https://notarchive.org/", "https://books.google.com/", "file:///etc/passwd"} {
		u, _ := url.Parse(raw)
		if g.allowed(u) == nil {
			t.Error("allowed", raw)
		}
	}
	for _, raw := range []string{"https://openlibrary.org/x", "https://covers.openlibrary.org/x", "https://ia800.us.archive.org/x"} {
		u, _ := url.Parse(raw)
		if g.allowed(u) != nil {
			t.Error("refused", raw)
		}
	}
}

// The real client must not reach a server on this machine even if the host
// name is allowed and resolves here.
func TestRebindingIsRefused(t *testing.T) {
	g := newGuard("x", false)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("reached") }))
	defer srv.Close()
	transport := g.client.Transport.(*http.Transport)
	dial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dial(ctx, network, srv.Listener.Addr().String())
	}
	if _, err := g.get(context.Background(), "https://openlibrary.org/x"); err == nil {
		t.Error("no error")
	}
}

type fake func(*http.Request) (int, string, string)

func (f fake) RoundTrip(r *http.Request) (*http.Response, error) {
	status, body, location := f(r)
	h := http.Header{}
	if location != "" {
		h.Set("Location", location)
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func fakeClient(f fake) *Client {
	c := New("test", "", "")
	c.g.gap = 0
	c.g.client.Transport = f
	return c
}

func TestRedirects(t *testing.T) {
	for _, to := range []string{"https://127.0.0.1/", "http://openlibrary.org/", "https://169.254.169.254/latest", "https://[fd7a:115c:a1e0::1]/"} {
		c := fakeClient(func(r *http.Request) (int, string, string) {
			if r.URL.Host != "openlibrary.org" || r.URL.Scheme != "https" {
				t.Error("followed to", r.URL)
			}
			return 302, "", to
		})
		if _, err := c.g.get(context.Background(), "https://openlibrary.org/"); err == nil {
			t.Error("followed", to)
		}
	}
	hops := 0
	c := fakeClient(func(*http.Request) (int, string, string) { hops++; return 302, "", "https://openlibrary.org/again" })
	c.g.get(context.Background(), "https://openlibrary.org/")
	if hops != 4 {
		t.Error("requests made:", hops)
	}
}

func TestFind(t *testing.T) {
	const docs = `{"docs":[
		{"key":"/works/OL1W","title":"Emma","author_name":["Someone Else"],"cover_i":1},
		{"key":"/works/OL2W","title":"Emma","author_name":["Jane Austen"],"first_publish_year":1815,"cover_i":2}]}`
	c := fakeClient(func(r *http.Request) (int, string, string) {
		if r.Header.Get("User-Agent") != "Babel/test" {
			t.Error(r.Header.Get("User-Agent"))
		}
		if strings.HasSuffix(r.URL.Path, "OL2W.json") {
			return 200, `{"description":{"value":"<p>A <b>novel</b>.</p>"}}`, ""
		}
		return 200, docs, ""
	})
	ctx := context.Background()
	r, err := c.Find(ctx, "Emma", []string{"Austen, Jane"}, "")
	if err != nil || r == nil || r.Year != 1815 {
		t.Fatal(r, err)
	}
	if d := c.Description(ctx, *r); d != "A novel." {
		t.Error(d)
	}
	for _, q := range [][2]string{{"Emma and Friends", "Jane Austen"}, {"Emma", "Charles Dickens"}, {"Emma", ""}} {
		authors := []string{q[1]}
		if q[1] == "" {
			authors = nil
		}
		if r, _ := c.Find(ctx, q[0], authors, ""); r != nil {
			t.Error("accepted", q)
		}
	}
}

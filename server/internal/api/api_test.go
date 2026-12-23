package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"babel/internal/auth"
	"babel/internal/contract"
	"babel/internal/details"
	"babel/internal/library"
	"babel/internal/store"
)

type fixture struct {
	t     *testing.T
	srv   *Server
	h     http.Handler
	spec  *contract.Spec
	clock time.Time
	code  string

	lib         *library.Library
	find        *details.Finder
	books, data string
	free        uint64
}

const (
	testUser = "owner"
	testPass = "correct horse battery"
)

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f := &fixture{t: t, clock: time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC)}
	a, err := auth.New(ctx, db, func() time.Time { return f.clock })
	if err != nil {
		t.Fatal(err)
	}
	if f.code, err = a.SetupCode(ctx); err != nil {
		t.Fatal(err)
	}
	f.books, f.data = t.TempDir(), t.TempDir()
	lib, err := library.Open(db, f.books, f.data, func() time.Time { return f.clock })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lib.Close)
	f.lib, f.free = lib, 100<<30
	f.find = details.New(lib, nil)
	f.srv = New(db, a, lib, f.find, func() (uint64, error) { return f.free, nil })
	f.h = Protect(f.srv.Handler())
	if f.spec, err = contract.Load("../../../docs/plan/openapi.yaml"); err != nil {
		t.Fatal(err)
	}
	return f
}

type call struct {
	method, path, body, cookie, token, addr string
	headers                                 map[string]string
}

type reply struct {
	status int
	header http.Header
	body   map[string]any
	cookie string
}

func (r reply) code() string {
	e, _ := r.body["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

// do sends a request and checks a JSON answer against the contract.
func (f *fixture) do(c call) reply {
	f.t.Helper()
	req := httptest.NewRequest(c.method, "https://babel.test"+prefix+c.path, strings.NewReader(c.body))
	req.RemoteAddr = "100.64.0.2:5000"
	if c.addr != "" {
		req.RemoteAddr = c.addr
	}
	if c.cookie != "" {
		req.Header.Set("Cookie", cookieName+"="+c.cookie)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	res := w.Result()
	out := reply{status: res.StatusCode, header: res.Header}
	b, _ := io.ReadAll(res.Body)
	for _, ck := range res.Cookies() {
		if ck.Name == cookieName {
			out.cookie = ck.Value
		}
	}
	for k, v := range securityHeaders {
		if k != "Cache-Control" && res.Header.Get(k) != v {
			f.t.Errorf("%s %s: header %s is %q", c.method, c.path, k, res.Header.Get(k))
		}
	}
	var parsed any
	if strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		if err := json.Unmarshal(b, &out.body); err != nil {
			f.t.Fatal(err)
		}
		parsed = out.body
	}
	if op, ok := f.spec.Match(c.method, c.path); ok {
		if err := f.spec.CheckResponse(op, out.status, parsed); err != nil {
			f.t.Errorf("%s %s: %v (%s)", c.method, c.path, err, b)
		}
	}
	return out
}

func (f *fixture) setup() string {
	f.t.Helper()
	r := f.do(call{method: "POST", path: "/setup", body: fmt.Sprintf(`{"setup_code":%q,"username":%q,"password":%q}`, f.code, testUser, testPass)})
	if r.status != 201 || r.cookie == "" {
		f.t.Fatal("setup failed", r.status, r.body)
	}
	return r.cookie
}

func (f *fixture) connect(kind, secret string) (token, id string) {
	f.t.Helper()
	r := f.do(call{method: "POST", path: "/devices", body: fmt.Sprintf(
		`{"username":%q,"secret":%q,"kind":%q,"name":"Test %s","client_version":"1"}`, testUser, secret, kind, kind)})
	if r.status != 201 {
		f.t.Fatal("connect failed", r.status, r.body)
	}
	return r.body["token"].(string), r.body["device"].(map[string]any)["id"].(string)
}

func (f *fixture) login(addr, password string) reply {
	f.t.Helper()
	return f.do(call{method: "POST", path: "/session", addr: addr, body: fmt.Sprintf(`{"username":%q,"password":%q}`, testUser, password)})
}

// TestGrid calls every route with every kind of credential (S-7, K-3).
func TestGrid(t *testing.T) {
	f := newFixture(t)
	f.setup()
	// Written out from contract.md on purpose, not from the constants.
	want := map[string]string{
		"GET /healthz": "apk-", "GET /setup": "apk-", "POST /setup": "apk-",
		"POST /session": "apk-", "POST /devices": "apk-",
		"GET /session": "w", "DELETE /session": "w", "POST /session/reauth": "w",
		"POST /password": "w", "POST /device-codes": "w", "GET /devices": "w",
		"DELETE /devices/{id}": "w", "GET /audit": "w",
		"GET /devices/self": "pk", "DELETE /devices/self": "pk",
		"GET /settings": "wp", "PATCH /settings": "wp", "POST /opds-password": "wp",
		"GET /books": "wpk", "GET /books/{id}": "wpk", "GET /books/{id}/file": "wpk",
		"GET /books/{id}/cover/{variant}": "wpk", "POST /sync": "pk",
		"GET /export/{what}": "wp", "POST /books": "w", "PATCH /books/{id}": "w",
		"DELETE /books/{id}": "w", "PUT /books/{id}/cover": "w",
		"GET /books/{id}/matches": "w", "POST /books/{id}/match": "w",
		"GET /match-covers/{match_id}": "w",
	}
	registered := map[string]bool{}
	for _, rt := range f.srv.routes() {
		key := rt.method + " " + rt.path
		registered[key] = true
		w, ok := want[key]
		if !ok {
			t.Errorf("route %s is not in the grid", key)
			continue
		}
		anyone := strings.Contains(w, "-")
		if (rt.allow&anon != 0) != anyone {
			t.Errorf("%s: public mismatch", key)
		}
		for letter, c := range map[string]caller{"w": web, "p": phone, "k": kobo} {
			if (rt.allow&c != 0) != (strings.Contains(w, letter) || anyone) {
				t.Errorf("%s: %s mismatch", key, letter)
			}
		}
	}
	for _, rt := range f.srv.routes() {
		// Fresh credentials every time: some routes destroy them.
		session := f.login("", testPass).cookie
		phoneToken, _ := f.connect("phone", testPass)
		koboToken, _ := f.connect("kobo", testPass)
		path := strings.NewReplacer("{id}", auth.NewID(), "{variant}", "small", "{what}", "history", "{match_id}", "x").Replace(rt.path)
		for name, c := range map[string]struct {
			kind caller
			call call
		}{
			"none":  {anon, call{}},
			"web":   {web, call{cookie: session}},
			"phone": {phone, call{token: phoneToken}},
			"kobo":  {kobo, call{token: koboToken}},
		} {
			c.call.method, c.call.path = rt.method, path
			if rt.method != "GET" && rt.method != "DELETE" {
				c.call.body = "{"
			}
			r := f.do(c.call)
			refused := r.code() == "unauthorized" || r.code() == "forbidden"
			if allowed := rt.allow&c.kind != 0; allowed == refused {
				t.Errorf("%s %s as %s: status %d %s", rt.method, rt.path, name, r.status, r.code())
			}
		}
		// Stay under the device limit.
		list, _ := f.srv.auth.Devices(context.Background())
		for _, d := range list {
			f.srv.auth.RemoveDevice(context.Background(), "test", d.ID)
		}
	}
}

func TestSetupOnce(t *testing.T) {
	f := newFixture(t)
	if r := f.do(call{method: "GET", path: "/setup"}); r.body["needs_setup"] != true {
		t.Fatal("should need setup")
	}
	r := f.do(call{method: "POST", path: "/setup", body: `{"setup_code":"AAAAA-AAAAA","username":"owner","password":"correct horse battery"}`})
	if r.code() != "wrong_setup_code" {
		t.Fatal(r.status, r.code())
	}
	r = f.do(call{method: "POST", path: "/setup", body: fmt.Sprintf(`{"setup_code":%q,"username":"owner","password":"short"}`, f.code)})
	if r.status != 400 {
		t.Fatal("short password accepted")
	}
	f.setup()
	r = f.do(call{method: "POST", path: "/setup", body: fmt.Sprintf(`{"setup_code":%q,"username":"other","password":"correct horse battery"}`, f.code)})
	if r.code() != "already_set_up" {
		t.Fatal(r.status, r.code())
	}
}

func TestStoredSecrets(t *testing.T) {
	f := newFixture(t)
	session := f.setup()
	token, _ := f.connect("phone", testPass)
	var dump strings.Builder
	for _, q := range []string{
		"SELECT password FROM owner", "SELECT hex(hash) FROM sessions", "SELECT CAST(hash AS TEXT) FROM sessions",
		"SELECT CAST(token_hash AS TEXT) || name FROM devices", "SELECT event || address || device_name FROM audit",
	} {
		rows, err := f.srv.db.R.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var s string
			rows.Scan(&s)
			dump.WriteString(s + "\n")
		}
		rows.Close()
	}
	for _, secret := range []string{session, token, testPass, f.code} {
		if strings.Contains(dump.String(), secret) {
			t.Error("a secret is in the database or audit log")
		}
	}
	if !strings.HasPrefix(dump.String(), "$argon2id$v=19$m=65536,t=3,p=1$") {
		t.Error("password parameters changed")
	}
}

func TestSameAnswerForUnknownUser(t *testing.T) {
	f := newFixture(t)
	f.setup()
	a := f.do(call{method: "POST", path: "/session", addr: "100.64.0.3:1", body: `{"username":"owner","password":"wrong password!!"}`})
	b := f.do(call{method: "POST", path: "/session", addr: "100.64.0.4:1", body: `{"username":"nobody","password":"wrong password!!"}`})
	if a.status != 401 || b.status != 401 || fmt.Sprint(a.body) != fmt.Sprint(b.body) {
		t.Fatal(a, b)
	}
}

func TestLimiter(t *testing.T) {
	f := newFixture(t)
	f.setup()
	token, _ := f.connect("phone", testPass)
	const attacker = "100.64.0.66:1"
	for i := range 5 {
		if r := f.login(attacker, "wrong password!!"); r.status != 401 {
			t.Fatal(i, r.status)
		}
	}
	r := f.login(attacker, testPass)
	if r.status != 429 || r.header.Get("Retry-After") != "1" {
		t.Fatal(r.status, r.header.Get("Retry-After"))
	}
	f.clock = f.clock.Add(time.Second)
	if r := f.login(attacker, "wrong password!!"); r.status != 401 {
		t.Fatal(r.status)
	}
	if r := f.login(attacker, testPass); r.header.Get("Retry-After") != "2" {
		t.Fatal("delay did not double", r.header.Get("Retry-After"))
	}
	if r := f.do(call{method: "GET", path: "/devices/self", token: token, addr: attacker}); r.status != 200 {
		t.Fatal("a signed-in device was locked out", r.status)
	}
	if r := f.login("100.64.0.7:1", testPass); r.status != 201 {
		t.Fatal("another address was locked out", r.status)
	}
	// Global limit.
	for i := range 30 {
		f.login(fmt.Sprintf("100.64.1.%d:1", i), "wrong password!!")
	}
	if r := f.login("100.64.2.1:1", testPass); r.status != 429 {
		t.Fatal("no global limit", r.status)
	}
	f.clock = f.clock.Add(time.Minute)
	if r := f.login("100.64.2.1:1", testPass); r.status != 201 {
		t.Fatal(r.status)
	}
}

func TestParallelGuessesAreLimited(t *testing.T) {
	f := newFixture(t)
	f.setup()
	results := make(chan int)
	for range 20 {
		go func() { results <- f.login("100.64.0.9:1", "wrong password!!").status }()
	}
	checked := 0
	for range 20 {
		if <-results == 401 {
			checked++
		}
	}
	if checked > 5 {
		t.Fatalf("%d parallel guesses were checked", checked)
	}
}

func TestSessions(t *testing.T) {
	f := newFixture(t)
	first := f.setup()
	r := f.do(call{method: "POST", path: "/session", cookie: first, body: `{"username":"owner","password":"correct horse battery"}`})
	c := r.header.Get("Set-Cookie")
	for _, attr := range []string{cookieName + "=", "Path=/", "Secure", "HttpOnly", "SameSite=Strict"} {
		if !strings.Contains(c, attr) {
			t.Error("cookie lacks", attr)
		}
	}
	if strings.Contains(c, "Domain=") || r.cookie == first {
		t.Error("bad cookie")
	}
	if f.do(call{method: "GET", path: "/session", cookie: first}).status != 401 {
		t.Error("old session survived sign-in")
	}
	// A value chosen by someone else is never adopted.
	chosen := f.do(call{method: "POST", path: "/session", cookie: "chosen", body: `{"username":"owner","password":"correct horse battery"}`})
	if chosen.cookie == "chosen" || f.do(call{method: "GET", path: "/session", cookie: "chosen"}).status != 401 {
		t.Error("session fixation")
	}
	// Idle for 7 days.
	f.clock = f.clock.Add(7*24*time.Hour + time.Second)
	if f.do(call{method: "GET", path: "/session", cookie: r.cookie}).status != 401 {
		t.Error("idle session survived")
	}
	// 30 days even when used.
	s := f.login("", testPass).cookie
	for range 4 {
		f.clock = f.clock.Add(6 * 24 * time.Hour)
		if f.do(call{method: "GET", path: "/session", cookie: s}).status != 200 {
			t.Fatal("expired early")
		}
	}
	f.clock = f.clock.Add(6*24*time.Hour + time.Second)
	if f.do(call{method: "GET", path: "/session", cookie: s}).status != 401 {
		t.Error("session outlived 30 days")
	}
}

func TestReauthAndPassword(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	other := f.login("", testPass).cookie
	phoneToken, _ := f.connect("phone", testPass)
	f.clock = f.clock.Add(16 * time.Minute)
	for _, path := range []string{"/device-codes", "/password", "/opds-password"} {
		if r := f.do(call{method: "POST", path: path, cookie: s, body: `{"new_password":"a new long passphrase"}`}); r.code() != "reauth_required" {
			t.Error(path, r.status, r.code())
		}
	}
	if r := f.do(call{method: "POST", path: "/opds-password", token: phoneToken}); r.status != 201 {
		t.Error("phone could not make an OPDS password", r.status)
	}
	if r := f.do(call{method: "POST", path: "/session/reauth", cookie: s, body: `{"password":"correct horse battery"}`}); r.status != 200 {
		t.Fatal(r.status)
	}
	r := f.do(call{method: "POST", path: "/password", cookie: s, body: `{"new_password":"a new long passphrase","remove_devices":true}`})
	if r.status != 204 {
		t.Fatal(r.status, r.body)
	}
	if f.do(call{method: "GET", path: "/session", cookie: other}).status != 401 {
		t.Error("other session survived")
	}
	if f.do(call{method: "GET", path: "/session", cookie: s}).status != 200 {
		t.Error("own session ended")
	}
	if f.do(call{method: "GET", path: "/devices/self", token: phoneToken}).code() != "device_removed" {
		t.Error("device survived")
	}
}

func TestDevices(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	r := f.do(call{method: "POST", path: "/device-codes", cookie: s})
	code := r.body["code"].(string)
	token, id := f.connect("kobo", strings.ToLower(strings.ReplaceAll(code, "-", "")))
	again := f.do(call{method: "POST", path: "/devices", body: fmt.Sprintf(`{"username":"owner","secret":%q,"kind":"kobo","name":"x","client_version":"1"}`, code)})
	if again.status != 401 {
		t.Error("code used twice")
	}
	code = f.do(call{method: "POST", path: "/device-codes", cookie: s}).body["code"].(string)
	f.clock = f.clock.Add(10*time.Minute + time.Second)
	late := f.do(call{method: "POST", path: "/devices", body: fmt.Sprintf(`{"username":"owner","secret":%q,"kind":"kobo","name":"x","client_version":"1"}`, code)})
	if late.status != 401 {
		t.Error("expired code accepted")
	}

	ctx, done := f.srv.auth.Watch(context.Background(), id)
	defer done()
	if ctx.Err() != nil {
		t.Fatal("watch ended early")
	}
	if f.do(call{method: "DELETE", path: "/devices/" + id, cookie: s}).status != 204 {
		t.Fatal("remove failed")
	}
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Error("open request not ended")
	}
	if f.do(call{method: "GET", path: "/devices/self", token: token}).code() != "device_removed" {
		t.Error("token still works")
	}
	if f.do(call{method: "GET", path: "/devices/self", token: "bbl_" + strings.Repeat("A", 43)}).code() != "invalid_token" {
		t.Error("unknown token")
	}
	idle, _ := f.connect("phone", testPass)
	f.clock = f.clock.Add(181 * 24 * time.Hour)
	if f.do(call{method: "GET", path: "/devices/self", token: idle}).code() != "device_removed" {
		t.Error("idle device still works")
	}
}

func TestCrossOrigin(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	for _, h := range []map[string]string{{"Sec-Fetch-Site": "cross-site"}, {"Sec-Fetch-Site": "same-site"}, {"Origin": "https://evil.example"}, {"Origin": "null"}} {
		r := f.do(call{method: "POST", path: "/device-codes", cookie: s, headers: h})
		if r.code() != "cross_origin" {
			t.Error(h, r.status)
		}
	}
	for _, h := range []map[string]string{{"Sec-Fetch-Site": "same-origin"}, {"Origin": "https://babel.test"}} {
		if r := f.do(call{method: "POST", path: "/device-codes", cookie: s, headers: h}); r.status != 201 {
			t.Error(h, r.status)
		}
	}
}

func TestStrictBodies(t *testing.T) {
	f := newFixture(t)
	f.setup()
	for _, body := range []string{
		``, `null`, `[]`, `"x"`, `{`, `{"username":"owner","password":"x","extra":1}`,
		`{"Username":"owner","password":"x"}`, `{"username":"owner","username":"owner","password":"x"}`,
		`{"username":"owner","password":"x"}{}`, `{"username":1,"password":"x"}`, "{\"username\":\"\xff\",\"password\":\"x\"}",
	} {
		if r := f.do(call{method: "POST", path: "/session", body: body}); r.status != 400 {
			t.Errorf("%q: %d", body, r.status)
		}
	}
	big := `{"username":"` + strings.Repeat("a", maxPublicJSON) + `"}`
	if r := f.do(call{method: "POST", path: "/session", body: big}); r.status != 413 {
		t.Error(r.status)
	}
}

func TestClientAddress(t *testing.T) {
	for _, c := range []struct{ remote, xff, want string }{
		{"127.0.0.1:1", "100.64.0.5", "100.64.0.5"},
		{"[::1]:1", "1.2.3.4, 100.64.0.5", "100.64.0.5"},
		{"127.0.0.1:1", "rubbish", "127.0.0.1"},
		{"127.0.0.1:1", "", "127.0.0.1"},
		{"100.64.0.9:1", "10.0.0.1", "100.64.0.9"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := ClientAddress(r); got != c.want {
			t.Error(c, got)
		}
	}
}

func TestUnknownRoutesAndTailscaleHeaders(t *testing.T) {
	f := newFixture(t)
	f.setup()
	for _, c := range []call{{method: "GET", path: "/nope"}, {method: "PUT", path: "/session"}} {
		if r := f.do(c); r.status != 404 {
			t.Error(c.path, r.status)
		}
	}
	r := f.do(call{method: "GET", path: "/devices", headers: map[string]string{"Tailscale-User-Login": "alex@example.com"}})
	if r.status != 401 {
		t.Error("identity header counted as sign-in")
	}
}

// TestParallelSignIns covers S-2: many at once never run more than two hashes.
func TestParallelSignIns(t *testing.T) {
	f := newFixture(t)
	f.setup()
	runtime.GC()
	var peak atomic.Uint64
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		var m runtime.MemStats
		for {
			runtime.ReadMemStats(&m)
			peak.Store(max(peak.Load(), m.HeapAlloc))
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	results := make(chan int)
	for i := range 20 {
		go func() { results <- f.login(fmt.Sprintf("100.64.3.%d:1", i), testPass).status }()
	}
	for range 20 {
		if s := <-results; s != 201 && s != 503 {
			t.Error(s)
		}
	}
	close(stop)
	<-done
	// Two 64 MiB hashes plus what the collector has not yet taken back.
	if peak.Load() > 420<<20 {
		t.Errorf("heap reached %d MiB", peak.Load()>>20)
	}
}

// TestSignInTiming covers the timing half of S-3.
func TestSignInTiming(t *testing.T) {
	f := newFixture(t)
	f.setup()
	var known, unknown []time.Duration
	for i := range 21 {
		for user, into := range map[string]*[]time.Duration{testUser: &known, "nobody": &unknown} {
			// Steps of a minute keep the limiter out of the way.
			f.clock = f.clock.Add(time.Minute)
			start := time.Now()
			r := f.do(call{method: "POST", path: "/session", addr: fmt.Sprintf("100.64.4.%d:1", i),
				body: fmt.Sprintf(`{"username":%q,"password":"wrong password!!"}`, user)})
			*into = append(*into, time.Since(start))
			if r.status != 401 {
				t.Fatal(r.status)
			}
		}
	}
	slices.Sort(known)
	slices.Sort(unknown)
	a, b := known[len(known)/2], unknown[len(unknown)/2]
	if ratio := float64(a) / float64(b); ratio < 0.8 || ratio > 1.25 {
		t.Error("medians differ:", a, b)
	}
}

func TestFailuresDoNotHideEvents(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	f.connect("phone", testPass)
	ctx := context.Background()
	for range 600 {
		f.srv.auth.Audit(ctx, "sign_in_failed", "100.64.0.66", "")
	}
	entries := f.do(call{method: "GET", path: "/audit", cookie: s}).body["entries"].([]any)
	var found bool
	failures := 0
	for _, e := range entries {
		switch e.(map[string]any)["event"] {
		case "device_added":
			found = true
		case "sign_in_failed":
			failures++
		}
	}
	if !found || failures != 50 {
		t.Error("device_added visible:", found, "failures shown:", failures)
	}
}

func TestClientVersionIsPlain(t *testing.T) {
	f := newFixture(t)
	f.setup()
	for _, v := range []string{"\u202e1", "a\nb"} {
		r := f.do(call{method: "POST", path: "/devices", body: `{"username":"owner","secret":"correct horse battery","kind":"kobo","name":"k","client_version":"` + v + `"}`})
		if r.status != 400 {
			t.Error(v, r.status)
		}
	}
}

// One machine holding slow requests open can't use up the server.
func TestPublicRequestsPerAddress(t *testing.T) {
	f := newFixture(t)
	var release []func()
	for range maxPublicPerAddress {
		done, ok := f.srv.enterPublic("100.64.0.50")
		if !ok {
			t.Fatal("refused early")
		}
		release = append(release, done)
	}
	ping := func(addr string) int {
		return f.do(call{method: "POST", path: "/setup", addr: addr + ":1", body: "{}"}).status
	}
	if ping("100.64.0.50") != 503 {
		t.Error("over the cap")
	}
	if ping("100.64.0.51") != 400 {
		t.Error("another address was refused")
	}
	for _, done := range release {
		done()
	}
	if ping("100.64.0.50") != 400 || len(f.srv.public) != 0 {
		t.Error("slots not freed")
	}
}

// A request that is refused gives up its connection at once, not after the
// body deadline.
func TestRefusedSlowRequestIsDropped(t *testing.T) {
	f := newFixture(t)
	srv := httptest.NewServer(f.h)
	defer srv.Close()
	for _, path := range []string{"/api/v1/sync", "/api/v1/nope", "/api/v1/books"} {
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(conn, "POST "+path+" HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\nabc")
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.ReadAll(conn); err != nil {
			t.Error(path, "still open after 5 s:", err)
		}
		conn.Close()
	}
}

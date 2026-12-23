package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

var opCount int

func id() string {
	opCount++
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", opCount)
}

func (f *fixture) sync(token string, cursor any, ops ...map[string]any) reply {
	f.t.Helper()
	if ops == nil {
		ops = []map[string]any{}
	}
	body, _ := json.Marshal(map[string]any{"cursor": cursor, "client_now": stamp(f.clock), "ops": ops})
	return f.do(call{method: "POST", path: "/sync", token: token, body: string(body)})
}

func items(r reply, name string) []map[string]any {
	var out []map[string]any
	list, _ := r.body[name].([]any)
	for _, v := range list {
		out = append(out, v.(map[string]any))
	}
	return out
}

func outcomes(r reply) string {
	var out []string
	for _, x := range items(r, "results") {
		s := x["outcome"].(string)
		if reason, ok := x["reason"].(string); ok {
			s = reason
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func op(kind, book string, at time.Time, more map[string]any) map[string]any {
	out := map[string]any{"op_id": id(), "type": kind, "book_id": book, "at": stamp(at)}
	for k, v := range more {
		out[k] = v
	}
	return out
}

// A case from testdata/xpointer: the word "deep" inside nested inline tags.
func koboPlace(sha string) map[string]any {
	return map[string]any{"file_sha256": sha, "spine_index": 0, "total_progression": 0.5,
		"xpointer":     "/body/DocFragment[1]/body/p[1]/em/strong/a/span/text().0",
		"xpointer_end": "/body/DocFragment[1]/body/p[1]/em/strong/a/span/text().4",
		"text":         map[string]any{"before": "Nested inline\nPlain emphasis strong linked ", "exact": "deep", "after": " text tail"}}
}

func TestSync(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	data, err := os.ReadFile("../../../testdata/xpointer/books/inline.epub")
	if err != nil {
		t.Fatal(err)
	}
	added := f.upload(s, data)
	book := added.body["id"].(string)
	sha := added.body["file"].(map[string]any)["sha256"].(string)
	f.find.Drain(context.Background())
	kobo, _ := f.connect("kobo", testPass)
	phone, _ := f.connect("phone", testPass)

	first := f.sync(phone, nil)
	if first.status != 200 || len(items(first, "books")) != 1 || first.body["more"] != false {
		t.Fatal(first.status, first.body)
	}
	cursor := first.body["cursor"]

	mark := id()
	ops := []map[string]any{
		op("position", book, f.clock.Add(-time.Minute), map[string]any{"locator": koboPlace(sha)}),
		op("highlight_put", book, f.clock.Add(-time.Minute), map[string]any{"highlight": map[string]any{
			"id": mark, "kind": "highlight", "created_at": stamp(f.clock), "locator": koboPlace(sha),
			"color": "purple", "style": "strikeout", "note": "[a link](http://evil.example) <script>x</script> www.evil.example"}}),
		op("position", "00000000-0000-4000-8000-999999999999", f.clock, map[string]any{"locator": koboPlace(sha)}),
		op("position", book, f.clock, map[string]any{"locator": koboPlace(strings.Repeat("1", 64))}),
		op("highlight_delete", book, f.clock, map[string]any{"highlight_id": id()}),
		op("status", book, f.clock, map[string]any{"status": "lost"}),
		op("position", book, f.clock.Add(-time.Hour), map[string]any{"locator": koboPlace(sha)}),
	}
	r := f.sync(kobo, nil, ops...)
	const want = "applied applied unknown_book bad_locator unknown_highlight bad_locator superseded"
	if r.status != 200 || outcomes(r) != want {
		t.Fatal(r.status, r.body)
	}
	// Sent again, each op gets the same answer and nothing changes.
	again := f.sync(kobo, r.body["cursor"], ops[:5]...)
	if outcomes(again) != "applied applied unknown_book bad_locator unknown_highlight" || len(items(again, "reading")) != 0 || len(items(again, "highlights")) != 0 {
		t.Fatal(again.body)
	}
	reused := op("status", book, f.clock, map[string]any{"status": "finished"})
	reused["op_id"] = ops[0]["op_id"]
	if got := outcomes(f.sync(kobo, nil, reused)); got != "id_in_use" {
		t.Fatal(got)
	}

	// The phone learns what the Kobo did, in terms it can use.
	got := f.sync(phone, cursor)
	reading := items(got, "reading")
	if len(reading) != 1 || reading[0]["status"] != "reading" {
		t.Fatal(got.body)
	}
	loc := reading[0]["locator"].(map[string]any)
	if loc["precision"] != "exact" || loc["href"] != "OPS/text/c0.xhtml" || loc["progression"] == nil {
		t.Fatal(loc)
	}
	h := items(got, "highlights")[0]["highlight"].(map[string]any)
	if h["color"] != "yellow" || h["style"] != "underline" {
		t.Fatal(h)
	}
	// A highlight made on the phone gets the Kobo's pointers.
	fromPhone := op("highlight_put", book, f.clock, map[string]any{"highlight": map[string]any{
		"id": id(), "kind": "highlight", "created_at": stamp(f.clock), "locator": map[string]any{
			"file_sha256": sha, "spine_index": 0, "href": "OPS/text/c0.xhtml", "progression": 0.01, "total_progression": 0.01,
			"text": map[string]any{"before": "strong linked ", "exact": "deep", "after": " text"}}}})
	made := f.sync(phone, got.body["cursor"], fromPhone)
	loc = items(made, "highlights")[0]["highlight"].(map[string]any)["locator"].(map[string]any)
	if loc["precision"] != "exact" || loc["xpointer"] != "/body/DocFragment[1]/body/p[1]/em/strong/a/span/text().0" ||
		loc["xpointer_end"] != "/body/DocFragment[1]/body/p[1]/em/strong/a/span/text().4" {
		t.Fatal(loc)
	}

	t.Run("exports", func(t *testing.T) {
		cookie := func(r *http.Request) { r.Header.Set("Cookie", cookieName+"="+s) }
		status, _, body := f.get(f.h, "GET", "/api/v1/export/highlights", cookie)
		z, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		if status != 200 || err != nil || len(z.File) != 1 {
			t.Fatal(status, err)
		}
		r, _ := z.File[0].Open()
		md, _ := io.ReadAll(r)
		text := string(md)
		if !strings.Contains(text, "> deep") || strings.Contains(text, "](http") || strings.Contains(text, "://") ||
			strings.Contains(text, "www.") || strings.Contains(text, "<script") {
			t.Fatal(text)
		}
		res := f.do(call{method: "GET", path: "/export/history", token: phone})
		entries := items(res, "entries")
		if res.status != 200 || len(entries) != 1 || entries[0]["status"] != "reading" || entries[0]["device"] != "Test kobo" {
			t.Fatal(res.status, res.body)
		}
		if f.do(call{method: "GET", path: "/export/history", token: kobo}).status != 403 {
			t.Fatal("a Kobo exported")
		}
	})

	// With KOReader sync off a Kobo keeps its ops, still gets books, and
	// misses nothing when it is on again.
	before := f.sync(kobo, nil).body["cursor"]
	f.do(call{method: "PATCH", path: "/settings", cookie: s, body: `{"koreader_sync":false}`})
	finished := op("status", book, f.clock.Add(time.Second), map[string]any{"status": "finished"})
	f.clock = f.clock.Add(time.Minute)
	f.sync(phone, nil, op("status", book, f.clock, map[string]any{"status": "finished"}))
	off := f.sync(kobo, before, finished)
	if outcomes(off) != "sync_disabled" || len(items(off, "reading")) != 0 || len(items(off, "highlights")) != 0 {
		t.Fatal(off.body)
	}
	f.do(call{method: "PATCH", path: "/settings", cookie: s, body: `{"koreader_sync":true}`})
	on := f.sync(kobo, off.body["cursor"], finished)
	if outcomes(on) != "superseded" || len(items(on, "reading")) != 1 || items(on, "reading")[0]["status"] != "finished" {
		t.Fatal(on.body)
	}

	// Removing a highlight, then forgetting it after 90 days.
	stale := f.sync(phone, nil).body["cursor"]
	f.clock = f.clock.Add(time.Minute)
	f.sync(kobo, nil, op("highlight_delete", book, f.clock, map[string]any{"highlight_id": mark}))
	gone := f.sync(phone, stale)
	if h := items(gone, "highlights"); len(h) != 1 || h[0]["deleted"] != true || h[0]["highlight"] != nil {
		t.Fatal(gone.body)
	}
	f.clock = f.clock.Add(91 * 24 * time.Hour)
	if err := f.srv.Reading().Purge(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r := f.sync(phone, stale); r.status != 409 || r.code() != "cursor_expired" {
		t.Fatal(r.status, r.body)
	}
	if r := f.sync(phone, nil); r.status != 200 || f.sync(phone, r.body["cursor"]).status != 200 {
		t.Fatal(r.status, r.body)
	}
	for _, bad := range []string{`{}`, `{"cursor":null,"client_now":"x","ops":[]}`, `{"cursor":null,"client_now":"2027-01-05T09:00:00Z","ops":[{}]}`,
		`{"cursor":null,"client_now":"2027-01-05T09:00:00Z","ops":[],"extra":1}`} {
		if r := f.do(call{method: "POST", path: "/sync", token: phone, body: bad}); r.status != 400 {
			t.Fatal(bad, r.status)
		}
	}
	if r := f.do(call{method: "POST", path: "/sync", cookie: s, body: `{}`}); r.status != 401 {
		t.Fatal("the web page synced", r.status)
	}
}

// A removed book takes its place in the list with it, and a sync over more
// items than one reply holds comes in pages.
func TestSyncPages(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	book := f.upload(s, makeBook(t, "Pages", "A", 0)).body["id"].(string)
	sha := items(f.sync(f.token("phone"), nil), "books")[0]["file"].(map[string]any)["sha256"].(string)
	phone := f.token("phone")
	var ops []map[string]any
	for range 200 {
		ops = append(ops, op("highlight_put", book, f.clock, map[string]any{"highlight": map[string]any{
			"id": id(), "kind": "bookmark", "created_at": stamp(f.clock), "locator": map[string]any{
				"file_sha256": sha, "spine_index": 0, "total_progression": 0, "text": map[string]any{"exact": ""}},
			"note": strings.Repeat("n", 9000)}}))
	}
	r := f.sync(phone, nil, ops...)
	seen, pages := len(items(r, "highlights")), 1
	for r.body["more"] == true && pages < 20 {
		r = f.sync(phone, r.body["cursor"])
		seen += len(items(r, "highlights"))
		pages++
	}
	if seen != 200 || pages < 2 {
		t.Fatal(seen, pages)
	}
	f.do(call{method: "DELETE", path: "/books/" + book, cookie: s})
	got := items(f.sync(phone, r.body["cursor"]), "books")
	if len(got) != 1 || got[0]["deleted"] != true || len(got[0]) != 2 {
		t.Fatal(got)
	}
}

func (f *fixture) token(kind string) string {
	token, _ := f.connect(kind, testPass)
	return token
}

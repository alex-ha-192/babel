package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func (f *fixture) get(h http.Handler, method, path string, edit func(*http.Request)) (int, http.Header, []byte) {
	f.t.Helper()
	req := httptest.NewRequest(method, "https://babel.test"+path, nil)
	req.RemoteAddr = "100.64.0.3:5000"
	if edit != nil {
		edit(req)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	body, _ := io.ReadAll(w.Result().Body)
	return w.Code, w.Result().Header, body
}

func basic(user, password string) func(*http.Request) {
	return func(r *http.Request) { r.SetBasicAuth(user, password) }
}

func TestOPDS(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	h := Protect(f.srv.OPDS())
	// A title that would break a feed built by joining strings.
	id := f.upload(s, makeBook(t, "Émile &lt;/title&gt;&lt;link href=\"x\"/&gt;", "Ångström", 0)).body["id"].(string)
	for i := range opdsPage {
		f.upload(s, makeBook(t, "Filler "+string(rune('A'+i%26))+string(rune('a'+i/26)), "Someone", 0))
	}
	token, _ := f.connect("phone", testPass)

	paths := []string{"/opds", "/opds/recent", "/opds/all", "/opds/search?q=x", "/opds/books/" + id + "/file", "/opds/anything"}
	for _, p := range paths {
		if status, _, _ := f.get(h, "GET", p, nil); status != 404 {
			t.Fatalf("%s is %d while OPDS is off", p, status)
		}
	}
	f.do(call{method: "PATCH", path: "/settings", cookie: s, body: `{"opds":true}`})
	// On, but no password has been made.
	if status, _, _ := f.get(h, "GET", "/opds", basic("opds", "")); status != 401 {
		t.Fatal(status)
	}
	password := f.do(call{method: "POST", path: "/opds-password", cookie: s}).body["password"].(string)

	for name, edit := range map[string]func(*http.Request){
		"nothing":        nil,
		"wrong password": basic("opds", "nope"),
		"wrong user":     basic(testUser, password),
		"account":        basic(testUser, testPass),
		"cookie":         func(r *http.Request) { r.Header.Set("Cookie", cookieName+"="+s) },
		"token":          func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) },
	} {
		status, header, _ := f.get(h, "GET", "/opds/all", edit)
		if status != 401 || !strings.HasPrefix(header.Get("WWW-Authenticate"), "Basic ") {
			t.Fatal(name, status)
		}
	}
	login := basic("opds", password)
	feed := func(path string) atomFeed {
		t.Helper()
		status, _, body := f.get(h, "GET", path, login)
		var out atomFeed
		if status != 200 || xml.Unmarshal(body, &out) != nil {
			t.Fatal(path, status, string(body))
		}
		return out
	}
	if got := feed("/opds"); len(got.Entries) != 2 {
		t.Fatal(got)
	}
	all := feed("/opds/all")
	next := slices.IndexFunc(all.Links, func(l atomLink) bool { return l.Rel == "next" })
	if len(all.Entries) != opdsPage || next < 0 || len(feed(all.Links[next].Href).Entries) != 1 {
		t.Fatal("paging", len(all.Entries), all.Links)
	}
	if got := feed("/opds/recent"); len(got.Entries) != opdsPage {
		t.Fatal(len(got.Entries))
	}
	found := feed("/opds/search?q=%C3%A5ngSTR%C3%96M")
	if len(found.Entries) != 1 || !strings.Contains(found.Entries[0].Title, `<link href="x"/>`) {
		t.Fatal(found.Entries)
	}
	for _, l := range found.Entries[0].Links {
		if l.Href == "x" {
			t.Fatal("a title became a link")
		}
	}
	status, header, body := f.get(h, "GET", "/opds/books/"+id+"/file", login)
	if status != 200 || header.Get("Content-Type") != "application/epub+zip" || len(body) == 0 ||
		!strings.HasPrefix(header.Get("Content-Disposition"), "attachment") {
		t.Fatal(status, header)
	}
	// Read only, and the OPDS login works nowhere else.
	for _, method := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		if status, _, _ := f.get(h, method, "/opds/books/"+id+"/file", login); status < 400 {
			t.Fatal(method, status)
		}
	}
	for _, rt := range f.srv.opdsRoutes() {
		if rt.method != "GET" {
			t.Fatal("OPDS must only read", rt.path)
		}
	}
	if status, _, _ := f.get(f.h, "GET", "/api/v1/books", login); status != 401 {
		t.Fatal("OPDS login reached the API", status)
	}
	// Guessing is slowed down, and then even the right password waits (S-4).
	for range 6 {
		f.get(h, "GET", "/opds", basic("opds", "guess"))
	}
	if status, header, _ := f.get(h, "GET", "/opds", login); status != 429 || header.Get("Retry-After") == "" {
		t.Fatal("no limit", status)
	}
}

func TestExportCatalogue(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	id := f.upload(s, makeBook(t, "One", "A", 0)).body["id"].(string)
	gone := f.upload(s, makeBook(t, "Two", "B", 0)).body["id"].(string)
	f.do(call{method: "DELETE", path: "/books/" + gone, cookie: s})
	f.find.Drain(context.Background())

	kobo, _ := f.connect("kobo", testPass)
	if r := f.do(call{method: "GET", path: "/export/catalogue", token: kobo}); r.status != 403 {
		t.Fatal("a Kobo exported", r.status)
	}
	if r := f.do(call{method: "GET", path: "/export/catalogue"}); r.status != 401 {
		t.Fatal(r.status)
	}
	status, header, body := f.get(f.h, "GET", "/api/v1/export/catalogue", func(r *http.Request) {
		r.Header.Set("Cookie", cookieName+"="+s)
	})
	if status != 200 || header.Get("Content-Type") != "application/zip" {
		t.Fatal(status, header)
	}
	z, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range z.File {
		names = append(names, e.Name)
	}
	if !slices.Equal(names, []string{"covers/" + id + ".jpg", "catalogue.json"}) {
		t.Fatal(names)
	}
	r, err := z.Open("catalogue.json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Format  string
		Version int
		Books   []struct{ ID, Title, Cover string }
	}
	if err := json.NewDecoder(r).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got.Format != "babel-catalogue" || got.Version != 1 || len(got.Books) != 1 || got.Books[0].Cover != "covers/"+id+".jpg" {
		t.Fatal(got)
	}
}

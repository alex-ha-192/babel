package api

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeBook(t *testing.T, title, author string, padding int) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, e := range [][2]string{
		{"mimetype", "application/epub+zip"},
		{"META-INF/container.xml", `<container><rootfiles><rootfile full-path="c.opf"/></rootfiles></container>`},
		{"c.opf", `<package><metadata><title>` + title + `</title><creator>` + author + `</creator></metadata><manifest><item id="a" href="a.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="a"/></spine></package>`},
		{"a.xhtml", `<html><body><p>Hello</p></body></html>`},
	} {
		w, _ := z.Create(e[0])
		io.WriteString(w, e[1])
	}
	if padding > 0 {
		w, _ := z.CreateHeader(&zip.FileHeader{Name: "pad.bin", Method: zip.Store})
		w.Write(make([]byte, padding))
	}
	z.Close()
	return buf.Bytes()
}

func (f *fixture) upload(session string, data []byte) reply {
	f.t.Helper()
	return f.do(call{method: "POST", path: "/books?name=up.epub", cookie: session, body: string(data)})
}

func (f *fixture) files() []string {
	var out []string
	for _, root := range []string{f.books, f.data} {
		fs.WalkDir(os.DirFS(root), ".", func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && !strings.HasPrefix(p, "babel.db") {
				out = append(out, p)
			}
			return nil
		})
	}
	return out
}

func TestUploadAndDownload(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	data := makeBook(t, "The Title", "An Author", 0)
	r := f.upload(s, data)
	if r.status != 201 {
		t.Fatal(r.status, r.body)
	}
	id := r.body["id"].(string)
	if got := f.files(); len(got) != 1 || got[0] != "An Author/The Title.epub" {
		t.Fatal(got)
	}
	again := f.upload(s, data)
	if again.code() != "duplicate_book" || again.body["error"].(map[string]any)["book_id"] != id {
		t.Fatal(again.status, again.body)
	}
	token, _ := f.connect("kobo", testPass)
	d := f.do(call{method: "GET", path: "/books/" + id + "/file", token: token})
	sum := r.body["file"].(map[string]any)["sha256"].(string)
	for k, v := range map[string]string{
		"Content-Type": "application/epub+zip", "X-Content-Type-Options": "nosniff", "ETag": `"` + sum + `"`,
		"Content-Disposition": `attachment; filename="The Title.epub"`,
	} {
		if d.header.Get(k) != v {
			t.Error(k, d.header.Get(k))
		}
	}
	part := f.do(call{method: "GET", path: "/books/" + id + "/file", token: token, headers: map[string]string{"Range": "bytes=10-", "If-Range": `"` + sum + `"`}})
	if part.status != 206 {
		t.Error("range", part.status)
	}
	if r := f.do(call{method: "GET", path: "/books?limit=1", token: token}); r.body["total"].(float64) != 1 {
		t.Error(r.body)
	}

	// Removal goes to the trash, and copying the file back restores the same ID.
	if r := f.do(call{method: "DELETE", path: "/books/" + id, token: token}); r.status != 403 {
		t.Fatal("a device removed a book", r.status)
	}
	if f.do(call{method: "DELETE", path: "/books/" + id, cookie: s}).status != 204 {
		t.Fatal("remove")
	}
	if f.do(call{method: "GET", path: "/books/" + id + "/file", token: token}).status != 404 {
		t.Error("removed book still served")
	}
	trashed := filepath.Join(f.data, "trash", id, "The Title.epub")
	kept, err := os.ReadFile(trashed)
	if err != nil || !bytes.Equal(kept, data) {
		t.Fatal("not in trash", err)
	}
	f.clock = f.clock.Add(29 * 24 * time.Hour)
	f.lib.PurgeTrash()
	if _, err := os.Stat(trashed); err != nil {
		t.Fatal("purged early")
	}
	os.WriteFile(filepath.Join(f.books, "back.epub"), kept, 0o600)
	if err := f.lib.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	s = f.login("", testPass).cookie
	if r := f.do(call{method: "GET", path: "/books/" + id, cookie: s}); r.status != 200 {
		t.Fatal("not restored", r.status)
	}
	f.do(call{method: "DELETE", path: "/books/" + id, cookie: s})
	f.clock = f.clock.Add(31 * 24 * time.Hour)
	f.lib.PurgeTrash()
	if got := f.files(); len(got) != 0 {
		t.Error("trash not emptied", got)
	}
}

func TestUploadLimits(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	req := httptest.NewRequest("POST", "https://babel.test/api/v1/books?name=a.epub", strings.NewReader("x"))
	req.Header.Set("Cookie", cookieName+"="+s)
	req.ContentLength = 201 << 20
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if w.Code != 413 {
		t.Error("201 MiB:", w.Code)
	}
	f.free = 1 << 30
	if r := f.upload(s, makeBook(t, "a", "b", 0)); r.code() != "not_enough_space" {
		t.Error(r.status)
	}
	f.free = 100 << 30
	if r := f.upload(s, []byte("nonsense")); r.code() != "not_an_epub" {
		t.Error(r.status, r.code())
	}
	if got := f.files(); len(got) != 0 {
		t.Error("left behind:", got)
	}
}

// TestNames covers S-17.
func TestNames(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	for _, c := range [][2]string{
		{"../../etc/passwd", ".."}, {"CON", "NUL"}, {strings.Repeat("Long ", 1000), "/"},
		{"same", "x"}, {"same", "x"}, {"&lt;img src=x onerror=alert(1)&gt;", "\u202Eevil"},
	} {
		if r := f.upload(s, makeBook(t, c[0], c[1], len(f.files()))); r.status != 201 {
			t.Fatal(r.status, r.body)
		}
	}
	got := f.files()
	if len(got) != 6 {
		t.Fatal(got)
	}
	for _, p := range got {
		parts := strings.Split(p, "/")
		if len(parts) != 2 || strings.HasPrefix(parts[0], ".") || len(parts[1]) > 120 || parts[1] == "CON.epub" || strings.ContainsRune(p, '\u202E') {
			t.Error("unsafe name", p)
		}
	}
}

func TestScan(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	ctx := context.Background()
	scan := func() {
		t.Helper()
		if err := f.lib.Scan(ctx); err != nil {
			t.Fatal(err)
		}
	}
	list := func() ([]any, []any) {
		r := f.do(call{method: "GET", path: "/books", cookie: s})
		return r.body["books"].([]any), r.body["rejected_files"].([]any)
	}
	outside := filepath.Join(t.TempDir(), "outside.epub")
	os.WriteFile(outside, makeBook(t, "Outside", "x", 0), 0o600)
	os.Symlink(outside, filepath.Join(f.books, "link.epub"))
	os.Symlink(filepath.Dir(outside), filepath.Join(f.books, "dirlink"))
	one := filepath.Join(f.books, "one.epub")
	os.WriteFile(one, makeBook(t, "One", "x", 0), 0o600)
	os.WriteFile(filepath.Join(f.books, "bad.epub"), []byte("bad"), 0o600)
	scan()
	books, rejected := list()
	if len(books) != 1 || len(rejected) != 1 {
		t.Fatal(books, rejected)
	}
	id := books[0].(map[string]any)["id"].(string)

	os.Mkdir(filepath.Join(f.books, "moved"), 0o700)
	two := filepath.Join(f.books, "moved", "two.epub")
	os.Rename(one, two)
	scan()
	if books, _ = list(); len(books) != 1 || books[0].(map[string]any)["id"] != id {
		t.Fatal("moving lost the book", books)
	}

	os.WriteFile(two, makeBook(t, "One", "x", 7), 0o600)
	// Changed but not yet checked: not served.
	if f.do(call{method: "GET", path: "/books/" + id + "/file", cookie: s}).status != 404 {
		t.Error("unchecked bytes served")
	}
	scan()
	if books, _ = list(); len(books) != 1 || books[0].(map[string]any)["id"] != id {
		t.Fatal("new content lost the ID", books)
	}
	os.WriteFile(two, []byte("now broken"), 0o600)
	scan()
	if books, rejected = list(); len(books) != 0 || len(rejected) != 2 {
		t.Fatal("broken replacement still offered", books, rejected)
	}
}

// TestRemovalEndsDownloads covers S-8 over a real connection.
func TestRemovalEndsDownloads(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	r := f.upload(s, makeBook(t, "Big", "x", 64<<20))
	token, device := f.connect("kobo", testPass)
	srv := httptest.NewServer(f.h)
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL+"/api/v1/books/"+r.body["id"].(string)+"/file", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	io.CopyN(io.Discard, res.Body, 1024)
	// The client now stops reading, so the server is blocked writing.
	time.Sleep(200 * time.Millisecond)
	if err := f.srv.auth.RemoveDevice(context.Background(), "test", device); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	n, err := io.Copy(io.Discard, res.Body)
	if err == nil || n > 32<<20 {
		t.Fatal("download went on after removal", n, err)
	}
}

func TestOddRejectedNames(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	for _, name := range []string{"caf\xe9.epub", "a\u202eb.epub"} {
		if err := os.WriteFile(filepath.Join(f.books, name), []byte("bad"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.lib.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	r := f.do(call{method: "GET", path: "/books", cookie: s})
	if r.status != 200 || len(r.body["rejected_files"].([]any)) != 2 || strings.ContainsRune(fmt.Sprint(r.body), '\u202e') {
		t.Fatal(r.status, r.body)
	}
}

func TestSearchBooks(t *testing.T) {
	f := newFixture(t)
	s := f.setup()
	for _, title := range []string{"Zebra tales", "Aardvark tales", "Other"} {
		f.upload(s, makeBook(t, title, "Émile", 0))
	}
	r := f.do(call{method: "GET", path: "/books?q=TALES&limit=1", cookie: s})
	if r.status != 200 || r.body["total"] != 2.0 || items(r, "books")[0]["title"] != "Aardvark tales" {
		t.Fatal(r.status, r.body)
	}
	r = f.do(call{method: "GET", path: "/books?q=TALES&limit=1&after=" + r.body["next"].(string), cookie: s})
	if items(r, "books")[0]["title"] != "Zebra tales" || r.body["next"] != nil {
		t.Fatal(r.body)
	}
	if r := f.do(call{method: "GET", path: "/books?q=%C3%A9MILE", cookie: s}); r.body["total"] != 3.0 {
		t.Fatal(r.body)
	}
	for _, bad := range []string{"q=x&after=-1", "q=x&after=abc", "q=" + strings.Repeat("x", 1100)} {
		if r := f.do(call{method: "GET", path: "/books?" + bad, cookie: s}); r.status != 400 {
			t.Fatal(bad, r.status)
		}
	}
}

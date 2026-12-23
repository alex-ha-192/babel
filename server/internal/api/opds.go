// The OPDS 1.2 catalogue, for other reading apps. It is off unless the owner
// turns it on, has its own password and can only read.
package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"babel/internal/library"
)

const (
	opdsPage       = 50
	navigationType = "application/atom+xml;profile=opds-catalog;kind=navigation"
	listType       = "application/atom+xml;profile=opds-catalog;kind=acquisition"
)

type atomLink struct {
	Rel  string `xml:"rel,attr,omitempty"`
	Href string `xml:"href,attr"`
	Type string `xml:"type,attr"`
}

type atomAuthor struct {
	Name string `xml:"name"`
}

type atomEntry struct {
	ID      string       `xml:"id"`
	Title   string       `xml:"title"`
	Updated string       `xml:"updated"`
	Authors []atomAuthor `xml:"author"`
	Links   []atomLink   `xml:"link"`
}

type atomFeed struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	ID      string      `xml:"id"`
	Title   string      `xml:"title"`
	Updated string      `xml:"updated"`
	Links   []atomLink  `xml:"link"`
	Entries []atomEntry `xml:"entry"`
}

func (s *Server) opdsRoutes() []route {
	// Every route is read only, and the caller column is unused: the one OPDS
	// login is the only way in.
	return []route{
		{"GET", "/opds", anon, s.opdsRoot},
		{"GET", "/opds/recent", anon, s.opdsRecent},
		{"GET", "/opds/all", anon, s.opdsAll},
		{"GET", "/opds/search", anon, s.opdsSearch},
		{"GET", "/opds/books/{id}/file", anon, s.bookFile},
		{"GET", "/opds/books/{id}/cover/{variant}", anon, s.cover},
	}
}

// OPDS returns the catalogue. Mount it at /opds and /opds/.
func (s *Server) OPDS() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range s.opdsRoutes() {
		mux.HandleFunc(rt.method+" "+rt.path, func(w http.ResponseWriter, r *http.Request) {
			if err := rt.serve(w, r, principal{}); err != nil {
				s.failed(w, rt, err)
			}
		})
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { writeError(w, errNotFound) })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := s.opdsLogin(r); err != nil {
			if errors.Is(err, errUnauthorized) {
				w.Header().Set("WWW-Authenticate", `Basic realm="Babel", charset="UTF-8"`)
			}
			s.failed(w, route{method: r.Method, path: "/opds"}, err)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// opdsLogin checks that the catalogue is on, then the Basic login (S-4).
func (s *Server) opdsLogin(r *http.Request) error {
	settings, err := s.ReadSettings(r.Context())
	if err != nil {
		return err
	}
	if !settings.OPDS {
		return errNotFound
	}
	user, password, ok := r.BasicAuth()
	if !ok {
		return errUnauthorized
	}
	// No password made yet: nothing matches the empty hash.
	stored, err := s.setting(r.Context(), "opds_password")
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	want, _ := hex.DecodeString(stored)
	addr := ClientAddress(r)
	right, err := s.auth.Limited(addr, func() bool {
		sum := sha256.Sum256([]byte(password))
		return subtle.ConstantTimeCompare([]byte(user), []byte(opdsUser))&subtle.ConstantTimeCompare(sum[:], want) == 1
	})
	if err != nil {
		return err
	}
	if !right {
		s.auth.Audit(r.Context(), "opds_sign_in_failed", addr, "")
		return errUnauthorized
	}
	return nil
}

func writeFeed(w http.ResponseWriter, kind string, feed atomFeed) error {
	feed.Links = append(feed.Links,
		atomLink{"start", "/opds", navigationType},
		atomLink{"search", "/opds/search?q={searchTerms}", "application/atom+xml"})
	b, err := xml.Marshal(feed)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", kind+"; charset=utf-8")
	w.Write([]byte(xml.Header))
	w.Write(b)
	return nil
}

func (s *Server) opdsRoot(w http.ResponseWriter, _ *http.Request, _ principal) error {
	now := stamp(s.auth.Now())
	section := func(id, title, href string) atomEntry {
		return atomEntry{ID: "urn:babel:" + id, Title: title, Updated: now,
			Links: []atomLink{{"subsection", href, listType}}}
	}
	return writeFeed(w, navigationType, atomFeed{ID: "urn:babel:root", Title: "Babel", Updated: now,
		Entries: []atomEntry{section("recent", "Recently added", "/opds/recent"), section("all", "All books", "/opds/all")}})
}

func (s *Server) opdsBooks(w http.ResponseWriter, id, title string, books []library.Book, next string) error {
	feed := atomFeed{ID: "urn:babel:" + id, Title: title, Updated: stamp(s.auth.Now())}
	if next != "" {
		feed.Links = []atomLink{{"next", next, listType}}
	}
	for _, b := range books {
		base := "/opds/books/" + b.ID
		e := atomEntry{ID: "urn:babel:book:" + b.ID, Title: b.Title, Updated: stamp(b.Added),
			Links: []atomLink{{"http://opds-spec.org/acquisition", base + "/file", "application/epub+zip"}}}
		for _, a := range b.Authors {
			e.Authors = append(e.Authors, atomAuthor{a})
		}
		if b.CoverVersion > 0 {
			v := "?v=" + strconv.Itoa(b.CoverVersion)
			e.Links = append(e.Links,
				atomLink{"http://opds-spec.org/image", base + "/cover/large" + v, "image/jpeg"},
				atomLink{"http://opds-spec.org/image/thumbnail", base + "/cover/small" + v, "image/jpeg"})
		}
		feed.Entries = append(feed.Entries, e)
	}
	return writeFeed(w, listType, feed)
}

func (s *Server) opdsRecent(w http.ResponseWriter, r *http.Request, _ principal) error {
	page, err := s.lib.List(r.Context(), opdsPage, "")
	if err != nil {
		return err
	}
	return s.opdsBooks(w, "recent", "Recently added", page.Books, "")
}

// opdsMatching writes one page of the books that match, sorted by title.
func (s *Server) opdsMatching(w http.ResponseWriter, r *http.Request, id, title, path, query string) error {
	offset := 0
	if v := r.URL.Query().Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return errBadRequest
		}
		offset = n
	}
	books, err := s.lib.ByTitle(r.Context(), query)
	if err != nil {
		return err
	}
	books = books[min(offset, len(books)):]
	next := ""
	if len(books) > opdsPage {
		books = books[:opdsPage]
		values := url.Values{"offset": {strconv.Itoa(offset + opdsPage)}}
		if query != "" {
			values.Set("q", query)
		}
		next = path + "?" + values.Encode()
	}
	return s.opdsBooks(w, id, title, books, next)
}

func (s *Server) opdsAll(w http.ResponseWriter, r *http.Request, _ principal) error {
	return s.opdsMatching(w, r, "all", "All books", "/opds/all", "")
}

func (s *Server) opdsSearch(w http.ResponseWriter, r *http.Request, _ principal) error {
	q := r.URL.Query().Get("q")
	if len(q) > 1024 {
		return errBadRequest
	}
	return s.opdsMatching(w, r, "search", "Search", "/opds/search", q)
}

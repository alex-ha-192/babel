package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"babel/internal/auth"
	"babel/internal/library"
)

// idle is how long a transfer may stall before it is cut off.
const idle = 60 * time.Second

type fileJSON struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Format string `json:"format"`
}

type bookJSON struct {
	ID           string   `json:"id"`
	Deleted      bool     `json:"deleted"`
	State        string   `json:"state"`
	Title        string   `json:"title"`
	Authors      []string `json:"authors"`
	SortTitle    string   `json:"sort_title"`
	Year         *int     `json:"year"`
	Language     *string  `json:"language"`
	Description  *string  `json:"description"`
	ISBN         *string  `json:"isbn"`
	AddedAt      string   `json:"added_at"`
	CoverVersion int      `json:"cover_version"`
	File         fileJSON `json:"file"`
}

func optional[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

func bookBody(b library.Book) bookJSON {
	return bookJSON{b.ID, false, b.State, b.Title, b.Authors, b.SortTitle, optional(b.Year), optional(b.Language),
		optional(b.Description), optional(b.ISBN), stamp(b.Added), b.CoverVersion, fileJSON{b.SHA256, b.Size, b.Format}}
}

func (s *Server) listBooks(w http.ResponseWriter, r *http.Request, _ principal) error {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			return errBadRequest
		}
		limit = n
	}
	after := r.URL.Query().Get("after")
	if len(after) > 128 {
		return errBadRequest
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(query) > 1024 {
		return errBadRequest
	}
	var page library.Page
	var err error
	if query == "" {
		page, err = s.lib.List(r.Context(), limit, after)
	} else {
		page, err = s.lib.Search(r.Context(), query, limit, after)
	}
	if errors.Is(err, library.ErrNotFound) {
		return errBadRequest
	}
	if err != nil {
		return err
	}
	books := make([]bookJSON, len(page.Books))
	for i, b := range page.Books {
		books[i] = bookBody(b)
	}
	rejected := make([]map[string]string, len(page.Rejected))
	for i, f := range page.Rejected {
		rejected[i] = map[string]string{"name": f.Name, "code": f.Code}
	}
	return writeJSON(w, 200, map[string]any{"books": books, "total": page.Total, "next": optional(page.Next), "rejected_files": rejected})
}

func (s *Server) getBook(w http.ResponseWriter, r *http.Request, _ principal) error {
	b, err := s.lib.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, 200, bookBody(b))
}

// rollingReader gives an upload time as long as it keeps moving.
type rollingReader struct {
	r  io.Reader
	rc *http.ResponseController
}

func (r rollingReader) Read(p []byte) (int, error) {
	r.rc.SetReadDeadline(time.Now().Add(idle))
	r.rc.SetWriteDeadline(time.Now().Add(idle))
	return r.r.Read(p)
}

// upload takes one book as the raw request body (S-13).
func (s *Server) upload(w http.ResponseWriter, r *http.Request, p principal) error {
	name := r.URL.Query().Get("name")
	if name == "" || len(name) > 2048 || r.ContentLength <= 0 {
		return errBadRequest
	}
	if r.ContentLength > library.MaxUpload {
		return errTooLarge
	}
	key := string(p.session.Hash)
	s.mu.Lock()
	busy := s.uploading[key]
	s.uploading[key] = true
	s.mu.Unlock()
	if busy {
		return auth.ErrBusy
	}
	defer func() {
		s.mu.Lock()
		delete(s.uploading, key)
		s.mu.Unlock()
	}()
	free, err := s.freeBytes()
	if err != nil {
		return err
	}
	if free < uint64(r.ContentLength)+library.FreeReserve {
		return fail(507, "not_enough_space", "The server is low on disk space.")
	}

	f, tmp, err := s.lib.NewUpload()
	if err != nil {
		return err
	}
	defer s.lib.Discard(f, tmp)
	rc := http.NewResponseController(w)
	sum := sha256.New()
	body := rollingReader{http.MaxBytesReader(w, r.Body, library.MaxUpload), rc}
	n, err := io.Copy(io.MultiWriter(f, sum), body)
	if err != nil || n != r.ContentLength {
		var mb *http.MaxBytesError
		if errors.As(err, &mb) {
			return errTooLarge
		}
		return errBadRequest
	}
	// Checking may take a while; the client has finished sending.
	rc.SetReadDeadline(time.Time{})
	rc.SetWriteDeadline(time.Now().Add(3 * time.Minute))
	b, err := s.lib.Import(context.WithoutCancel(r.Context()), f, n, hex.EncodeToString(sum.Sum(nil)), name)
	if err != nil {
		return err
	}
	return writeJSON(w, 201, bookBody(b))
}

// edit reads BookEdit, where a missing field and null mean different things.
func edit(w http.ResponseWriter, r *http.Request) (library.Edit, error) {
	var in struct {
		Title       jsontext.Value `json:"title"`
		Authors     jsontext.Value `json:"authors"`
		Year        jsontext.Value `json:"year"`
		Language    jsontext.Value `json:"language"`
		Description jsontext.Value `json:"description"`
	}
	var e library.Edit
	if err := readJSON(w, r, &in); err != nil {
		return e, err
	}
	ok := true
	field := func(v jsontext.Value, nullable bool, into any) {
		if v == nil {
			return
		}
		if string(v) == "null" {
			ok = ok && nullable
			return
		}
		ok = ok && json.Unmarshal(v, into) == nil
	}
	if in.Title != nil {
		e.Title = new(string)
		field(in.Title, false, e.Title)
		ok = ok && *e.Title != "" && len([]rune(*e.Title)) <= 512
	}
	if in.Authors != nil {
		e.Authors = new([]string)
		field(in.Authors, false, e.Authors)
		ok = ok && len(*e.Authors) <= 20
		for _, a := range *e.Authors {
			ok = ok && a != "" && len([]rune(a)) <= 256
		}
	}
	if in.Year != nil {
		e.Year = new(int)
		field(in.Year, true, e.Year)
		ok = ok && *e.Year >= -4000 && *e.Year <= 9999
	}
	if in.Language != nil {
		e.Language = new(string)
		field(in.Language, true, e.Language)
		ok = ok && len(*e.Language) <= 35
	}
	if in.Description != nil {
		e.Description = new(string)
		field(in.Description, true, e.Description)
		ok = ok && len([]rune(*e.Description)) <= 8192
	}
	if !ok {
		return e, errBadRequest
	}
	return e, nil
}

func (s *Server) editBook(w http.ResponseWriter, r *http.Request, _ principal) error {
	e, err := edit(w, r)
	if err != nil {
		return err
	}
	b, err := s.lib.Update(r.Context(), r.PathValue("id"), e)
	if err != nil {
		return err
	}
	return writeJSON(w, 200, bookBody(b))
}

func (s *Server) removeBook(w http.ResponseWriter, r *http.Request, p principal) error {
	if err := s.lib.Remove(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	s.auth.Audit(r.Context(), "book_removed", ClientAddress(r), "")
	w.WriteHeader(204)
	return nil
}

// download writes a file while the client keeps reading, and stops at once when
// the device is removed (S-8).
type download struct {
	http.ResponseWriter
	rc      *http.ResponseController
	mu      sync.Mutex
	stopped bool
	// finished is set before the handler returns, after which the connection
	// must not be touched.
	finished bool
}

func (d *download) finish() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.finished = true
}

func (d *download) Write(b []byte) (int, error) {
	d.mu.Lock()
	if d.stopped {
		d.mu.Unlock()
		return 0, errors.New("device removed")
	}
	d.rc.SetWriteDeadline(time.Now().Add(idle))
	d.mu.Unlock()
	return d.ResponseWriter.Write(b)
}

func (d *download) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stopped = true
	if !d.finished {
		d.rc.SetWriteDeadline(time.Now())
	}
}

// bookFile serves the original bytes, always as a download (S-21).
func (s *Server) bookFile(w http.ResponseWriter, r *http.Request, p principal) error {
	b, f, err := s.lib.File(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	defer f.Close()
	d, done := s.stream(w, r, p)
	defer done()
	return serveBook(d, r, b, f)
}

// stream prepares a long response. It ends at once if the device is removed.
func (s *Server) stream(w http.ResponseWriter, r *http.Request, p principal) (*download, func()) {
	d := &download{ResponseWriter: w, rc: http.NewResponseController(w)}
	// A read deadline would cancel a long download.
	d.rc.SetReadDeadline(time.Time{})
	if p.device.ID == "" {
		return d, func() {}
	}
	ctx, cancel := s.auth.Watch(r.Context(), p.device.ID)
	unhook := context.AfterFunc(ctx, d.stop)
	return d, func() {
		d.finish()
		// Unhooked before cancel cancels the context.
		unhook()
		cancel()
	}
}

func serveBook(w http.ResponseWriter, r *http.Request, b library.Book, f io.ReadSeeker) error {
	name := path.Base(b.Path)
	w.Header().Set("Content-Type", "application/epub+zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("ETag", `"`+b.SHA256+`"`)
	http.ServeContent(w, r, "", time.Time{}, f)
	return nil
}

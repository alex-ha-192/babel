package api

import (
	"archive/zip"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"babel/internal/library"
	"babel/internal/plain"
	"babel/internal/reading"
)

type catalogueBook struct {
	bookJSON
	Cover *string `json:"cover"`
}

func (s *Server) exportFile(w http.ResponseWriter, r *http.Request, p principal) error {
	switch r.PathValue("what") {
	case "catalogue":
		return s.exportCatalogue(w, r, p)
	case "highlights":
		return s.exportHighlights(w, r, p)
	case "history":
		return s.exportHistory(w, r, p)
	}
	return errNotFound
}

func attachment(w http.ResponseWriter, kind, name string) {
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
}

func (s *Server) exportHistory(w http.ResponseWriter, r *http.Request, p principal) error {
	entries, err := s.read.History(r.Context())
	if err != nil {
		return err
	}
	d, done := s.stream(w, r, p)
	defer done()
	attachment(d, "application/json", "babel-history.json")
	// A failed write means the client has gone.
	json.MarshalWrite(d, map[string]any{"format": "babel-history", "version": 1, "entries": entries})
	return nil
}

// exportHighlights streams a zip with one Markdown file for each book.
func (s *Server) exportHighlights(w http.ResponseWriter, r *http.Request, p principal) error {
	d, done := s.stream(w, r, p)
	defer done()
	attachment(d, "application/zip", "babel-highlights.zip")
	z := zip.NewWriter(d)
	names := map[string]int{}
	err := s.read.Highlights(r.Context(), func(n reading.Notes) error {
		name := library.FileName(n.Title, "Untitled")
		// Books can share a title.
		if names[strings.ToLower(name)]++; names[strings.ToLower(name)] > 1 {
			name += " (" + n.BookID[:8] + ")"
		}
		f, err := z.Create(name + ".md")
		if err != nil {
			return err
		}
		_, err = f.Write(n.Markdown)
		return err
	})
	if err == nil {
		err = z.Close()
	}
	if err != nil {
		cut(err)
	}
	return nil
}

// cut ends a reply that has started, so a short zip doesn't look whole.
func cut(err error) {
	slog.Warn("an export stopped early", "error", plain.Cause(err))
	panic(http.ErrAbortHandler)
}

// exportCatalogue streams a zip of every book's details and cover, so the
// library can be read without Babel.
func (s *Server) exportCatalogue(w http.ResponseWriter, r *http.Request, p principal) error {
	books, err := s.lib.All(r.Context())
	if err != nil {
		return err
	}
	d, done := s.stream(w, r, p)
	defer done()
	attachment(d, "application/zip", "babel-catalogue.zip")
	if err := s.writeCatalogue(r, zip.NewWriter(d), books); err != nil {
		cut(err)
	}
	return nil
}

func (s *Server) writeCatalogue(r *http.Request, z *zip.Writer, books []library.Book) error {
	out := make([]catalogueBook, len(books))
	for i, b := range books {
		out[i] = catalogueBook{bookJSON: bookBody(b)}
		data, _, err := s.lib.Cover(r.Context(), b.ID, "large")
		if errors.Is(err, library.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		name := "covers/" + b.ID + ".jpg"
		// A JPEG doesn't shrink further.
		f, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: b.Added})
		if err != nil {
			return err
		}
		if _, err := f.Write(data); err != nil {
			return err
		}
		out[i].Cover = &name
	}
	f, err := z.Create("catalogue.json")
	if err != nil {
		return err
	}
	if err := json.MarshalWrite(f, map[string]any{"format": "babel-catalogue", "version": 1, "books": out}); err != nil {
		return err
	}
	return z.Close()
}

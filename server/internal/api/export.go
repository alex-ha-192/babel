package api

import (
	"archive/zip"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"

	"babel/internal/library"
	"babel/internal/plain"
)

type catalogueBook struct {
	bookJSON
	Cover *string `json:"cover"`
}

func (s *Server) exportFile(w http.ResponseWriter, r *http.Request, p principal) error {
	if r.PathValue("what") == "catalogue" {
		return s.exportCatalogue(w, r, p)
	}
	return errNotFound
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
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="babel-catalogue.zip"`)
	if err := s.writeCatalogue(r, zip.NewWriter(d), books); err != nil {
		// The reply has started, so cut it off: a short zip must not look whole.
		slog.Warn("an export stopped early", "error", plain.Cause(err))
		panic(http.ErrAbortHandler)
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

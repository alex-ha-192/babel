package api

import (
	"io"
	"net/http"
	"net/url"
	"time"

	"babel/internal/covers"
)

func writeJPEG(w http.ResponseWriter, data []byte, cache string) error {
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", cache)
	w.Write(data)
	return nil
}

func (s *Server) cover(w http.ResponseWriter, r *http.Request, _ principal) error {
	data, _, err := s.lib.Cover(r.Context(), r.PathValue("id"), r.PathValue("variant"))
	if err != nil {
		return err
	}
	// The address changes with the cover, through ?v=.
	return writeJPEG(w, data, "private, max-age=31536000, immutable")
}

func (s *Server) putCover(w http.ResponseWriter, r *http.Request, _ principal) error {
	if _, err := s.lib.Get(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Now().Add(idle))
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, covers.MaxBytes))
	if err != nil {
		return errTooLarge
	}
	rc.SetWriteDeadline(time.Now().Add(idle))
	if err := s.find.SetCover(r.Context(), r.PathValue("id"), data); err != nil {
		return err
	}
	return s.writeBook(w, r)
}

func (s *Server) writeBook(w http.ResponseWriter, r *http.Request) error {
	b, err := s.lib.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, 200, bookBody(b))
}

type matchJSON struct {
	ID      string   `json:"match_id"`
	Title   string   `json:"title"`
	Authors []string `json:"authors"`
	Year    *int     `json:"year"`
	Source  string   `json:"source"`
	Preview *string  `json:"cover_preview"`
}

func (s *Server) matches(w http.ResponseWriter, r *http.Request, _ principal) error {
	q := r.URL.Query().Get("q")
	if len(q) > 1024 {
		return errBadRequest
	}
	found, err := s.find.Matches(r.Context(), r.PathValue("id"), q)
	if err != nil {
		return err
	}
	out := make([]matchJSON, len(found))
	for i, m := range found {
		out[i] = matchJSON{ID: m.ID, Title: m.Title, Authors: m.Authors, Year: optional(m.Year), Source: m.Source}
		if m.HasCover() {
			path := prefix + "/match-covers/" + url.PathEscape(m.ID)
			out[i].Preview = &path
		}
	}
	return writeJSON(w, 200, map[string]any{"matches": out})
}

func (s *Server) useMatch(w http.ResponseWriter, r *http.Request, _ principal) error {
	var in struct {
		MatchID string `json:"match_id"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.MatchID == "" || len(in.MatchID) > 256 {
		return errBadRequest
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(idle))
	if err := s.find.Use(r.Context(), r.PathValue("id"), in.MatchID); err != nil {
		return err
	}
	return s.writeBook(w, r)
}

func (s *Server) matchCover(w http.ResponseWriter, r *http.Request, _ principal) error {
	data, err := s.find.Preview(r.Context(), r.PathValue("match_id"))
	if err != nil {
		return err
	}
	return writeJPEG(w, data, "no-store")
}

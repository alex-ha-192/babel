package api

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"

	"babel/internal/locate"
	"babel/internal/reading"
)

const (
	// Two hundred highlights with long notes are more than other requests need.
	maxSync = 8 << 20
	maxOps  = 200
)

var (
	uuid   = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	digest = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type opJSON struct {
	OpID        string    `json:"op_id"`
	Type        string    `json:"type"`
	BookID      string    `json:"book_id"`
	At          string    `json:"at"`
	Locator     *locJSON  `json:"locator"`
	Status      *string   `json:"status"`
	Highlight   *markJSON `json:"highlight"`
	HighlightID *string   `json:"highlight_id"`
}

// locJSON tells a missing field from a zero one.
type locJSON struct {
	FileSHA256  string       `json:"file_sha256"`
	SpineIndex  *int         `json:"spine_index"`
	Href        string       `json:"href"`
	Progression *float64     `json:"progression"`
	Total       *float64     `json:"total_progression"`
	Text        *locate.Text `json:"text"`
	XPointer    string       `json:"xpointer"`
	XPointerEnd string       `json:"xpointer_end"`
	Precision   string       `json:"precision"` // ignored
}

type markJSON struct {
	ID        string  `json:"id"`
	Kind      string  `json:"kind"`
	CreatedAt string  `json:"created_at"`
	Locator   locJSON `json:"locator"`
	Color     string  `json:"color"`
	Style     string  `json:"style"`
	Note      *string `json:"note"`
}

func within(s string, max int) bool { return utf8.RuneCountInString(s) <= max }

func fraction(v *float64) bool { return v == nil || *v >= 0 && *v <= 1 }

func (l *locJSON) locator() (*locate.Locator, bool) {
	ok := l != nil && digest.MatchString(l.FileSHA256) && l.SpineIndex != nil && *l.SpineIndex >= 0 && *l.SpineIndex <= 4999 &&
		l.Total != nil && fraction(l.Total) && fraction(l.Progression) &&
		within(l.Href, 1024) && within(l.XPointer, 1024) && within(l.XPointerEnd, 1024) &&
		(l.Text == nil || within(l.Text.Before, 64) && within(l.Text.Exact, 10000) && within(l.Text.After, 64))
	if !ok {
		return nil, false
	}
	return &locate.Locator{FileSHA256: l.FileSHA256, SpineIndex: *l.SpineIndex, Href: l.Href, Progression: l.Progression,
		Total: l.Total, Text: l.Text, XPointer: l.XPointer, XPointerEnd: l.XPointerEnd}, true
}

// parseOp checks one op. The reason is why it can't be applied, or "".
func parseOp(raw jsontext.Value, skew time.Duration, now time.Time) (op reading.Op, reason string, err error) {
	var in opJSON
	strict := json.Unmarshal(raw, &in, json.RejectUnknownMembers(true))
	if strict != nil {
		// Only its ID is needed, to say which one was refused.
		var id struct {
			OpID string `json:"op_id"`
		}
		if json.Unmarshal(raw, &id) != nil || !uuid.MatchString(id.OpID) {
			return op, "", errBadRequest
		}
		return reading.Op{ID: id.OpID}, reading.BadLocator, nil
	}
	if !uuid.MatchString(in.OpID) {
		return op, "", errBadRequest
	}
	op = reading.Op{ID: in.OpID, Type: in.Type, BookID: in.BookID}
	at, err := time.Parse(time.RFC3339, in.At)
	if err != nil || !uuid.MatchString(in.BookID) {
		return op, reading.BadLocator, nil
	}
	// The device's clock may be off; nothing happens in the future.
	if op.At = at.Add(skew); op.At.After(now) {
		op.At = now
	}
	canonical := raw.Clone()
	if err := canonical.Canonicalize(); err != nil {
		return op, "", errBadRequest
	}
	op.Raw = canonical
	ok := false
	switch in.Type {
	case "position":
		op.Locator, ok = in.Locator.locator()
	case "status":
		ok = in.Status != nil && slices.Contains([]string{"not_started", "reading", "finished"}, *in.Status)
		if ok {
			op.Status = *in.Status
		}
	case "highlight_put":
		h := in.Highlight
		if h == nil || !uuid.MatchString(h.ID) || h.Kind != "highlight" && h.Kind != "bookmark" ||
			h.Note != nil && !within(*h.Note, 10000) {
			break
		}
		created, err := time.Parse(time.RFC3339, h.CreatedAt)
		if err != nil {
			break
		}
		var loc *locate.Locator
		if loc, ok = h.Locator.locator(); !ok {
			break
		}
		if created = created.Add(skew); created.After(now) {
			created = now
		}
		op.Highlight = &reading.Highlight{ID: h.ID, Kind: h.Kind, CreatedAt: stamp(created), Locator: *loc,
			Color: h.Color, Style: h.Style, Note: h.Note}
	case "highlight_delete":
		ok = in.HighlightID != nil && uuid.MatchString(*in.HighlightID)
		if ok {
			op.HighlightID = *in.HighlightID
		}
	}
	if !ok {
		return op, reading.BadLocator, nil
	}
	return op, "", nil
}

type removedBook struct {
	ID      string `json:"id"`
	Deleted bool   `json:"deleted"`
}

// sync takes a device's changes and returns everything new since its cursor.
func (s *Server) sync(w http.ResponseWriter, r *http.Request, p principal) error {
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Now().Add(idle))
	rc.SetWriteDeadline(time.Now().Add(idle))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSync))
	if err != nil {
		var mb *http.MaxBytesError
		if errors.As(err, &mb) {
			return errTooLarge
		}
		return errBadRequest
	}
	var in struct {
		Cursor    jsontext.Value   `json:"cursor"`
		ClientNow string           `json:"client_now"`
		Ops       []jsontext.Value `json:"ops"`
	}
	if json.Unmarshal(body, &in, json.RejectUnknownMembers(true)) != nil || in.Cursor == nil || in.Ops == nil || len(in.Ops) > maxOps {
		return errBadRequest
	}
	since := ""
	if string(in.Cursor) != "null" {
		if json.Unmarshal(in.Cursor, &since) != nil || since == "" || len(since) > 128 {
			return errBadRequest
		}
	}
	clientNow, err := time.Parse(time.RFC3339, in.ClientNow)
	if err != nil {
		return errBadRequest
	}
	now := s.auth.Now()
	skew := now.Sub(clientNow)

	// Parsed first, so a request that is refused has changed nothing.
	ops := make([]reading.Op, len(in.Ops))
	reasons := make([]string, len(in.Ops))
	for i, raw := range in.Ops {
		if ops[i], reasons[i], err = parseOp(raw, skew, now); err != nil {
			return err
		}
	}
	settings, err := s.ReadSettings(r.Context())
	if err != nil {
		return err
	}
	// With KOReader sync off, a Kobo still gets books (contract.md).
	off := p.kind == kobo && !settings.KOReaderSync
	results := make([]reading.Result, len(ops))
	for i, op := range ops {
		switch {
		case off:
			// Not remembered: nothing happened, so it can be sent again.
			results[i] = reading.Result{OpID: op.ID, Outcome: reading.Rejected, Reason: reading.SyncDisabled}
		case reasons[i] != "":
			results[i] = reading.Result{OpID: op.ID, Outcome: reading.Rejected, Reason: reasons[i]}
		default:
			if results[i], err = s.read.Apply(r.Context(), p.device.ID, op); err != nil {
				return err
			}
		}
	}
	page, err := s.read.Changes(r.Context(), since, !off)
	if err != nil {
		return err
	}
	books := make([]any, len(page.Books))
	for i, b := range page.Books {
		if b.Deleted {
			books[i] = removedBook{b.ID, true}
		} else {
			books[i] = bookBody(b)
		}
	}
	rc.SetWriteDeadline(time.Now().Add(idle))
	return writeJSON(w, 200, map[string]any{
		"cursor": page.Cursor, "more": page.More, "server_now": stamp(now), "results": results,
		"settings": settings, "books": books, "reading": page.Reading, "highlights": page.Marks,
	})
}

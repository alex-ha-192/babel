// Package reading keeps where the owner is in each book, their highlights and
// their history, and applies what the devices send (contract.md, "Sync").
package reading

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"babel/internal/library"
	"babel/internal/locate"
	"babel/internal/plain"
	"babel/internal/store"
)

// The answers an op can get.
const (
	Applied    = "applied"
	Superseded = "superseded"
	Rejected   = "rejected"

	UnknownBook      = "unknown_book"
	UnknownHighlight = "unknown_highlight"
	BadLocator       = "bad_locator"
	SyncDisabled     = "sync_disabled"
	IDInUse          = "id_in_use"
)

const (
	statusReading  = "reading"
	statusFinished = "finished"
	// Turning pages beyond this leaves a finished book finished.
	finishedShare = 0.98
	historyGap    = 5 * time.Minute
	forget        = 90 * 24 * time.Hour
)

// Service owns the reading tables.
type Service struct {
	db     *store.DB
	lib    *library.Library
	places places
	now    func() time.Time
}

// New returns a service. now may be nil.
func New(db *store.DB, lib *library.Library, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{db: db, lib: lib, places: places{lib: lib}, now: now}
}

// Op is one change a device made. Times must already be on the server's clock.
type Op struct {
	ID, Type, BookID string
	At               time.Time
	// Raw is the op as sent, which tells a repeat from a reused ID.
	Raw         []byte
	Locator     *locate.Locator // position
	Status      string          // status
	Highlight   *Highlight      // highlight_put
	HighlightID string          // highlight_delete
}

// Highlight is a highlight or bookmark as devices see it.
type Highlight struct {
	ID        string         `json:"id"`
	Kind      string         `json:"kind"`
	CreatedAt string         `json:"created_at"`
	Locator   locate.Locator `json:"locator"`
	Color     string         `json:"color"`
	Style     string         `json:"style"`
	Note      *string        `json:"note"`
}

// Result says what happened to an op.
type Result struct {
	OpID    string `json:"op_id"`
	Outcome string `json:"outcome"`
	Reason  string `json:"reason,omitempty"`
}

func rejected(reason string) Result { return Result{Outcome: Rejected, Reason: reason} }

// later reports whether the change (at, op) wins over (than, thanOp). The op ID
// settles ties, so every order of arrival ends the same way.
func later(at int64, op string, than int64, thanOp string) bool {
	return cmp.Or(cmp.Compare(at, than), strings.Compare(op, thanOp)) > 0
}

// Apply performs one op from a device, once.
func (s *Service) Apply(ctx context.Context, device string, op Op) (Result, error) {
	hash := sha256.Sum256(op.Raw)
	if r, ok, err := s.seen(ctx, s.db.R, op.ID, hash[:]); ok || err != nil {
		return r, err
	}
	book, err := s.lib.Get(ctx, op.BookID)
	known := err == nil
	if err != nil && !errors.Is(err, library.ErrNotFound) {
		return Result{}, err
	}
	// Reading a book's file is slow, so it happens before the transaction.
	var refused string
	if known {
		var loc *locate.Locator
		highlight := false
		switch {
		case op.Locator != nil:
			loc = op.Locator
		case op.Highlight != nil:
			loc, highlight = &op.Highlight.Locator, op.Highlight.Kind == "highlight"
		}
		if loc != nil {
			switch {
			case loc.FileSHA256 != book.SHA256:
				refused = BadLocator
			default:
				out, ok := s.places.convert(ctx, book, *loc, highlight)
				if !ok {
					refused = BadLocator
				}
				*loc = out
			}
		}
	}
	var result Result
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		// Another request may have applied it in the meantime.
		r, ok, err := s.seen(ctx, tx, op.ID, hash[:])
		if ok || err != nil {
			result = r
			return err
		}
		switch {
		case !known:
			result = rejected(UnknownBook)
		case refused != "":
			result = rejected(refused)
		case op.Type == "position":
			result, err = s.position(ctx, tx, device, op)
		case op.Type == "status":
			result, err = s.status(ctx, tx, device, op)
		case op.Type == "highlight_put":
			result, err = s.put(ctx, tx, op)
		default:
			result, err = s.remove(ctx, tx, op)
		}
		if err != nil {
			return err
		}
		result.OpID = op.ID
		_, err = tx.ExecContext(ctx, "INSERT INTO ops (id, hash, outcome, reason, at) VALUES (?, ?, ?, ?, ?)",
			op.ID, hash[:], result.Outcome, result.Reason, s.now().UnixMilli())
		return err
	})
	return result, err
}

type querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// seen returns the answer an op got before.
func (s *Service) seen(ctx context.Context, q querier, id string, hash []byte) (Result, bool, error) {
	var old []byte
	r := Result{OpID: id}
	err := q.QueryRowContext(ctx, "SELECT hash, outcome, reason FROM ops WHERE id = ?", id).Scan(&old, &r.Outcome, &r.Reason)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Result{}, false, nil
	case err != nil:
		return Result{}, false, err
	case !slices.Equal(old, hash):
		return Result{OpID: id, Outcome: Rejected, Reason: IDInUse}, true, nil
	}
	return r, true, nil
}

// state is one row of reading.
type state struct {
	chosen           string
	chosenAt, readAt int64
	chosenOp, readOp string
	device, locator  sql.NullString
	total            sql.NullFloat64
}

// status works out what to show from the last choice and the last page turn.
func (s state) status() (string, int64) {
	switch {
	case s.readAt <= s.chosenAt && s.chosen != "":
		return s.chosen, s.chosenAt
	case s.chosen == statusFinished && s.total.Float64 > finishedShare:
		return statusFinished, s.chosenAt
	case s.readAt > 0:
		return statusReading, s.readAt
	}
	return "not_started", 0
}

const stateColumns = "coalesce(chosen, ''), chosen_at, chosen_op, read_at, read_op, device_id, total, locator"

func (s *state) fields() []any {
	return []any{&s.chosen, &s.chosenAt, &s.chosenOp, &s.readAt, &s.readOp, &s.device, &s.total, &s.locator}
}

func load(ctx context.Context, q querier, book string) (state, error) {
	var st state
	err := q.QueryRowContext(ctx, "SELECT "+stateColumns+" FROM reading WHERE book_id = ?", book).Scan(st.fields()...)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return st, err
}

func save(ctx context.Context, tx *sql.Tx, book string, st state) error {
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO reading
		(book_id, chosen, chosen_at, chosen_op, read_at, read_op, device_id, total, locator) VALUES (?,?,?,?,?,?,?,?,?)`,
		book, st.chosen, st.chosenAt, st.chosenOp, st.readAt, st.readOp, st.device, st.total, st.locator); err != nil {
		return err
	}
	return store.Touch(ctx, tx, "reading", book)
}

// record adds to the history, at most once in historyGap for page turns.
func record(ctx context.Context, tx *sql.Tx, book, device string, at int64, st state, always bool) error {
	status, _ := st.status()
	if !always {
		var near int
		err := tx.QueryRowContext(ctx, "SELECT count(*) FROM history WHERE book_id = ? AND device_id = ? AND at > ? AND at < ?",
			book, device, at-historyGap.Milliseconds(), at+historyGap.Milliseconds()).Scan(&near)
		if err != nil || near > 0 {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO history (book_id, device_id, at, status, total) VALUES (?,?,?,?,?)",
		book, device, at, status, st.total)
	return err
}

func (s *Service) position(ctx context.Context, tx *sql.Tx, device string, op Op) (Result, error) {
	st, err := load(ctx, tx, op.BookID)
	if err != nil {
		return Result{}, err
	}
	at := op.At.UnixMilli()
	if !later(at, op.ID, st.readAt, st.readOp) {
		return Result{Outcome: Superseded}, nil
	}
	loc, err := json.Marshal(op.Locator)
	if err != nil {
		return Result{}, err
	}
	was, _ := st.status()
	st.readAt, st.readOp = at, op.ID
	st.device = sql.NullString{String: device, Valid: true}
	st.locator = sql.NullString{String: string(loc), Valid: true}
	if op.Locator.Total != nil {
		st.total = sql.NullFloat64{Float64: *op.Locator.Total, Valid: true}
	}
	if err := save(ctx, tx, op.BookID, st); err != nil {
		return Result{}, err
	}
	now, _ := st.status()
	return Result{Outcome: Applied}, record(ctx, tx, op.BookID, device, at, st, was != now)
}

func (s *Service) status(ctx context.Context, tx *sql.Tx, device string, op Op) (Result, error) {
	st, err := load(ctx, tx, op.BookID)
	if err != nil {
		return Result{}, err
	}
	at := op.At.UnixMilli()
	if !later(at, op.ID, st.chosenAt, st.chosenOp) {
		return Result{Outcome: Superseded}, nil
	}
	was, _ := st.status()
	// The choice is kept even if a later page turn outranks it, so that the
	// result doesn't depend on which arrived first.
	st.chosen, st.chosenAt, st.chosenOp = op.Status, at, op.ID
	if err := save(ctx, tx, op.BookID, st); err != nil {
		return Result{}, err
	}
	if at < st.readAt {
		return Result{Outcome: Superseded}, nil
	}
	now, _ := st.status()
	if was == now {
		return Result{Outcome: Applied}, nil
	}
	return Result{Outcome: Applied}, record(ctx, tx, op.BookID, device, at, st, true)
}

// highlight row state
type mark struct {
	book, op, body string
	at             int64
	found, deleted bool
}

func loadMark(ctx context.Context, q querier, id string) (mark, error) {
	m := mark{found: true}
	var deleted sql.NullInt64
	err := q.QueryRowContext(ctx, "SELECT book_id, updated_at, op, deleted, body FROM highlights WHERE id = ?", id).
		Scan(&m.book, &m.at, &m.op, &deleted, &m.body)
	if errors.Is(err, sql.ErrNoRows) {
		return mark{}, nil
	}
	m.deleted = deleted.Valid
	return m, err
}

// clean makes a highlight safe to store (S-19).
func clean(h *Highlight) {
	if h.Note != nil {
		note := plain.Block(*h.Note, 10000)
		h.Note = &note
		if note == "" {
			h.Note = nil
		}
	}
	// KOReader has more colours and styles than Babel.
	if !slices.Contains([]string{"yellow", "green", "blue", "pink", "grey"}, h.Color) {
		h.Color = "yellow"
	}
	switch h.Style {
	case "underline", "strikeout":
		h.Style = "underline"
	default:
		h.Style = "highlight"
	}
	if t := h.Locator.Text; t != nil && utf8.RuneCountInString(t.Exact) > 0 {
		t.Before, t.Exact, t.After = plain.Quote(t.Before), plain.Quote(t.Exact), plain.Quote(t.After)
	}
}

func (s *Service) put(ctx context.Context, tx *sql.Tx, op Op) (Result, error) {
	h := *op.Highlight
	m, err := loadMark(ctx, tx, h.ID)
	if err != nil {
		return Result{}, err
	}
	if m.found && m.book != op.BookID {
		return rejected(IDInUse), nil
	}
	at := op.At.UnixMilli()
	if m.found && !later(at, op.ID, m.at, m.op) {
		return Result{Outcome: Superseded}, nil
	}
	clean(&h)
	body, err := json.Marshal(h)
	if err != nil {
		return Result{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO highlights (id, book_id, updated_at, op, deleted, body) VALUES (?,?,?,?,NULL,?)",
		h.ID, op.BookID, at, op.ID, string(body)); err != nil {
		return Result{}, err
	}
	return Result{Outcome: Applied}, store.Touch(ctx, tx, "highlight", h.ID)
}

func (s *Service) remove(ctx context.Context, tx *sql.Tx, op Op) (Result, error) {
	m, err := loadMark(ctx, tx, op.HighlightID)
	if err != nil {
		return Result{}, err
	}
	if !m.found || m.book != op.BookID {
		return rejected(UnknownHighlight), nil
	}
	at := op.At.UnixMilli()
	if !later(at, op.ID, m.at, m.op) {
		return Result{Outcome: Superseded}, nil
	}
	if _, err := tx.ExecContext(ctx, "UPDATE highlights SET updated_at = ?, op = ?, deleted = ? WHERE id = ?",
		at, op.ID, s.now().UnixMilli(), op.HighlightID); err != nil {
		return Result{}, err
	}
	return Result{Outcome: Applied}, store.Touch(ctx, tx, "highlight", op.HighlightID)
}

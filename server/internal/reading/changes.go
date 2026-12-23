package reading

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"babel/internal/library"
	"babel/internal/locate"
)

const (
	maxItems = 500
	// A page stops growing here; a long list of notes would otherwise make a
	// reply that a Kobo can't hold.
	maxBytes = 1 << 20
)

// ErrExpired means the server can't say what changed since a cursor, and the
// device has to start again.
var ErrExpired = errors.New("cursor expired")

// State is a book's reading state as devices see it.
type State struct {
	BookID   string          `json:"book_id"`
	Status   string          `json:"status"`
	StatusAt string          `json:"status_at"`
	ReadAt   string          `json:"read_at,omitempty"`
	DeviceID string          `json:"device_id,omitempty"`
	Locator  *locate.Locator `json:"locator,omitempty"`
}

// Mark is a changed or deleted highlight.
type Mark struct {
	ID        string     `json:"id"`
	BookID    string     `json:"book_id"`
	Deleted   bool       `json:"deleted"`
	UpdatedAt string     `json:"updated_at"`
	Highlight *Highlight `json:"highlight,omitempty"`
}

// Page is part of what changed.
type Page struct {
	Cursor  string
	More    bool
	Books   []library.Book // Deleted ones carry only an ID
	Reading []State
	Marks   []Mark
}

// Stamp is the form of every time in the API.
func Stamp(ms int64) string { return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000Z") }

// A cursor names this database, then how far the device has got in the books
// and in the reading data, and how much had been forgotten when it was made.
// The two positions are apart so that switching KOReader sync off and on again
// loses nothing.
type cursor struct{ books, reading int64 }

func (s *Service) setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.R.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (s *Service) epoch(ctx context.Context) (string, error) {
	v, err := s.setting(ctx, "cursor_epoch")
	if v != "" || err != nil {
		return v, err
	}
	if _, err := s.db.W.ExecContext(ctx, "INSERT OR IGNORE INTO settings (key, value) VALUES ('cursor_epoch', ?)", rand.Text()[:12]); err != nil {
		return "", err
	}
	return s.setting(ctx, "cursor_epoch")
}

// purged is the highest change that has been forgotten.
func (s *Service) purged(ctx context.Context) (int64, error) {
	v, err := s.setting(ctx, "purged_seq")
	n, _ := strconv.ParseInt(v, 10, 64)
	return n, err
}

func (s *Service) parseCursor(ctx context.Context, epoch, text string) (cursor, error) {
	if text == "" {
		return cursor{}, nil
	}
	parts := strings.Split(text, ".")
	if len(parts) != 4 || parts[0] != epoch {
		return cursor{}, ErrExpired
	}
	b, err1 := strconv.ParseInt(parts[1], 10, 64)
	r, err2 := strconv.ParseInt(parts[2], 10, 64)
	var last int64
	if err := s.db.R.QueryRowContext(ctx, "SELECT coalesce(max(seq), 0) FROM changes").Scan(&last); err != nil {
		return cursor{}, err
	}
	then, err3 := strconv.ParseInt(parts[3], 10, 64)
	forgotten, err := s.purged(ctx)
	if err != nil {
		return cursor{}, err
	}
	// Deletions forgotten since the cursor was made would be missed.
	if err1 != nil || err2 != nil || err3 != nil || b < 0 || r < 0 || b > last || r > last || (forgotten > then && r < forgotten) {
		return cursor{}, ErrExpired
	}
	return cursor{b, r}, nil
}

// Changes returns what is new since the cursor. Without reading, only books.
func (s *Service) Changes(ctx context.Context, since string, withReading bool) (Page, error) {
	p := Page{Books: []library.Book{}, Reading: []State{}, Marks: []Mark{}}
	epoch, err := s.epoch(ctx)
	if err != nil {
		return p, err
	}
	at, err := s.parseCursor(ctx, epoch, since)
	if err != nil {
		return p, err
	}
	readFrom := at.reading
	if !withReading {
		readFrom = 1<<63 - 1
	}
	type change struct {
		seq      int64
		kind, id string
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT seq, kind, id FROM changes
		WHERE (kind = 'book' AND seq > ?) OR (kind != 'book' AND seq > ?) ORDER BY seq LIMIT ?`,
		at.books, readFrom, maxItems+1)
	if err != nil {
		return p, err
	}
	var list []change
	for rows.Next() {
		var c change
		if err := rows.Scan(&c.seq, &c.kind, &c.id); err != nil {
			rows.Close()
			return p, err
		}
		list = append(list, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return p, err
	}
	if len(list) > maxItems {
		list, p.More = list[:maxItems], true
	}
	forgotten, err := s.purged(ctx)
	if err != nil {
		return p, err
	}
	size := 0
	for i, c := range list {
		if i > 0 && size > maxBytes {
			p.More = true
			break
		}
		switch c.kind {
		case "book":
			b, err := s.lib.Get(ctx, c.id)
			if errors.Is(err, library.ErrNotFound) {
				b, err = library.Book{ID: c.id, Deleted: true}, nil
			}
			if err != nil {
				return p, err
			}
			p.Books = append(p.Books, b)
			size += 500 + len(b.Description)
			at.books = c.seq
		case "reading":
			st, err := load(ctx, s.db.R, c.id)
			if err != nil {
				return p, err
			}
			out, err := st.public(c.id)
			if err != nil {
				return p, err
			}
			p.Reading = append(p.Reading, out)
			size += 300 + len(st.locator.String)
			at.reading = c.seq
		case "highlight":
			m, err := loadMark(ctx, s.db.R, c.id)
			if err != nil {
				return p, err
			}
			if m.found {
				out, err := m.public(c.id)
				if err != nil {
					return p, err
				}
				p.Marks = append(p.Marks, out)
				size += 200
				if !m.deleted {
					size += len(m.body)
				}
			}
			at.reading = c.seq
		}
	}
	p.Cursor = fmt.Sprintf("%s.%d.%d.%d", epoch, at.books, at.reading, forgotten)
	return p, nil
}

func (s state) public(book string) (State, error) {
	status, at := s.status()
	out := State{BookID: book, Status: status, StatusAt: Stamp(at), DeviceID: s.device.String}
	if s.readAt > 0 {
		out.ReadAt = Stamp(s.readAt)
	}
	if s.locator.Valid {
		out.Locator = &locate.Locator{}
		if err := json.Unmarshal([]byte(s.locator.String), out.Locator); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (m mark) public(id string) (Mark, error) {
	out := Mark{ID: id, BookID: m.book, Deleted: m.deleted, UpdatedAt: Stamp(m.at)}
	if m.deleted {
		return out, nil
	}
	out.Highlight = &Highlight{}
	return out, json.Unmarshal([]byte(m.body), out.Highlight)
}

// Purge forgets op results and deleted highlights after 90 days (S-22).
func (s *Service) Purge(ctx context.Context) error {
	before := s.now().Add(-forget).UnixMilli()
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM ops WHERE at < ?", before); err != nil {
			return err
		}
		var last sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT max(seq) FROM changes WHERE kind = 'highlight'
			AND id IN (SELECT id FROM highlights WHERE deleted < ?)`, before).Scan(&last); err != nil || !last.Valid {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('purged_seq', ?1)
			ON CONFLICT (key) DO UPDATE SET value = max(CAST(value AS INTEGER), ?1)`, last.Int64); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM changes WHERE kind = 'highlight' AND id IN (SELECT id FROM highlights WHERE deleted < ?)", before); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM highlights WHERE deleted < ?", before)
		return err
	})
}

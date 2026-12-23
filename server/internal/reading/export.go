package reading

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
)

// Entry is one line of the reading history.
type Entry struct {
	BookID  string   `json:"book_id"`
	Title   string   `json:"title"`
	Authors []string `json:"authors"`
	At      string   `json:"at"`
	Device  string   `json:"device"`
	Status  string   `json:"status"`
	Total   *float64 `json:"total_progression"`
}

// History returns every entry, oldest first. Removed books keep theirs.
func (s *Service) History(ctx context.Context) ([]Entry, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT h.book_id, coalesce(b.title, ''), coalesce(b.authors, '[]'),
		h.at, coalesce(d.name, ''), h.status, h.total
		FROM history h LEFT JOIN books b ON b.id = h.book_id LEFT JOIN devices d ON d.id = h.device_id
		ORDER BY h.at, h.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		var authors string
		var at int64
		var total sql.NullFloat64
		if err := rows.Scan(&e.BookID, &e.Title, &authors, &at, &e.Device, &e.Status, &total); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(authors), &e.Authors); err != nil {
			return nil, err
		}
		e.At = Stamp(at)
		if total.Valid {
			e.Total = &total.Float64
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Notes is one book's highlights.
type Notes struct {
	BookID, Title string
	Markdown      []byte
}

// escape keeps text from a book or a note from becoming Markdown or HTML, so
// it can't add links, pictures or scripts. Every ASCII punctuation mark may be
// escaped with a backslash, which also stops bare addresses becoming links.
func escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 128 && strings.ContainsRune("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// quoted writes text as a block quote, line by line.
func quoted(b *strings.Builder, s string) {
	for line := range strings.SplitSeq(s, "\n") {
		b.WriteString("> " + escape(strings.TrimSpace(line)) + "\n")
	}
}

// Highlights calls write for each book that has any, in reading order.
func (s *Service) Highlights(ctx context.Context, write func(Notes) error) error {
	rows, err := s.db.R.QueryContext(ctx, `SELECT h.book_id, b.title, b.authors, h.body
		FROM highlights h JOIN books b ON b.id = h.book_id WHERE h.deleted IS NULL
		ORDER BY h.book_id, json_extract(h.body, '$.locator.spine_index'),
		coalesce(json_extract(h.body, '$.locator.progression'), json_extract(h.body, '$.locator.total_progression')), h.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var notes Notes
	var text strings.Builder
	flush := func() error {
		if notes.BookID == "" {
			return nil
		}
		notes.Markdown = []byte(text.String())
		text.Reset()
		return write(notes)
	}
	for rows.Next() {
		var id, title, authors, body string
		if err := rows.Scan(&id, &title, &authors, &body); err != nil {
			return err
		}
		var h Highlight
		if err := json.Unmarshal([]byte(body), &h); err != nil {
			return err
		}
		if id != notes.BookID {
			if err := flush(); err != nil {
				return err
			}
			notes = Notes{BookID: id, Title: title}
			var names []string
			if err := json.Unmarshal([]byte(authors), &names); err != nil {
				return err
			}
			text.WriteString("# " + escape(title) + "\n\n")
			if len(names) > 0 {
				text.WriteString(escape(strings.Join(names, ", ")) + "\n\n")
			}
		}
		exact := ""
		if h.Locator.Text != nil {
			exact = h.Locator.Text.Exact
		}
		switch {
		case h.Kind == "bookmark":
			text.WriteString("**Bookmark**")
			if h.Locator.Total != nil {
				text.WriteString(" at " + percent(*h.Locator.Total))
			}
			text.WriteString("\n")
		case exact != "":
			quoted(&text, exact)
		}
		if h.Note != nil {
			text.WriteString("\n")
			for line := range strings.SplitSeq(*h.Note, "\n") {
				text.WriteString(escape(strings.TrimSpace(line)) + "\\\n")
			}
		}
		text.WriteString("\n")
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return flush()
}

func percent(v float64) string { return strconv.Itoa(int(v*100+0.5)) + "%" }

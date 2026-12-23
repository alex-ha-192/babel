package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"babel/internal/auth"
	"babel/internal/covers"
	"babel/internal/store"
)

// Book states.
const (
	Finding = "finding_details"
	Ready   = "ready"
)

func (l *Library) wake() {
	select {
	case l.added <- struct{}{}:
	default:
	}
}

// Added is signalled when there may be books waiting for details.
func (l *Library) Added() <-chan struct{} { return l.added }

// Waiting returns the oldest book still without its details.
func (l *Library) Waiting(ctx context.Context) (Book, error) {
	return scan(l.db.R.QueryRowContext(ctx,
		"SELECT "+columns+" FROM books WHERE state = ? AND deleted IS NULL ORDER BY added, id LIMIT 1", Finding))
}

// EmbeddedCover returns the picture inside the book, or nil.
func (l *Library) EmbeddedCover(ctx context.Context, id string) ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, f, err := l.File(ctx, id)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	checked, err := l.inspect(ctx, f, b.Size)
	if err != nil || checked.Cover == "" {
		return nil, nil
	}
	data, err := checked.Open(checked.Cover, covers.MaxBytes)
	if err != nil {
		return nil, nil
	}
	return data, nil
}

// Found is what a lookup learned. Zero values leave the book's own.
type Found struct {
	Year        int
	Language    string
	Description string
	ISBN        string
	Title       string
	Authors     []string
}

// Apply stores details from outside. With fill, only gaps are filled and
// nothing the owner edited is touched; otherwise the owner chose these.
func (l *Library) Apply(ctx context.Context, id string, f Found, fill bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, err := l.Get(ctx, id)
	if err != nil || (fill && b.Edited) {
		return err
	}
	take := func(current *string, found string) {
		if found != "" && (!fill || *current == "") {
			*current = found
		}
	}
	if !fill {
		take(&b.Title, f.Title)
		if len(f.Authors) > 0 {
			b.Authors = f.Authors
		}
	}
	take(&b.Language, f.Language)
	take(&b.Description, f.Description)
	take(&b.ISBN, f.ISBN)
	if f.Year != 0 && (!fill || b.Year == 0) {
		b.Year = f.Year
	}
	authors, err := json.Marshal(b.Authors)
	if err != nil {
		return err
	}
	edited := 0
	if !fill || b.Edited {
		edited = 1
	}
	return l.change(ctx, id, "UPDATE books SET title = ?, authors = ?, sort_title = ?, year = ?, language = ?, description = ?, isbn = ?, edited = ? WHERE id = ?",
		b.Title, string(authors), sortTitle(b.Title), null(b.Year), null(b.Language), null(b.Description), null(b.ISBN), edited, id)
}

// BeginDetails records that work on a book is starting, and returns how often
// it had been started before.
func (l *Library) BeginDetails(ctx context.Context, id string) (int, error) {
	var n int
	err := l.db.W.QueryRowContext(ctx, "UPDATE books SET attempts = attempts + 1 WHERE id = ? RETURNING attempts - 1", id).Scan(&n)
	return n, err
}

// MarkReady ends the lookup, whether or not anything was found.
func (l *Library) MarkReady(ctx context.Context, id string) error {
	return l.change(ctx, id, "UPDATE books SET state = ? WHERE id = ?", Ready, id)
}

func coverPath(id string, version int, variant string) string {
	return fmt.Sprintf("covers/%s/%d-%s.jpg", id, version, variant)
}

// SetCover stores new variants. A cover the owner chose (own) is kept against
// later automatic ones.
func (l *Library) SetCover(ctx context.Context, id string, variants map[string][]byte, own bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, err := l.Get(ctx, id)
	if err != nil {
		return err
	}
	var isOwn bool
	if err := l.db.R.QueryRowContext(ctx, "SELECT cover_own FROM books WHERE id = ?", id).Scan(&isOwn); err != nil {
		return err
	}
	if isOwn && !own {
		return nil
	}
	version := b.CoverVersion + 1
	if err := l.data.MkdirAll("covers/"+id, 0o700); err != nil {
		return err
	}
	for name, data := range variants {
		f, err := l.data.Create(coverPath(id, version, name))
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	err = l.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE books SET cover_version = ?, cover_own = ? WHERE id = ?", version, own, id); err != nil {
			return err
		}
		return store.Touch(ctx, tx, "book", id)
	})
	if err != nil {
		return err
	}
	for name := range variants {
		l.data.Remove(coverPath(id, b.CoverVersion, name))
	}
	return nil
}

// Cover returns one variant of a book's cover.
func (l *Library) Cover(ctx context.Context, id, variant string) ([]byte, int, error) {
	if _, ok := covers.Variants[variant]; !ok || len(id) != len(auth.NewID()) {
		return nil, 0, ErrNotFound
	}
	b, err := l.Get(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	f, err := l.data.Open(coverPath(id, b.CoverVersion, variant))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, covers.MaxBytes))
	return data, b.CoverVersion, err
}

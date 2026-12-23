// Package details finds the details and cover of new books, one at a time.
package details

import (
	"context"
	"crypto/rand"
	"errors"
	"image"
	"log/slog"
	"strings"
	"sync"
	"time"

	"babel/internal/covers"
	"babel/internal/library"
	"babel/internal/meta"
	"babel/internal/plain"
)

const (
	// ownCoverHeight is how tall a book's own picture must be to win.
	ownCoverHeight = 600
	matchLife      = time.Hour
	maxMatches     = 240
)

var ErrNoMatch = errors.New("unknown or expired match")

type match struct {
	book    string
	result  meta.Result
	expires time.Time
}

// Finder does the lookups. A nil client means they are switched off.
type Finder struct {
	lib    *library.Library
	client *meta.Client

	// pictures are decoded one at a time, to bound memory.
	pictures sync.Mutex
	mu       sync.Mutex
	matches  map[string]match
}

// New returns a finder.
func New(lib *library.Library, client *meta.Client) *Finder {
	return &Finder{lib: lib, client: client, matches: map[string]match{}}
}

// Run works through waiting books until ctx ends.
func (f *Finder) Run(ctx context.Context) {
	for {
		f.Drain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-f.lib.Added():
		case <-time.After(5 * time.Minute):
		}
	}
}

// Drain handles every waiting book.
func (f *Finder) Drain(ctx context.Context) {
	last := ""
	for ctx.Err() == nil {
		b, err := f.lib.Waiting(ctx)
		if err != nil {
			if !errors.Is(err, library.ErrNotFound) && ctx.Err() == nil {
				slog.Error("looking for new books failed", "error", plain.Cause(err))
			}
			return
		}
		if b.ID == last {
			return // it could not be marked; try again later
		}
		last = b.ID
		f.one(ctx, b)
		if ctx.Err() != nil {
			return
		}
		if err := f.lib.MarkReady(ctx, b.ID); err != nil {
			slog.Error("finishing a book failed", "error", plain.Cause(err))
			return
		}
	}
}

func (f *Finder) one(ctx context.Context, b library.Book) {
	defer func() {
		if recover() != nil {
			slog.Error("finding details crashed for one book")
		}
	}()
	// Written down before anything is decoded: if this book stops the server,
	// the next start gives it a drawn cover and moves on.
	before, err := f.lib.BeginDetails(ctx, b.ID)
	if err != nil {
		slog.Error("starting on a book failed", "error", plain.Cause(err))
		return
	}
	if before > 0 {
		f.pictures.Lock()
		defer f.pictures.Unlock()
		if err := f.draw(ctx, b); err != nil {
			slog.Error("making a cover failed", "error", plain.Cause(err))
		}
		return
	}
	var found *meta.Result
	if f.client != nil {
		var err error
		if found, err = f.client.Find(ctx, b.Title, b.Authors, b.ISBN); err != nil {
			slog.Warn("metadata source not reachable", "error", err)
		}
	}
	if found != nil {
		// The book's own title and authors stay; the source fills gaps.
		err := f.lib.Apply(ctx, b.ID, library.Found{Year: found.Year, Language: found.Language,
			ISBN: found.ISBN, Description: f.client.Description(ctx, *found)}, true)
		if err != nil {
			slog.Error("saving details failed", "error", plain.Cause(err))
		}
	}
	if err := f.cover(ctx, b, found); err != nil {
		slog.Error("making a cover failed", "error", plain.Cause(err))
	}
}

// cover picks the book's own picture if it is large enough, else the found
// one, else the small own one, else draws one. Only one is ever decoded at a
// time.
func (f *Finder) cover(ctx context.Context, b library.Book, found *meta.Result) error {
	own, err := f.lib.EmbeddedCover(ctx, b.ID)
	if err != nil {
		return err
	}
	choices := [][]byte{own}
	if covers.Height(own) < ownCoverHeight && found != nil && found.HasCover() {
		if remote, err := f.client.Cover(ctx, *found); err == nil {
			choices = [][]byte{remote, own}
		}
	}
	f.pictures.Lock()
	defer f.pictures.Unlock()
	for _, data := range choices {
		if img, err := covers.Decode(data); err == nil {
			return f.store(ctx, b.ID, img)
		}
	}
	return f.draw(ctx, b)
}

// draw makes a cover without reading any picture.
func (f *Finder) draw(ctx context.Context, b library.Book) error {
	img, err := covers.Draw(b.Title, strings.Join(b.Authors, ", "))
	if err != nil {
		return err
	}
	return f.store(ctx, b.ID, img)
}

func (f *Finder) store(ctx context.Context, id string, img image.Image) error {
	variants, err := covers.All(img)
	if err != nil {
		return err
	}
	return f.lib.SetCover(ctx, id, variants, false)
}

// SetCover stores a picture the owner sent.
func (f *Finder) SetCover(ctx context.Context, id string, data []byte) error {
	f.pictures.Lock()
	defer f.pictures.Unlock()
	img, err := covers.Decode(data)
	if err != nil {
		return err
	}
	variants, err := covers.All(img)
	if err != nil {
		return err
	}
	return f.lib.SetCover(ctx, id, variants, true)
}

// Suggestion is one match the owner can choose.
type Suggestion struct {
	ID string
	meta.Result
}

// Matches searches for a book. With no query it uses the title and author.
func (f *Finder) Matches(ctx context.Context, id, query string) ([]Suggestion, error) {
	b, err := f.lib.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	out := []Suggestion{}
	if f.client == nil {
		return out, nil
	}
	if query == "" {
		query = b.Title
		if len(b.Authors) > 0 {
			query += " " + b.Authors[0]
		}
	}
	results, err := f.client.Search(ctx, query)
	if err != nil {
		slog.Warn("metadata source not reachable", "error", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	for k, m := range f.matches {
		if now.After(m.expires) || len(f.matches) > maxMatches {
			delete(f.matches, k)
		}
	}
	for _, r := range results {
		key := rand.Text()
		f.matches[key] = match{id, r, now.Add(matchLife)}
		out = append(out, Suggestion{key, r})
	}
	return out, nil
}

func (f *Finder) match(id string) (match, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.matches[id]
	if !ok || time.Now().After(m.expires) {
		return match{}, ErrNoMatch
	}
	return m, nil
}

// Preview returns a small re-encoded picture for a suggestion.
func (f *Finder) Preview(ctx context.Context, matchID string) ([]byte, error) {
	m, err := f.match(matchID)
	if err != nil || f.client == nil || !m.result.HasCover() {
		return nil, ErrNoMatch
	}
	data, err := f.client.Cover(ctx, m.result)
	if err != nil {
		return nil, ErrNoMatch
	}
	f.pictures.Lock()
	defer f.pictures.Unlock()
	img, err := covers.Decode(data)
	if err != nil {
		return nil, ErrNoMatch
	}
	v := covers.Variants["small"]
	return covers.Fit(img, v.W, v.H, false)
}

// Use applies a suggestion's details and cover to its book.
func (f *Finder) Use(ctx context.Context, bookID, matchID string) error {
	m, err := f.match(matchID)
	if err != nil || m.book != bookID || f.client == nil {
		return ErrNoMatch
	}
	r := m.result
	err = f.lib.Apply(ctx, bookID, library.Found{Title: r.Title, Authors: r.Authors, Year: r.Year,
		Language: r.Language, ISBN: r.ISBN, Description: f.client.Description(ctx, r)}, false)
	if err != nil {
		return err
	}
	if r.HasCover() {
		if data, err := f.client.Cover(ctx, r); err == nil {
			if err := f.SetCover(ctx, bookID, data); err != nil && !errors.Is(err, covers.ErrBadImage) {
				return err
			}
		}
	}
	return nil
}

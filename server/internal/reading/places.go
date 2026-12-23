package reading

import (
	"context"
	"log/slog"
	"slices"
	"sync"

	"babel/internal/epub"
	"babel/internal/library"
	"babel/internal/locate"
)

const (
	// Parsed chapters are kept up to this much text, about 100 MB of memory.
	cacheRunes = 3 << 20
	cacheCount = 16
	// A book with more markup than this gets no share-of-the-book figure.
	maxMeasured = 64 << 20
)

// places opens books for locate. It works on one book at a time, so that
// conversion has a bounded cost in memory.
type places struct {
	lib *library.Library

	mu      sync.Mutex
	cache   []cached // most recently used first
	lengths map[string][]int
}

type cached struct {
	sum     string
	index   int
	chapter *locate.Chapter
}

type openBook struct {
	p     *places
	ctx   context.Context
	sum   string
	book  *epub.Book
	spine []string
}

// convert fills in a locator for the book, or returns it marked approximate if
// the file can't be read.
func (p *places) convert(ctx context.Context, b library.Book, in locate.Locator, highlight bool) (out locate.Locator, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out = in
	out.Precision = locate.Approximate
	// A crash on one book must not take the server with it (S-27).
	defer func() {
		if recover() != nil {
			slog.Error("converting a position crashed")
		}
	}()
	_, f, err := p.lib.File(ctx, b.ID)
	if err != nil {
		return out, true
	}
	defer f.Close()
	book, err := epub.Reopen(ctx, f, b.Size)
	if err != nil {
		return out, true
	}
	o := &openBook{p: p, ctx: ctx, sum: b.SHA256, book: book}
	// The engine only counts entries the manifest names.
	o.spine = slices.DeleteFunc(slices.Clone(book.Spine), func(s string) bool { return s == "" })
	if in.SpineIndex >= len(o.spine) {
		return out, false
	}
	return locate.Convert(o, in, highlight), true
}

func (b *openBook) SHA256() string  { return b.sum }
func (b *openBook) Spine() []string { return b.spine }

func (b *openBook) Chapter(i int) (*locate.Chapter, error) {
	for n, c := range b.p.cache {
		if c.sum == b.sum && c.index == i {
			b.p.cache = slices.Insert(slices.Delete(b.p.cache, n, n+1), 0, c)
			return c.chapter, nil
		}
	}
	data, err := b.book.Open(b.spine[i], locate.MaxChapter)
	if err != nil {
		return nil, err
	}
	chapter, err := locate.Parse(data)
	if err != nil {
		return nil, err
	}
	b.p.cache = slices.Insert(b.p.cache, 0, cached{b.sum, i, chapter})
	total := 0
	for n, c := range b.p.cache {
		total += c.chapter.Len()
		if n > 0 && (n >= cacheCount || total > cacheRunes) {
			b.p.cache = slices.Delete(b.p.cache, n, len(b.p.cache))
			break
		}
	}
	return chapter, nil
}

// Lengths reads every chapter once and remembers only how long each is.
func (b *openBook) Lengths() []int {
	if l, ok := b.p.lengths[b.sum]; ok {
		return l
	}
	out := make([]int, len(b.spine))
	read := 0
	for i, name := range b.spine {
		if b.ctx.Err() != nil {
			return nil
		}
		data, err := b.book.Open(name, locate.MaxChapter)
		if err != nil {
			continue
		}
		if read += len(data); read > maxMeasured {
			out = nil
			break
		}
		if c, err := locate.Parse(data); err == nil {
			out[i] = c.Len()
		}
	}
	if len(b.p.lengths) >= 1000 || b.p.lengths == nil {
		b.p.lengths = map[string][]int{}
	}
	b.p.lengths[b.sum] = out
	return out
}

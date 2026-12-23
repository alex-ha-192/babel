package library

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"slices"
	"strings"

	"babel/internal/epub"
	"babel/internal/plain"
)

const maxFiles = 50_000

func isBook(name string) bool {
	n := strings.ToLower(name)
	return strings.HasSuffix(n, ".epub") || strings.HasSuffix(n, ".kepub")
}

type found struct{ size, mtime int64 }

// walk lists the book files. Links and hidden entries are skipped.
func (l *Library) walk(ctx context.Context) (map[string]found, []string, error) {
	out := map[string]found{}
	var unread []string
	err := fs.WalkDir(l.books.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			// Skip it, and remember not to treat its books as deleted.
			if p != "." && d != nil && d.IsDir() {
				slog.Warn("a folder in the books folder could not be read", "error", plain.Cause(err))
				unread = append(unread, p+"/")
				return fs.SkipDir
			}
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if p != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !isBook(p) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if len(out) >= maxFiles {
			return errors.New("too many files in the books folder")
		}
		out[p] = found{info.Size(), info.ModTime().UnixNano()}
		return nil
	})
	return out, unread, err
}

func (l *Library) all(ctx context.Context) ([]Book, error) {
	rows, err := l.db.R.QueryContext(ctx, "SELECT "+columns+" FROM books")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Book
	for rows.Next() {
		b, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// Scan brings the records in line with the books folder. Only files whose size
// or time changed are read again.
func (l *Library) Scan(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	files, unread, err := l.walk(ctx)
	if err != nil {
		return err
	}
	books, err := l.all(ctx)
	if err != nil {
		return err
	}
	byPath := map[string]Book{}
	for _, b := range books {
		if !b.Deleted {
			byPath[b.Path] = b
		}
	}
	rejected := map[string]found{}
	rows, err := l.db.R.QueryContext(ctx, "SELECT path, size, mtime FROM rejected")
	if err != nil {
		return err
	}
	for rows.Next() {
		var p string
		var f found
		if err := rows.Scan(&p, &f.size, &f.mtime); err != nil {
			rows.Close()
			return err
		}
		rejected[p] = f
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for p := range rejected {
		if _, ok := files[p]; !ok {
			if _, err := l.db.W.ExecContext(ctx, "DELETE FROM rejected WHERE path = ?", p); err != nil {
				return err
			}
		}
	}
	for p, f := range files {
		if b, ok := byPath[p]; ok && b.Size == f.size && b.MTime == f.mtime {
			continue
		}
		if r, ok := rejected[p]; ok && r == f {
			continue
		}
		if err := l.take(ctx, p, f, byPath, files); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// The path is not logged: it usually holds the title.
			slog.Warn("a file in the books folder could not be read", "error", plain.Cause(err))
		}
	}
	// An empty folder is more likely an unmounted disk than a cleared library.
	if len(files) == 0 {
		return nil
	}
	books, err = l.all(ctx)
	if err != nil {
		return err
	}
	for _, b := range books {
		hidden := slices.ContainsFunc(unread, func(dir string) bool { return strings.HasPrefix(b.Path, dir) })
		if _, ok := files[b.Path]; !b.Deleted && !ok && !hidden {
			if err := l.change(ctx, b.ID, "UPDATE books SET deleted = ? WHERE id = ?", l.now().UnixMilli(), b.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// take looks at one new or changed file.
func (l *Library) take(ctx context.Context, p string, f found, byPath map[string]Book, files map[string]found) error {
	file, err := l.books.Open(p)
	if err != nil {
		return err
	}
	defer file.Close()
	reject := func(code string) error {
		_, err := l.db.W.ExecContext(ctx,
			"INSERT INTO rejected (path, size, mtime, code) VALUES (?, ?, ?, ?) ON CONFLICT (path) DO UPDATE SET size = excluded.size, mtime = excluded.mtime, code = excluded.code",
			p, f.size, f.mtime, code)
		return err
	}
	if f.size > MaxUpload {
		return reject(epub.TooLarge)
	}
	sum, err := hashFile(io.LimitReader(file, MaxUpload+1))
	if err != nil {
		return err
	}
	accept := func() error {
		_, err := l.db.W.ExecContext(ctx, "DELETE FROM rejected WHERE path = ?", p)
		return err
	}
	old, err := l.bySum(ctx, sum)
	switch {
	case err == nil:
		// The same bytes: unchanged, moved, restored, or a second copy.
		if old.Path != p && !old.Deleted {
			if _, stillThere := files[old.Path]; stillThere {
				return accept()
			}
		}
		if old.Deleted {
			if _, err := l.revive(ctx, old, p, f.mtime); err != nil {
				return err
			}
		} else if err := l.change(ctx, old.ID, "UPDATE books SET path = ?, mtime = ?, size = ? WHERE id = ?", p, f.mtime, f.size, old.ID); err != nil {
			return err
		}
		return accept()
	case !errors.Is(err, ErrNotFound):
		return err
	}
	checked, err := l.inspect(ctx, file, f.size)
	var refused *epub.Error
	if errors.As(err, &refused) {
		// Never offer bytes that failed, even where a good book used to be.
		if prior, ok := byPath[p]; ok {
			if err := l.change(ctx, prior.ID, "UPDATE books SET deleted = ? WHERE id = ?", l.now().UnixMilli(), prior.ID); err != nil {
				return err
			}
		}
		return reject(refused.Code)
	}
	if err != nil {
		return err
	}
	b := record(checked, p, sum, f.size)
	b.Path, b.MTime = p, f.mtime
	if prior, ok := byPath[p]; ok {
		// New content at a known path keeps the book and its ID.
		err = l.change(ctx, prior.ID, "UPDATE books SET sha256 = ?, size = ?, mtime = ?, format = ?, state = 'finding_details', attempts = 0 WHERE id = ?",
			sum, f.size, f.mtime, b.Format, prior.ID)
	} else {
		err = l.insert(ctx, &b)
	}
	if err != nil {
		return err
	}
	l.wake()
	return accept()
}

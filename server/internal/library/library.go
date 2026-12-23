// Package library keeps the books: the files under /books and their records.
package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"babel/internal/auth"
	"babel/internal/epub"
	"babel/internal/plain"
	"babel/internal/store"
)

const (
	// MaxUpload is the largest book accepted (S-13).
	MaxUpload = 200 << 20
	// FreeReserve stays free on disk.
	FreeReserve = 1 << 30
	// checkLimit bounds the time spent on one book (S-27).
	checkLimit = 60 * time.Second
	trashDays  = 30 * 24 * time.Hour
	tmpPrefix  = ".babel-tmp-"
)

var ErrNotFound = errors.New("no such book")

// Duplicate is returned when the same bytes are already in the library.
type Duplicate struct{ ID string }

func (Duplicate) Error() string { return "duplicate book" }

// Book is one record.
type Book struct {
	ID, State, Title, SortTitle string
	Authors                     []string
	Year                        int // 0 if unknown
	Language, Description, ISBN string
	Added                       time.Time
	CoverVersion                int
	Edited                      bool
	SHA256, Format, Path        string
	Size, MTime                 int64
	Deleted                     bool
}

// Library owns both folders. All file access goes through os.Root, so a link
// can't lead outside them (S-17).
type Library struct {
	db    *store.DB
	books *os.Root
	data  *os.Root
	now   func() time.Time
	// one import, scan or removal at a time (S-27)
	mu sync.Mutex
	// added is signalled when a book is waiting for its details.
	added chan struct{}
	// check is replaced in tests.
	check func(context.Context, io.ReaderAt, int64) (*epub.Book, error)
}

// Open prepares the folders.
func Open(db *store.DB, booksDir, dataDir string, now func() time.Time) (*Library, error) {
	if now == nil {
		now = time.Now
	}
	for _, d := range []string{booksDir, dataDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	books, err := os.OpenRoot(booksDir)
	if err != nil {
		return nil, err
	}
	data, err := os.OpenRoot(dataDir)
	if err != nil {
		return nil, err
	}
	l := &Library{db: db, books: books, data: data, now: now, check: epub.Check, added: make(chan struct{}, 1)}
	for _, d := range []string{"incoming", "trash", "covers"} {
		if err := data.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	// Whatever is still in incoming belongs to a request that never finished.
	leftovers, err := fs.ReadDir(data.FS(), "incoming")
	if err != nil {
		return nil, err
	}
	for _, e := range leftovers {
		data.Remove("incoming/" + e.Name())
	}
	return l, nil
}

// Close releases the folders.
func (l *Library) Close() {
	l.books.Close()
	l.data.Close()
}

// inspect runs the checks, turning a panic into a refusal of this book only.
func (l *Library) inspect(ctx context.Context, f *os.File, size int64) (b *epub.Book, err error) {
	ctx, cancel := context.WithTimeout(ctx, checkLimit)
	defer cancel()
	defer func() {
		if recover() != nil {
			slog.Error("a book crashed the reader and was refused")
			b, err = nil, &epub.Error{Code: epub.NotEPUB, Reason: "could not be read"}
		}
	}()
	b, err = l.check(ctx, f, size)
	if errors.Is(err, context.DeadlineExceeded) {
		err = &epub.Error{Code: epub.TooComplex, Reason: "took too long to check"}
	}
	return b, err
}

var reserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true}

func init() {
	for i := range 10 {
		reserved["COM"+strconv.Itoa(i)] = true
		reserved["LPT"+strconv.Itoa(i)] = true
	}
}

// fileName makes one path component from text that came from a book.
func fileName(s, fallback string) string {
	s = plain.Line(s, 200)
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	for len(s) > 100 {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	s = strings.Trim(s, " .")
	if s == "" {
		return fallback
	}
	stem, _, _ := strings.Cut(s, ".")
	if reserved[strings.ToUpper(strings.TrimSpace(stem))] {
		s = "_" + s
	}
	return s
}

func sortTitle(t string) string {
	s := strings.ToLower(t)
	for _, a := range []string{"the ", "a ", "an "} {
		if r, ok := strings.CutPrefix(s, a); ok && r != "" {
			return r
		}
	}
	return s
}

func extension(format string) string {
	if format == "kepub" {
		return ".kepub.epub"
	}
	return ".epub"
}

// titleFromName is the last resort for a book without a title.
func titleFromName(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	lower := strings.ToLower(name)
	for _, ext := range []string{".kepub.epub", ".epub", ".kepub"} {
		if strings.HasSuffix(lower, ext) {
			name = name[:len(name)-len(ext)]
			break
		}
	}
	if t := plain.Line(name, 512); t != "" && t != "." && t != "/" {
		return t
	}
	return "Untitled"
}

func formatOf(name string, b *epub.Book) string {
	n := strings.ToLower(name)
	if b.KEPUB || strings.HasSuffix(n, ".kepub.epub") || strings.HasSuffix(n, ".kepub") {
		return "kepub"
	}
	return "epub"
}

// NewUpload creates an empty file to stream an upload into. The caller removes
// it with Discard.
func (l *Library) NewUpload() (*os.File, string, error) {
	name := "incoming/" + auth.NewID()
	f, err := l.data.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	return f, name, err
}

// Discard removes an upload.
func (l *Library) Discard(f *os.File, name string) {
	f.Close()
	l.data.Remove(name)
}

// copyInto writes src to dst inside the books folder without ever leaving a
// half-written file under its final name. The two folders may be on different
// file systems, so this copies, syncs and renames.
func copyInto(root *os.Root, dst string, src io.Reader) error {
	if err := root.MkdirAll(path.Dir(dst), 0o750); err != nil {
		return err
	}
	tmp := path.Join(path.Dir(dst), tmpPrefix+auth.NewID())
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = io.Copy(f, src)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return root.Rename(tmp, dst)
}

func (l *Library) freePath(author, title, format string) (string, error) {
	dir := fileName(author, "Unknown")
	base := fileName(title, "Untitled")
	for i := 1; i < 1000; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s (%d)", base, i)
		}
		p := dir + "/" + name + extension(format)
		_, err := l.books.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return p, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", errors.New("too many books with one name")
}

func record(b *epub.Book, originalName, sum string, size int64) Book {
	out := Book{Title: b.Meta.Title, Authors: b.Meta.Authors, Year: b.Meta.Year, Language: b.Meta.Language,
		Description: b.Meta.Description, ISBN: b.Meta.ISBN, SHA256: sum, Size: size, Format: formatOf(originalName, b)}
	if out.Title == "" {
		out.Title = titleFromName(originalName)
	}
	return out
}

// Import checks an uploaded file and adds it. f is positioned anywhere; sum is
// the SHA-256 of its contents.
func (l *Library) Import(ctx context.Context, f *os.File, size int64, sum, originalName string) (Book, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	old, err := l.bySum(ctx, sum)
	if err == nil && !old.Deleted {
		return Book{}, Duplicate{old.ID}
	} else if err != nil && !errors.Is(err, ErrNotFound) {
		return Book{}, err
	}
	checked, err := l.inspect(ctx, f, size)
	if err != nil {
		return Book{}, err
	}
	b := record(checked, originalName, sum, size)
	author := ""
	if len(b.Authors) > 0 {
		author = b.Authors[0]
	}
	if b.Path, err = l.freePath(author, b.Title, b.Format); err != nil {
		return Book{}, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return Book{}, err
	}
	if err := copyInto(l.books, b.Path, f); err != nil {
		return Book{}, err
	}
	info, err := l.books.Stat(b.Path)
	if err != nil {
		return Book{}, err
	}
	b.MTime = info.ModTime().UnixNano()
	if old.ID != "" {
		return l.revive(ctx, old, b.Path, b.MTime)
	}
	if err := l.insert(ctx, &b); err != nil {
		l.books.Remove(b.Path)
		return Book{}, err
	}
	return b, nil
}

const columns = "id, state, title, authors, sort_title, year, language, description, isbn, added, cover_version, edited, sha256, size, format, path, mtime, deleted"

func scan(row interface{ Scan(...any) error }) (Book, error) {
	var b Book
	var authors string
	var year, added, deleted sql.NullInt64
	var lang, desc, isbn sql.NullString
	err := row.Scan(&b.ID, &b.State, &b.Title, &authors, &b.SortTitle, &year, &lang, &desc, &isbn, &added,
		&b.CoverVersion, &b.Edited, &b.SHA256, &b.Size, &b.Format, &b.Path, &b.MTime, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	if err != nil {
		return b, err
	}
	b.Year, b.Language, b.Description, b.ISBN = int(year.Int64), lang.String, desc.String, isbn.String
	b.Added, b.Deleted = time.UnixMilli(added.Int64), deleted.Valid
	return b, json.Unmarshal([]byte(authors), &b.Authors)
}

func null[T comparable](v T) any {
	var zero T
	if v == zero {
		return nil
	}
	return v
}

func (l *Library) insert(ctx context.Context, b *Book) error {
	b.ID, b.State, b.Added, b.SortTitle = auth.NewID(), Finding, l.now(), sortTitle(b.Title)
	if b.Authors == nil {
		b.Authors = []string{}
	}
	authors, err := json.Marshal(b.Authors)
	if err != nil {
		return err
	}
	err = l.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO books ("+columns+") VALUES (?,?,?,?,?,?,?,?,?,?,0,0,?,?,?,?,?,NULL)",
			b.ID, b.State, b.Title, string(authors), b.SortTitle, null(b.Year), null(b.Language), null(b.Description),
			null(b.ISBN), b.Added.UnixMilli(), b.SHA256, b.Size, b.Format, b.Path, b.MTime); err != nil {
			return err
		}
		return store.Touch(ctx, tx, "book", b.ID)
	})
	if err == nil {
		l.wake()
	}
	return err
}

// change runs one update of a book and records it for sync.
func (l *Library) change(ctx context.Context, id, query string, args ...any) error {
	return l.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return err
		}
		return store.Touch(ctx, tx, "book", id)
	})
}

// revive brings back a removed book under its old ID.
func (l *Library) revive(ctx context.Context, old Book, p string, mtime int64) (Book, error) {
	err := l.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE books SET deleted = NULL, path = ?, mtime = ? WHERE id = ?", p, mtime, old.ID); err != nil {
			return err
		}
		// Devices dropped what they knew of the book, so send it all again.
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO changes (kind, id)
			SELECT 'reading', book_id FROM reading WHERE book_id = ?1
			UNION ALL SELECT 'highlight', id FROM highlights WHERE book_id = ?1`, old.ID); err != nil {
			return err
		}
		return store.Touch(ctx, tx, "book", old.ID)
	})
	if err != nil {
		return Book{}, err
	}
	l.data.RemoveAll("trash/" + old.ID)
	return l.Get(ctx, old.ID)
}

func (l *Library) bySum(ctx context.Context, sum string) (Book, error) {
	return scan(l.db.R.QueryRowContext(ctx, "SELECT "+columns+" FROM books WHERE sha256 = ?", sum))
}

// Get returns a book that has not been removed.
func (l *Library) Get(ctx context.Context, id string) (Book, error) {
	return scan(l.db.R.QueryRowContext(ctx, "SELECT "+columns+" FROM books WHERE id = ? AND deleted IS NULL", id))
}

// Rejected is a file in the books folder that failed the checks.
type Rejected struct{ Name, Code string }

// Page is part of the list, newest first.
type Page struct {
	Books    []Book
	Total    int
	Next     string // "" at the end
	Rejected []Rejected
}

// List returns up to limit books after the given position.
func (l *Library) List(ctx context.Context, limit int, after string) (Page, error) {
	p := Page{Books: []Book{}, Rejected: []Rejected{}}
	at, id := int64(1<<62), ""
	if after != "" {
		a, b, ok := strings.Cut(after, ".")
		n, err := strconv.ParseInt(a, 10, 64)
		if !ok || err != nil {
			return p, ErrNotFound
		}
		at, id = n, b
	}
	rows, err := l.db.R.QueryContext(ctx,
		"SELECT "+columns+" FROM books WHERE deleted IS NULL AND (added, id) < (?, ?) ORDER BY added DESC, id DESC LIMIT ?",
		at, id, limit+1)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		b, err := scan(rows)
		if err != nil {
			return p, err
		}
		p.Books = append(p.Books, b)
	}
	if err := rows.Err(); err != nil {
		return p, err
	}
	if len(p.Books) > limit {
		p.Books = p.Books[:limit]
		last := p.Books[limit-1]
		p.Next = fmt.Sprintf("%d.%s", last.Added.UnixMilli(), last.ID)
	}
	if err := l.db.R.QueryRowContext(ctx, "SELECT count(*) FROM books WHERE deleted IS NULL").Scan(&p.Total); err != nil {
		return p, err
	}
	rej, err := l.db.R.QueryContext(ctx, "SELECT path, code FROM rejected ORDER BY path LIMIT 100")
	if err != nil {
		return p, err
	}
	defer rej.Close()
	for rej.Next() {
		var r Rejected
		if err := rej.Scan(&r.Name, &r.Code); err != nil {
			return p, err
		}
		// File names are bytes and may be anything.
		if r.Name = plain.Line(strings.ToValidUTF8(r.Name, "?"), 512); r.Name == "" {
			r.Name = "?"
		}
		p.Rejected = append(p.Rejected, r)
	}
	return p, rej.Err()
}

// Search is List for the books whose title or an author contains query, sorted
// by title. after is how many matches have been seen.
func (l *Library) Search(ctx context.Context, query string, limit int, after string) (Page, error) {
	p := Page{Books: []Book{}, Rejected: []Rejected{}}
	seen := 0
	if after != "" {
		n, err := strconv.Atoi(after)
		if err != nil || n < 0 {
			return p, ErrNotFound
		}
		seen = n
	}
	books, err := l.ByTitle(ctx, query)
	if err != nil {
		return p, err
	}
	p.Total = len(books)
	books = books[min(seen, len(books)):]
	if len(books) > limit {
		books = books[:limit]
		p.Next = strconv.Itoa(seen + limit)
	}
	p.Books = append(p.Books, books...)
	return p, nil
}

// All returns every book, sorted by title.
func (l *Library) All(ctx context.Context) ([]Book, error) {
	rows, err := l.db.R.QueryContext(ctx, "SELECT "+columns+" FROM books WHERE deleted IS NULL ORDER BY sort_title, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Book{}
	for rows.Next() {
		b, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ByTitle returns the books whose title or an author contains query, sorted by
// title. A personal library is small enough to filter here, which also folds
// case beyond ASCII.
func (l *Library) ByTitle(ctx context.Context, query string) ([]Book, error) {
	books, err := l.All(ctx)
	query = strings.ToLower(query)
	return slices.DeleteFunc(books, func(b Book) bool {
		return !strings.Contains(strings.ToLower(b.Title), query) &&
			!slices.ContainsFunc(b.Authors, func(a string) bool { return strings.Contains(strings.ToLower(a), query) })
	}), err
}

// FileName makes a safe file name from text that came from a book.
func FileName(s, fallback string) string { return fileName(s, fallback) }

// File opens a book's bytes for reading.
func (l *Library) File(ctx context.Context, id string) (Book, *os.File, error) {
	b, err := l.Get(ctx, id)
	if err != nil {
		return b, nil, err
	}
	info, err := l.books.Lstat(b.Path)
	if err != nil || !info.Mode().IsRegular() {
		return b, nil, ErrNotFound
	}
	f, err := l.books.Open(b.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return b, nil, ErrNotFound
	}
	if err != nil {
		return b, nil, err
	}
	// Compared on the open file: what changed since it was checked is not
	// served until the next scan has looked at it.
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != b.Size || info.ModTime().UnixNano() != b.MTime {
		f.Close()
		return b, nil, ErrNotFound
	}
	return b, f, nil
}

// Edit holds the owner's changes. A nil field stays as it is; an empty value
// clears it.
type Edit struct {
	Title       *string
	Authors     *[]string
	Year        *int
	Language    *string
	Description *string
}

// Update applies the owner's changes. Matching never overwrites them.
func (l *Library) Update(ctx context.Context, id string, e Edit) (Book, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, err := l.Get(ctx, id)
	if err != nil {
		return b, err
	}
	if e.Title != nil {
		if t := plain.Line(*e.Title, 512); t != "" {
			b.Title = t
		}
	}
	if e.Authors != nil {
		b.Authors = []string{}
		for _, a := range *e.Authors {
			if a = plain.Line(a, 256); a != "" && len(b.Authors) < 20 {
				b.Authors = append(b.Authors, a)
			}
		}
	}
	if e.Year != nil {
		b.Year = *e.Year
	}
	if e.Language != nil {
		b.Language = epub.Language(*e.Language)
	}
	if e.Description != nil {
		b.Description = plain.Block(*e.Description, 8192)
	}
	authors, err := json.Marshal(b.Authors)
	if err != nil {
		return b, err
	}
	err = l.change(ctx, id, "UPDATE books SET title = ?, authors = ?, sort_title = ?, year = ?, language = ?, description = ?, edited = 1 WHERE id = ?",
		b.Title, string(authors), sortTitle(b.Title), null(b.Year), null(b.Language), null(b.Description), id)
	if err != nil {
		return b, err
	}
	return l.Get(ctx, id)
}

// Remove moves a book to the trash, where it stays for 30 days (S-22).
func (l *Library) Remove(ctx context.Context, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, err := l.Get(ctx, id)
	if err != nil {
		return err
	}
	f, err := l.books.Open(b.Path)
	switch {
	case err == nil:
		dst := "trash/" + b.ID + "/" + path.Base(b.Path)
		err = copyInto(l.data, dst, f)
		f.Close()
		if err != nil {
			return err
		}
		// The age of a trashed file is counted from now.
		now := l.now()
		l.data.Chtimes(dst, now, now)
		if err := l.books.Remove(b.Path); err != nil {
			return err
		}
		l.books.Remove(path.Dir(b.Path)) // only succeeds when empty
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	return l.change(ctx, id, "UPDATE books SET deleted = ? WHERE id = ?", l.now().UnixMilli(), id)
}

// PurgeTrash deletes files that have been in the trash for 30 days.
func (l *Library) PurgeTrash() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	dirs, err := fs.ReadDir(l.data.FS(), "trash")
	if err != nil {
		return err
	}
	for _, d := range dirs {
		files, err := fs.ReadDir(l.data.FS(), "trash/"+d.Name())
		if err != nil {
			return err
		}
		old := true
		for _, f := range files {
			info, err := f.Info()
			if err != nil || l.now().Sub(info.ModTime()) < trashDays {
				old = false
			}
		}
		if old {
			if err := l.data.RemoveAll("trash/" + d.Name()); err != nil {
				return err
			}
			// A removed book's covers go with its file.
			if err := l.data.RemoveAll("covers/" + d.Name()); err != nil {
				return err
			}
		}
	}
	return nil
}

func hashFile(f io.Reader) (string, error) {
	h := sha256.New()
	_, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), err
}

// Package epub checks that a book archive is safe to keep and reads its
// details. Nothing else may look inside a book before Check has passed (S-14).
package epub

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/gif"  // header measuring
	_ "image/jpeg" // header measuring
	_ "image/png"  // header measuring
	"io"
	"io/fs"
	"net/url"
	"path"
	"slices"
	"strings"

	_ "golang.org/x/image/webp" // header measuring
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Error codes, as sent to clients.
const (
	NotEPUB       = "not_an_epub"
	Unsafe        = "unsafe_archive"
	TooLarge      = "book_too_large"
	TooComplex    = "book_too_complex"
	CopyProtected = "copy_protected"
)

// Error says why a book was refused. Reason never quotes the book.
type Error struct{ Code, Reason string }

func (e *Error) Error() string { return e.Code + ": " + e.Reason }

func fail(code, reason string) error { return &Error{code, reason} }

// Limits from security.md, "Book limits".
const (
	maxEntries   = 10_000
	maxUnpacked  = 1 << 30
	maxRatio     = 200
	ratioFloor   = 1 << 20
	maxPixels    = 50_000_000
	maxImage     = 20 << 20
	maxSpine     = 5_000
	maxEntryName = 1024
)

// Book is an archive that has passed every check.
type Book struct {
	Meta    Meta
	KEPUB   bool
	Cover   string   // entry name of the cover image, or ""
	Spine   []string // entry names in reading order; "" where the manifest has none
	entries map[string]*zip.File
}

// Open reads an entry of a checked book, refusing more than limit bytes.
func (b *Book) Open(name string, limit int64) ([]byte, error) {
	f := b.entries[name]
	if f == nil {
		return nil, fail(NotEPUB, "missing entry")
	}
	r, err := f.Open()
	if err != nil {
		return nil, fail(NotEPUB, "entry does not open")
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fail(NotEPUB, "entry is corrupt")
	}
	if int64(len(data)) > limit {
		return nil, fail(TooComplex, "entry too large")
	}
	return data, nil
}

// countSignatures counts central directory records without parsing them, so
// an archive claiming millions of entries is refused before it costs memory.
func countSignatures(ctx context.Context, r io.ReaderAt, size int64) (int, error) {
	sig := []byte{'P', 'K', 1, 2}
	buf := make([]byte, 256<<10)
	n, keep := 0, 0
	for off := int64(0); off < size; {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		got, err := r.ReadAt(buf[keep:], off)
		if got == 0 && err != nil {
			if err == io.EOF {
				break
			}
			return 0, err
		}
		off += int64(got)
		chunk := buf[:keep+got]
		n += bytes.Count(chunk, sig)
		keep = min(len(sig)-1, len(chunk))
		copy(buf, chunk[len(chunk)-keep:])
	}
	return n, nil
}

var fontTypes = []string{".otf", ".ttf", ".ttc", ".woff", ".woff2"}

var textTypes = []string{".xhtml", ".html", ".htm", ".css", ".xml", ".opf", ".ncx", ".svg", ".smil"}

func checkName(name string) error {
	if name == "" || len(name) > maxEntryName || strings.HasPrefix(name, "/") ||
		strings.ContainsAny(name, "\\\x00") || slices.Contains(strings.Split(name, "/"), "..") {
		return fail(Unsafe, "bad entry name")
	}
	if len(name) > 1 && name[1] == ':' {
		return fail(Unsafe, "drive letter in entry name")
	}
	return nil
}

func checkDirectory(files []*zip.File) (map[string]*zip.File, error) {
	if len(files) > maxEntries {
		return nil, fail(TooComplex, "too many entries")
	}
	fold := cases.Fold()
	seen := map[string]bool{}
	entries := map[string]*zip.File{}
	type span struct{ start, end int64 }
	spans := make([]span, 0, len(files))
	for _, f := range files {
		if err := checkName(f.Name); err != nil {
			return nil, err
		}
		key := fold.String(norm.NFC.String(strings.TrimSuffix(f.Name, "/")))
		if seen[key] {
			return nil, fail(Unsafe, "repeated entry name")
		}
		seen[key] = true
		if t := f.Mode() & fs.ModeType; t != 0 && t != fs.ModeDir {
			return nil, fail(Unsafe, "link or special file")
		}
		if f.Flags&(1|1<<6|1<<13) != 0 {
			return nil, fail(Unsafe, "encrypted entry")
		}
		if f.Method != zip.Store && f.Method != zip.Deflate {
			return nil, fail(NotEPUB, "unsupported compression")
		}
		start, err := f.DataOffset()
		if err != nil {
			return nil, fail(NotEPUB, "damaged entry header")
		}
		if f.CompressedSize64 > 1<<40 {
			return nil, fail(Unsafe, "impossible entry size")
		}
		spans = append(spans, span{start, start + int64(f.CompressedSize64)})
		entries[f.Name] = f
	}
	slices.SortFunc(spans, func(a, b span) int { return int(min(1, max(-1, a.start-b.start))) })
	for i := 1; i < len(spans); i++ {
		// At least a 30 byte local header separates two entries.
		if spans[i-1].end > spans[i].start-30 {
			return nil, fail(Unsafe, "overlapping entries")
		}
	}
	return entries, nil
}

func isImage(head []byte) bool {
	return bytes.HasPrefix(head, []byte("\x89PNG")) || bytes.HasPrefix(head, []byte("\xff\xd8\xff")) ||
		bytes.HasPrefix(head, []byte("GIF8")) ||
		(len(head) > 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP")
}

// unpack decompresses every entry once, enforcing the size limits on what
// really comes out rather than on what the headers claim.
func unpack(ctx context.Context, b *Book) error {
	var total int64
	buf := make([]byte, 64<<10)
	for name, f := range b.entries {
		r, err := f.Open()
		if err != nil {
			return fail(NotEPUB, "entry does not open")
		}
		ext := strings.ToLower(path.Ext(name))
		isText := slices.Contains(textTypes, ext)
		isChapter := ext == ".xhtml" || ext == ".html" || ext == ".htm"
		var size int64
		var keep bytes.Buffer // whole chapters and images, within their limits
		wanted := isChapter
		for {
			if err := ctx.Err(); err != nil {
				r.Close()
				return err
			}
			n, err := r.Read(buf)
			if size == 0 && n > 0 && isImage(buf[:n]) {
				wanted = true
			}
			size += int64(n)
			total += int64(n)
			switch {
			case total > maxUnpacked:
				r.Close()
				return fail(TooLarge, "unpacks to over 1 GiB")
			case size > ratioFloor && size > maxRatio*int64(max(f.CompressedSize64, 1)):
				r.Close()
				return fail(TooComplex, "compression ratio over 200")
			case isText && size > maxXML:
				r.Close()
				return fail(TooComplex, "text entry over 10 MiB")
			}
			if wanted && keep.Len() < maxImage {
				keep.Write(buf[:n])
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				r.Close()
				return fail(NotEPUB, "entry is corrupt")
			}
		}
		r.Close()
		data := keep.Bytes()
		if isChapter && bytes.Contains(data, []byte("koboSpan")) {
			b.KEPUB = true
		}
		if isImage(data) {
			cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
			if err == nil && int64(cfg.Width)*int64(cfg.Height) > maxPixels {
				return fail(TooComplex, "image over 50 megapixels")
			}
			if err != nil && size > maxImage {
				return fail(TooComplex, "image too large to measure")
			}
		}
	}
	return nil
}

// resolve turns a reference found in the entry from into an entry name.
func resolve(from, href string) string {
	href, _, _ = strings.Cut(href, "#")
	if u, err := url.PathUnescape(href); err == nil {
		href = u
	}
	if href == "" || strings.Contains(href, "://") || strings.HasPrefix(href, "/") {
		return ""
	}
	p := path.Join(path.Dir(from), href)
	if p == ".." || strings.HasPrefix(p, "../") {
		return ""
	}
	return p
}

func checkEncryption(b *Book, mediaTypes map[string]string) error {
	if b.entries["META-INF/rights.xml"] != nil {
		return fail(CopyProtected, "rights.xml")
	}
	if b.entries["META-INF/encryption.xml"] == nil {
		return nil
	}
	data, err := b.Open("META-INF/encryption.xml", maxXML)
	if err != nil {
		return err
	}
	root, err := parseXML(data)
	if err != nil {
		return err
	}
	for _, ed := range append(root.all("EncryptedData"), root.all("EncryptedKey")...) {
		refs := ed.all("CipherReference")
		if len(refs) == 0 {
			return fail(CopyProtected, "encrypted data without a file")
		}
		for _, ref := range refs {
			name := resolve("x", ref.attrs["URI"])
			mt := mediaTypes[name]
			font := slices.Contains(fontTypes, strings.ToLower(path.Ext(name))) &&
				(mt == "" || strings.Contains(mt, "font") || strings.Contains(mt, "opentype") || mt == "application/octet-stream")
			if !font {
				return fail(CopyProtected, "something other than a font is encrypted")
			}
		}
	}
	return nil
}

// Check reads an archive of the given size and either returns the book or says
// why not. It stops when ctx ends.
func Check(ctx context.Context, r io.ReaderAt, size int64) (*Book, error) {
	head := make([]byte, 4)
	if _, err := r.ReadAt(head, 0); err != nil || string(head) != "PK\x03\x04" {
		return nil, fail(NotEPUB, "not a zip file")
	}
	n, err := countSignatures(ctx, r, size)
	if err != nil {
		return nil, err
	}
	if n > maxEntries+1000 {
		return nil, fail(TooComplex, "too many entries")
	}
	z, err := zip.NewReader(r, size)
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, fail(NotEPUB, "damaged zip file")
	}
	b := &Book{}
	if b.entries, err = checkDirectory(z.File); err != nil {
		return nil, err
	}
	if mt, err := b.Open("mimetype", 1024); err != nil || string(bytes.TrimSpace(mt)) != "application/epub+zip" {
		return nil, fail(NotEPUB, "wrong or missing mimetype")
	}
	if err := unpack(ctx, b); err != nil {
		return nil, err
	}
	if err := b.readPackage(); err != nil {
		return nil, err
	}
	return b, nil
}

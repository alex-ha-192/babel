// Package plain turns text from books and from the network into plain text
// that is safe to store and show (S-19).
package plain

import (
	"errors"
	"html"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// hidden reports characters that can reorder or hide what a reader sees.
func hidden(r rune) bool {
	return unicode.Is(unicode.Bidi_Control, r) || r == '\uFEFF' || r == '\u200B' || r == '\uFFFD' ||
		(r >= 0xE0000 && r <= 0xE007F) || unicode.IsControl(r)
}

func clip(s string, max int) string {
	n := 0
	for i := range s {
		if n == max {
			return strings.TrimSpace(s[:i])
		}
		n++
	}
	return s
}

// Line cleans a single line such as a title, keeping at most max characters.
func Line(s string, max int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	// Nothing useful is longer than this; bound the work first.
	if len(s) > 16*max {
		s = strings.ToValidUTF8(s[:16*max], "")
	}
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Map(func(r rune) rune {
		if hidden(r) {
			return -1
		}
		return r
	}, s)
	return clip(strings.TrimSpace(norm.NFC.String(s)), max)
}

var (
	breaks = regexp.MustCompile(`(?i)<\s*(br|/p|/div|/li|/h[1-6])\b[^>]*>`)
	tags   = regexp.MustCompile(`<[^>]*(>|$)`)
)

// Block cleans a description, which may arrive as HTML.
func Block(s string, max int) string {
	if len(s) > 16*max {
		s = s[:16*max]
	}
	s = strings.ToValidUTF8(s, "")
	s = breaks.ReplaceAllString(s, "\n")
	s = html.UnescapeString(tags.ReplaceAllString(s, ""))
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = Line(l, max); l != "" {
			out = append(out, l)
		}
	}
	return clip(strings.Join(out, "\n"), max)
}

// Cause returns an error's message without the file paths the os package puts
// in it, which usually hold a book's title.
func Cause(err error) string {
	var pe *fs.PathError
	var le *os.LinkError
	switch {
	case errors.As(err, &pe):
		return pe.Op + ": " + pe.Err.Error()
	case errors.As(err, &le):
		return le.Op + ": " + le.Err.Error()
	}
	return err.Error()
}

// Quote cleans text quoted from a book. It keeps spaces and doesn't normalise,
// because the devices compare it with the book itself.
func Quote(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && hidden(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}

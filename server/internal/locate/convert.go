package locate

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The two answers for Locator.Precision.
const (
	Exact       = "exact"
	Approximate = "approximate"
)

// Text is the quote around a place.
type Text struct {
	Before string `json:"before,omitempty"`
	Exact  string `json:"exact"`
	After  string `json:"after,omitempty"`
}

// Locator says where in a book something is. See contract.md.
type Locator struct {
	FileSHA256  string   `json:"file_sha256"`
	SpineIndex  int      `json:"spine_index"`
	Href        string   `json:"href,omitempty"`
	Progression *float64 `json:"progression,omitempty"`
	Total       *float64 `json:"total_progression,omitempty"`
	Text        *Text    `json:"text,omitempty"`
	XPointer    string   `json:"xpointer,omitempty"`
	XPointerEnd string   `json:"xpointer_end,omitempty"`
	Precision   string   `json:"precision,omitempty"`
}

// Book gives Convert the parts of one file it needs.
type Book interface {
	// SHA256 is that of the file.
	SHA256() string
	// Spine lists the entry names of the chapters in reading order.
	Spine() []string
	// Chapter returns one of them.
	Chapter(i int) (*Chapter, error)
	// Lengths returns Chapter.Len for every chapter, or nil if the book is too
	// large to measure.
	Lengths() []int
}

var fragment = regexp.MustCompile(`^/body/DocFragment(?:\[(\d+)\])?/body`)

// split takes "/body/DocFragment[3]/body/p.4" apart into 2 and "/p.4".
func split(xpointer string) (spine int, path string, ok bool) {
	m := fragment.FindStringSubmatch(xpointer)
	if m == nil {
		return 0, "", false
	}
	n := 1
	if m[1] != "" {
		var err error
		if n, err = strconv.Atoi(m[1]); err != nil || n < 1 {
			return 0, "", false
		}
	}
	return n - 1, xpointer[len(m[0]):], true
}

func join(b Book, spine int, path string) string {
	if len(b.Spine()) == 1 {
		return "/body/DocFragment/body" + path
	}
	return "/body/DocFragment[" + strconv.Itoa(spine+1) + "]/body" + path
}

func ratio(n, of int) *float64 {
	v := 0.0
	if of > 0 {
		v = min(max(float64(n)/float64(of), 0), 1)
	}
	return &v
}

// Convert fills in what the sending device couldn't. Precision is Exact only if
// the quote was found where the result says, and nowhere else it could mean.
// highlight asks for the end of the quote too.
func Convert(b Book, in Locator, highlight bool) Locator {
	out := in
	out.Precision = Approximate
	if in.FileSHA256 != b.SHA256() {
		return out
	}
	spine := b.Spine()
	index := in.SpineIndex
	if i := slices.Index(spine, strings.TrimPrefix(in.Href, "/")); in.Href != "" && i >= 0 {
		index = i
	}
	if index < 0 || index >= len(spine) {
		return out
	}
	chapter, err := b.Chapter(index)
	if err != nil {
		return out
	}
	out.SpineIndex, out.Href = index, spine[index]

	lengths := b.Lengths()
	before, total := 0, 0
	for i, n := range lengths {
		if i < index {
			before += n
		}
		total += n
	}

	var quote Text
	if in.Text != nil {
		quote = *in.Text
	}
	exact := Canon(quote.Exact)

	// Where the place is expected, to choose between equal quotes.
	hint := 0
	switch {
	case in.Progression != nil:
		hint = int(*in.Progression * float64(chapter.Len()))
	case in.Total != nil && len(lengths) > 0:
		hint = int(*in.Total*float64(total)) - before
	}

	start, found, sure := 0, false, false
	if n, path, ok := split(in.XPointer); ok && n == index {
		if at, ok := chapter.At(path); ok {
			hint = at
			if chapter.Has(at, exact) && endsAt(chapter, index, in.XPointerEnd, at+len(exact)) {
				start, found, sure = at, true, true
			}
		}
	}
	if !found {
		start, sure, found = chapter.Find(quote.Before, quote.Exact, quote.After, hint)
		// The sender's own pointer disagrees with the quote, so the quote wins.
		if found && sure && in.XPointer != "" {
			out.XPointer, out.XPointerEnd = "", ""
		}
	}
	if !found {
		out.Progression = nil
		if in.XPointer == "" {
			out.Progression = in.Progression
		}
		return out
	}

	out.Progression = ratio(start, chapter.Len())
	if len(lengths) > 0 {
		out.Total = ratio(before+start, total)
	}
	if !sure {
		return out
	}
	out.Precision = Exact
	if out.XPointer == "" {
		if p, ok := chapter.Start(start); ok {
			if !highlight {
				out.XPointer = join(b, index, p)
			} else if end, ok := chapter.End(start + len(exact)); ok {
				out.XPointer, out.XPointerEnd = join(b, index, p), join(b, index, end)
			}
		}
	}
	return out
}

// endsAt reports whether the end pointer, if there is one, agrees with end.
func endsAt(c *Chapter, spine int, xpointer string, end int) bool {
	if xpointer == "" {
		return true
	}
	n, path, ok := split(xpointer)
	if !ok || n != spine {
		return false
	}
	at, ok := c.At(path)
	return ok && at == end
}

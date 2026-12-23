package epub

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/unicode"
)

const (
	maxXML   = 10 << 20
	maxDepth = 256
	maxNodes = 100_000
	// encoding/xml builds an element's whole attribute list before we see it,
	// so these are counted on the bytes first. Ten thousand manifest items
	// need about half this.
	maxAttrs = 100_000
)

// countAttrs refuses a document with huge attribute lists. Every attribute
// needs an "=", so it counts them all, wherever they are. Anything cleverer
// would have to agree with the XML decoder about comments, quotes, processing
// instructions and DOCTYPEs, and disagreeing lets a book through.
func countAttrs(data []byte) error {
	if bytes.Count(data, []byte("=")) > maxAttrs {
		return fail(TooComplex, "too many XML attributes")
	}
	return nil
}

// elem is a parsed XML element. Namespaces are ignored: names are local.
type elem struct {
	name  string
	attrs map[string]string
	text  strings.Builder
	kids  []*elem
}

// parseXML reads a document into a small tree. encoding/xml never fetches
// DTDs, and unknown entities are errors, so nothing expands or leaves the
// machine (S-15).
func parseXML(ctx context.Context, data []byte) (*elem, error) {
	if len(data) > maxXML {
		return nil, fail(TooComplex, "XML over 10 MiB")
	}
	if bytes.HasPrefix(data, []byte{0xFF, 0xFE}) || bytes.HasPrefix(data, []byte{0xFE, 0xFF}) {
		u, err := unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewDecoder().Bytes(data)
		if err != nil {
			return nil, fail(NotEPUB, "bad UTF-16")
		}
		data = u
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if err := countAttrs(data); err != nil {
		return nil, err
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(label string, in io.Reader) (io.Reader, error) {
		if strings.HasPrefix(strings.ToLower(label), "utf-16") {
			return in, nil // already converted above
		}
		e, err := htmlindex.Get(label)
		if err != nil {
			return nil, fmt.Errorf("unknown character set")
		}
		return e.NewDecoder().Reader(in), nil
	}
	root := &elem{}
	stack := []*elem{root}
	nodes := 0
	for tokens := 0; ; tokens++ {
		if tokens%1024 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		t, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fail(NotEPUB, "XML does not parse")
		}
		switch t := t.(type) {
		case xml.StartElement:
			if nodes++; nodes > maxNodes || len(stack) > maxDepth {
				return nil, fail(TooComplex, "XML too deep or too large")
			}
			e := &elem{name: t.Name.Local, attrs: map[string]string{}}
			for _, a := range t.Attr {
				e.attrs[a.Name.Local] = a.Value
			}
			top := stack[len(stack)-1]
			top.kids = append(top.kids, e)
			stack = append(stack, e)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 1 {
				stack[len(stack)-1].text.Write(t)
			}
		}
	}
	return root, nil
}

// all returns every descendant with the given local name, in document order.
func (e *elem) all(name string) []*elem {
	var out []*elem
	var walk func(*elem)
	walk = func(e *elem) {
		for _, k := range e.kids {
			if k.name == name {
				out = append(out, k)
			}
			walk(k)
		}
	}
	walk(e)
	return out
}

func (e *elem) first(name string) *elem {
	for _, k := range e.kids {
		if k.name == name {
			return k
		}
		if f := k.first(name); f != nil {
			return f
		}
	}
	return nil
}

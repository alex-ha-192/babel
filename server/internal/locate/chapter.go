// Package locate turns places in a book from one form to another: the
// XPointers KOReader uses, and the quoted text the phone uses. It does no I/O.
//
// Text is compared with white space and soft hyphens removed, so no guess about
// where the engine puts line breaks can make two equal places look different.
package locate

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const (
	// MaxChapter is the largest chapter that is read.
	MaxChapter = 10 << 20
	maxDepth   = 256
	maxNodes   = 200_000
	maxAttrs   = 100_000
	// The engine splits text nodes over 8,192 characters. Where it does so
	// isn't modelled, so near that size no pointer is made.
	longText = 8000
)

var errTooComplex = errors.New("chapter too large or too deep")

type node struct {
	name   string // "" for text
	parent *node
	kids   []*node

	text   []rune // collapsed as the engine collapses it
	hidden bool   // styled away, so the engine leaves it out of quotes
	split  bool   // so long that the engine breaks it into several nodes
	// The part of Chapter.canon that lies inside this node.
	start, end int
}

// Chapter is one spine document.
type Chapter struct {
	body  *node
	canon []rune
	// For each rune of canon, its text node and offset there.
	nodes   []*node
	offsets []int32
}

// Len is the number of characters that count towards progression.
func (c *Chapter) Len() int { return len(c.canon) }

// ignored reports characters left out of comparisons.
func ignored(r rune) bool { return unicode.IsSpace(r) || r == '\u00ad' }

// Canon strips what comparisons ignore.
func Canon(s string) []rune {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if !ignored(r) {
			out = append(out, r)
		}
	}
	return out
}

func isSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' }

var blocks = map[string]bool{}

func init() {
	for _, n := range strings.Fields("address article aside blockquote body caption center dd details dir div dl dt fieldset figcaption figure footer form h1 h2 h3 h4 h5 h6 header hr li main menu nav ol p pre section summary table tbody td tfoot th thead tr ul") {
		blocks[n] = true
	}
}

// Parse reads an XHTML chapter.
func Parse(data []byte) (*Chapter, error) {
	// encoding/xml builds an element's attribute list before we see it.
	if len(data) > MaxChapter || bytes.Count(data, []byte("=")) > maxAttrs {
		return nil, errTooComplex
	}
	d := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\ufeff"))))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.AutoClose = xml.HTMLAutoClose
	d.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }

	root := &node{name: "#root"}
	cur, depth, count := root, 0, 0
	for {
		t, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := t.(type) {
		case xml.StartElement:
			if depth++; depth > maxDepth {
				return nil, errTooComplex
			}
			n := &node{name: strings.ToLower(t.Name.Local), parent: cur}
			for _, a := range t.Attr {
				if a.Name.Local == "style" && strings.Contains(strings.ReplaceAll(strings.ToLower(a.Value), " ", ""), "display:none") {
					n.hidden = true
				}
			}
			cur.kids = append(cur.kids, n)
			cur = n
			count++
		case xml.EndElement:
			if cur.parent != nil {
				cur = cur.parent
				depth--
			}
		case xml.CharData:
			cur.kids = append(cur.kids, &node{parent: cur, text: []rune(string(t))})
			count++
		}
		if count > maxNodes {
			return nil, errTooComplex
		}
	}
	c := &Chapter{}
	var find func(*node) *node
	find = func(n *node) *node {
		for _, k := range n.kids {
			if k.name == "body" {
				return k
			}
			if b := find(k); b != nil {
				return b
			}
		}
		return nil
	}
	if c.body = find(root); c.body == nil {
		return nil, errors.New("chapter has no body")
	}
	c.body.parent = nil
	c.build(c.body, false)
	return c, nil
}

// build tidies the white space below n and fills in canon.
func (c *Chapter) build(n *node, pre bool) {
	pre = pre || n.name == "pre"
	n.start = len(c.canon)
	if !pre {
		n.kids = tidy(n)
	}
	for _, k := range n.kids {
		if k.name != "" {
			// Ruby parentheses and scripts are never shown.
			if k.hidden || k.name == "rp" || k.name == "script" || k.name == "style" {
				k.start, k.end = len(c.canon), len(c.canon)
				continue
			}
			c.build(k, pre)
			continue
		}
		k.start = len(c.canon)
		k.split = k.split || len(k.text) > longText
		for i, r := range k.text {
			if !ignored(r) {
				c.canon = append(c.canon, r)
				c.nodes = append(c.nodes, k)
				c.offsets = append(c.offsets, int32(i))
			}
		}
		k.end = len(c.canon)
	}
	n.end = len(c.canon)
}

// tidy collapses runs of white space in the text children of n, and drops the
// nodes the engine drops: white space that separates blocks.
func tidy(n *node) []*node {
	out := n.kids[:0:0]
	for i, k := range n.kids {
		if k.name != "" {
			out = append(out, k)
			continue
		}
		k.split = len(k.text) > longText
		text := k.text[:0]
		space := false
		for _, r := range k.text {
			if isSpace(r) {
				if !space {
					text = append(text, ' ')
				}
				space = true
				continue
			}
			space = false
			text = append(text, r)
		}
		atStart := i == 0 && blocks[n.name] || i > 0 && blocks[n.kids[i-1].name]
		atEnd := i == len(n.kids)-1 && blocks[n.name] || i < len(n.kids)-1 && blocks[n.kids[i+1].name]
		if len(text) == 0 || len(text) == 1 && text[0] == ' ' && (atStart || atEnd) {
			continue
		}
		k.text = text
		out = append(out, k)
	}
	return out
}

// named returns the children of n that share a name; "" means text nodes.
func (n *node) named(name string) []*node {
	var out []*node
	for _, k := range n.kids {
		if k.name == name {
			out = append(out, k)
		}
	}
	return out
}

// At resolves the part of an XPointer after ".../DocFragment[N]/body", such as
// "/p[2]/text().5", to an index into the chapter's text.
func (c *Chapter) At(path string) (int, bool) {
	offset := 0
	if i := strings.LastIndexByte(path, '.'); i >= 0 && !strings.ContainsAny(path[i:], "/)]") {
		n, err := strconv.Atoi(path[i+1:])
		if err != nil || n < 0 {
			return 0, false
		}
		path, offset = path[:i], n
	}
	n := c.body
	for _, step := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if step == "" {
			continue
		}
		name, rest, _ := strings.Cut(step, "[")
		k := 1
		if rest != "" {
			v, err := strconv.Atoi(strings.TrimSuffix(rest, "]"))
			if err != nil {
				return 0, false
			}
			k = v
		}
		if name == "text()" {
			name = ""
		}
		same := n.named(name)
		if k < 1 || k > len(same) {
			return 0, false
		}
		n = same[k-1]
	}
	if n.name != "" {
		return n.start, true
	}
	if offset > len(n.text) {
		return 0, false
	}
	pos := n.start
	for _, r := range n.text[:offset] {
		if !ignored(r) {
			pos++
		}
	}
	return pos, true
}

func step(n *node) string {
	name := n.name
	if name == "" {
		name = "text()"
	}
	same := n.parent.named(n.name)
	if len(same) == 1 {
		return "/" + name
	}
	return "/" + name + "[" + strconv.Itoa(slices.Index(same, n)+1) + "]"
}

// pointer names a place in the text node n. It refuses where the engine's
// numbering of text nodes can't be known.
func pointer(n *node, offset int) (string, bool) {
	if slices.ContainsFunc(n.parent.kids, func(k *node) bool { return k.split }) {
		return "", false
	}
	var steps []string
	for k := n; k.parent != nil; k = k.parent {
		steps = append(steps, step(k))
	}
	slices.Reverse(steps)
	return strings.Join(steps, "") + "." + strconv.Itoa(offset), true
}

// Start is the pointer to the character at pos.
func (c *Chapter) Start(pos int) (string, bool) {
	if pos < 0 || pos >= len(c.canon) {
		return "", false
	}
	return pointer(c.nodes[pos], int(c.offsets[pos]))
}

// End is the pointer just after the character before pos.
func (c *Chapter) End(pos int) (string, bool) {
	if pos <= 0 || pos > len(c.canon) {
		return "", false
	}
	return pointer(c.nodes[pos-1], int(c.offsets[pos-1])+1)
}

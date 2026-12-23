package epub

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"babel/internal/plain"
)

// Meta is what a book says about itself, cleaned.
type Meta struct {
	Title       string
	Authors     []string
	Language    string
	Year        int // 0 if unknown
	Description string
	ISBN        string
}

var (
	languageTag = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{1,8}){0,3}$`)
	leadingYear = regexp.MustCompile(`^\s*(\d{4})`)
)

// ISBN returns the digits of a valid ISBN, or "".
func ISBN(s string) string {
	s = strings.ToUpper(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "urn:isbn:"))
	s = strings.NewReplacer("-", "", " ", "").Replace(s)
	sum := 0
	switch len(s) {
	case 13:
		if !strings.HasPrefix(s, "978") && !strings.HasPrefix(s, "979") {
			return ""
		}
		for i, c := range s {
			if c < '0' || c > '9' {
				return ""
			}
			sum += int(c-'0') * (1 + 2*(i%2))
		}
		if sum%10 != 0 {
			return ""
		}
	case 10:
		for i, c := range s {
			d := int(c - '0')
			if c == 'X' && i == 9 {
				d = 10
			} else if c < '0' || c > '9' {
				return ""
			}
			sum += d * (10 - i)
		}
		if sum%11 != 0 {
			return ""
		}
	default:
		return ""
	}
	return s
}

// Language returns a tag that looks like BCP 47, or "".
func Language(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= 35 && languageTag.MatchString(s) {
		return s
	}
	return ""
}

func (b *Book) readPackage(ctx context.Context) error {
	data, err := b.Open("META-INF/container.xml", maxXML)
	if err != nil {
		return fail(NotEPUB, "no container.xml")
	}
	root, err := parseXML(ctx, data)
	if err != nil {
		return err
	}
	rf := root.first("rootfile")
	if rf == nil {
		return fail(NotEPUB, "no rootfile")
	}
	opfName := rf.attrs["full-path"]
	data, err = b.Open(opfName, maxXML)
	if err != nil {
		return err
	}
	opf, err := parseXML(ctx, data)
	if err != nil {
		return err
	}
	pkg, md, manifest, spine := opf.first("package"), opf.first("metadata"), opf.first("manifest"), opf.first("spine")
	if pkg == nil || md == nil || manifest == nil || spine == nil {
		return fail(NotEPUB, "incomplete package document")
	}

	refs := spine.all("itemref")
	if len(refs) < 1 || len(refs) > maxSpine {
		return fail(TooComplex, "spine must have 1 to 5,000 items")
	}
	items := map[string]*elem{}
	// Each item is resolved once, so repeated references share one string.
	names := map[string]string{}
	mediaTypes := map[string]string{}
	for _, it := range manifest.all("item") {
		name := resolve(opfName, it.attrs["href"])
		items[it.attrs["id"]] = it
		names[it.attrs["id"]] = name
		if name == "" {
			continue
		}
		mt := strings.TrimSpace(strings.ToLower(it.attrs["media-type"]))
		// Other picture formats can't be measured here, but the devices
		// might still decode them.
		if kind, ok := strings.CutPrefix(mt, "image/"); ok && !slices.Contains(imageTypes, kind) {
			return fail(TooComplex, "unsupported image type")
		}
		mediaTypes[name] = mt
		if f := b.entries[name]; f != nil && (strings.Contains(mt, "xml") || mt == "text/css" || mt == "text/html") && f.UncompressedSize64 > maxXML {
			return fail(TooComplex, "text entry over 10 MiB")
		}
		if slices.Contains(strings.Fields(it.attrs["properties"]), "cover-image") && strings.HasPrefix(mt, "image/") {
			b.Cover = name
		}
	}
	if err := checkEncryption(ctx, b, mediaTypes); err != nil {
		return err
	}
	for _, ref := range refs {
		b.Spine = append(b.Spine, names[ref.attrs["idref"]])
	}

	text := func(e *elem, max int) string { return plain.Line(e.text.String(), max) }
	roles := map[string]string{} // EPUB 3 refines="#id"
	coverID := ""
	for _, m := range md.all("meta") {
		if m.attrs["property"] == "role" {
			roles[strings.TrimPrefix(m.attrs["refines"], "#")] = strings.TrimSpace(m.text.String())
		}
		if m.attrs["name"] == "cover" {
			coverID = m.attrs["content"]
		}
	}
	if b.Cover == "" {
		if it := items[coverID]; it != nil && strings.HasPrefix(it.attrs["media-type"], "image/") {
			b.Cover = resolve(opfName, it.attrs["href"])
		}
	}
	for _, t := range md.all("title") {
		if b.Meta.Title = text(t, 512); b.Meta.Title != "" {
			break
		}
	}
	for _, c := range md.all("creator") {
		role := c.attrs["role"]
		if role == "" {
			role = roles[c.attrs["id"]]
		}
		if name := text(c, 256); name != "" && (role == "" || role == "aut") && len(b.Meta.Authors) < 20 && !slices.Contains(b.Meta.Authors, name) {
			b.Meta.Authors = append(b.Meta.Authors, name)
		}
	}
	if e := md.first("language"); e != nil {
		b.Meta.Language = Language(e.text.String())
	}
	if e := md.first("date"); e != nil {
		if m := leadingYear.FindStringSubmatch(e.text.String()); m != nil {
			// Converters write 0101 when they know no date.
			if y, _ := strconv.Atoi(m[1]); y > 1000 {
				b.Meta.Year = y
			}
		}
	}
	if e := md.first("description"); e != nil {
		b.Meta.Description = plain.Block(e.text.String(), 8192)
	}
	for _, e := range md.all("identifier") {
		v := e.text.String()
		isbnScheme := strings.EqualFold(e.attrs["scheme"], "isbn") || strings.HasPrefix(strings.ToLower(v), "urn:isbn:")
		if n := ISBN(v); n != "" && (isbnScheme || len(n) == 13) {
			b.Meta.ISBN = n
			break
		}
	}
	return nil
}

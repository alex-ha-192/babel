// Command genhostile writes the hostile test books in testdata/hostile.
// The output is deterministic, so CI can check the committed files match.
//
//	go run ./cmd/genhostile ../testdata/hostile
package main

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"log"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
)

type entry struct {
	name  string
	data  []byte
	mode  fs.FileMode
	flags uint16
}

type book struct {
	title    string
	chapter  string // body of chapter 1
	head     string // extra <head> content
	extra    []entry
	spine    int // number of itemrefs; -1 for none
	mimetype string
	dropOPF  bool
	noCont   bool
	prolog   string // DTD placed before the OPF root
}

const container = `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`

func (b book) entries() []entry {
	if b.title == "" {
		b.title = "Hostile test"
	}
	if b.chapter == "" {
		b.chapter = "<p>Nothing to see.</p>"
	}
	if b.mimetype == "" {
		b.mimetype = "application/epub+zip"
	}
	if b.spine == 0 {
		b.spine = 1
	}
	refs := strings.Repeat(`<itemref idref="c1"/>`, max(b.spine, 0))
	opf := `<?xml version="1.0" encoding="utf-8"?>` + b.prolog +
		`<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:identifier id="id">urn:babel:test</dc:identifier><dc:title>` + b.title +
		`</dc:title><dc:creator>Babel Tests</dc:creator><dc:language>en</dc:language></metadata><manifest><item id="c1" href="ch1.xhtml" media-type="application/xhtml+xml"/></manifest><spine>` + refs + `</spine></package>`
	ch := `<?xml version="1.0" encoding="utf-8"?><html xmlns="http://www.w3.org/1999/xhtml"><head><title>c1</title>` + b.head + `</head><body>` + b.chapter + `</body></html>`
	es := []entry{{name: "mimetype", data: []byte(b.mimetype)}}
	if !b.noCont {
		es = append(es, entry{name: "META-INF/container.xml", data: []byte(container)})
	}
	if !b.dropOPF {
		es = append(es, entry{name: "OEBPS/content.opf", data: []byte(opf)})
	}
	es = append(es, entry{name: "OEBPS/ch1.xhtml", data: []byte(ch)})
	return append(es, b.extra...)
}

func pack(es []entry) []byte {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range es {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Flags: e.flags}
		if e.name == "mimetype" {
			h.Method = zip.Store
		}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		var comp bytes.Buffer
		if h.Method == zip.Deflate {
			f, _ := flate.NewWriter(&comp, flate.BestCompression)
			f.Write(e.data)
			f.Close()
		} else {
			comp.Write(e.data)
		}
		h.CRC32 = crc32.ChecksumIEEE(e.data)
		h.CompressedSize64 = uint64(comp.Len())
		h.UncompressedSize64 = uint64(len(e.data))
		out, err := w.CreateRaw(h)
		if err != nil {
			log.Fatal(err)
		}
		io.Copy(out, &comp)
	}
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}
	return buf.Bytes()
}

// overlap points the last central directory record at the first local header
// of the same size, so two entries share their bytes.
func overlap() []byte {
	same := []byte(strings.Repeat("shared ", 20))
	z := pack(append(book{}.entries(), entry{name: "OEBPS/a.txt", data: same}, entry{name: "OEBPS/b.txt", data: same}))
	sig := []byte{'P', 'K', 1, 2}
	last := bytes.LastIndex(z, sig)
	prev := bytes.LastIndex(z[:last], sig)
	copy(z[last+42:last+46], z[prev+42:prev+46])
	return z
}

func png(w, h uint32) []byte {
	chunk := func(kind string, data []byte) []byte {
		b := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
		b = append(append(b, kind...), data...)
		return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
	}
	ihdr := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, w), h)
	ihdr = append(ihdr, 8, 0, 0, 0, 0)
	out := append([]byte("\x89PNG\r\n\x1a\n"), chunk("IHDR", ihdr)...)
	return append(out, chunk("IEND", nil)...)
}

var rng = rand.New(rand.NewPCG(1, 2))

// padded returns text that compresses at roughly 60 to 1, under the ratio limit.
func padded(n int) []byte {
	var b bytes.Buffer
	for b.Len() < n {
		fmt.Fprintf(&b, "<p>%s %016x</p>", strings.Repeat("a", 1000), rng.Uint64())
	}
	return b.Bytes()
}

func words(n int) string {
	var vocab [2000]string
	for i := range vocab {
		vocab[i] = fmt.Sprintf("w%x", rng.Uint32()%100000)
	}
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(vocab[rng.IntN(len(vocab))])
		b.WriteByte(' ')
	}
	return b.String()
}

type item struct {
	File   string `json:"file"`
	Expect string `json:"expect"` // "accept" or an error code
	Note   string `json:"note"`
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: genhostile DIR")
	}
	dir := os.Args[1]
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Fatal(err)
	}
	var list []item
	write := func(name, expect, note string, data []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			log.Fatal(err)
		}
		list = append(list, item{name, expect, note})
	}
	add := func(name, expect, note string, b book) { write(name, expect, note, pack(b.entries())) }
	extra := func(es ...entry) book { return book{extra: es} }
	file := func(name, data string) entry { return entry{name: name, data: []byte(data)} }

	write("not-a-zip.epub", "not_an_epub", "plain text", []byte("this is not a zip file\n"))
	add("wrong-mimetype.epub", "not_an_epub", "mimetype says something else", book{mimetype: "application/zip"})
	add("no-container.epub", "not_an_epub", "no META-INF/container.xml", book{noCont: true})
	add("no-opf.epub", "not_an_epub", "container points at a missing OPF", book{dropOPF: true})

	many := make([]entry, 10001)
	for i := range many {
		many[i] = file(fmt.Sprintf("x/%05d", i), "")
	}
	add("too-many-entries.epub", "book_too_complex", "over 10,000 entries", extra(many...))
	zeros := make([]byte, 1<<20)
	big := make([]entry, 1030)
	for i := range big {
		big[i] = entry{name: fmt.Sprintf("x/%04d.bin", i), data: zeros}
	}
	add("unpacks-over-1gib.epub", "book_too_large", "1,030 entries of 1 MiB", extra(big...))
	add("ratio-bomb.epub", "book_too_complex", "8 MiB of zeros", extra(entry{name: "OEBPS/z.bin", data: make([]byte, 8<<20)}))
	add("huge-xhtml.epub", "book_too_complex", "one XHTML entry over 10 MiB", extra(entry{name: "OEBPS/big.xhtml", data: padded(11 << 20)}))

	add("name-absolute.epub", "unsafe_archive", "absolute entry name", extra(file("/etc/cron.d/x", "x")))
	add("name-dotdot.epub", "unsafe_archive", "entry name with ..", extra(file("OEBPS/../../x", "x")))
	add("name-backslash.epub", "unsafe_archive", "backslash in entry name", extra(file(`OEBPS\x`, "x")))
	add("name-nul.epub", "unsafe_archive", "NUL in entry name", extra(file("OEBPS/x\x00.xhtml", "x")))
	add("name-case-duplicate.epub", "unsafe_archive", "same name after case folding", extra(file("OEBPS/CH1.xhtml", "x")))
	add("name-nfc-duplicate.epub", "unsafe_archive", "same name after NFC", extra(file("OEBPS/\u00e9.css", "a"), file("OEBPS/e\u0301.css", "b")))
	write("overlapping-entries.epub", "unsafe_archive", "two entries share bytes", overlap())
	add("symlink.epub", "unsafe_archive", "symbolic link entry", extra(entry{name: "OEBPS/link", data: []byte("/etc/passwd"), mode: fs.ModeSymlink | 0o777}))
	add("encrypted-flag.epub", "unsafe_archive", "zip encryption flag set", extra(entry{name: "OEBPS/s.bin", data: []byte("secret"), flags: 1}))

	enc := func(uri string) string {
		return `<?xml version="1.0"?><encryption xmlns="urn:oasis:names:tc:opendocument:xmlns:container" xmlns:e="http://www.w3.org/2001/04/xmlenc#"><e:EncryptedData><e:EncryptionMethod Algorithm="http://www.idpf.org/2008/embedding"/><e:CipherData><e:CipherReference URI="` + uri + `"/></e:CipherData></e:EncryptedData></encryption>`
	}
	add("drm-encryption.epub", "copy_protected", "encryption.xml covers a chapter", extra(file("META-INF/encryption.xml", enc("OEBPS/ch1.xhtml"))))
	add("drm-rights.epub", "copy_protected", "rights.xml present", extra(file("META-INF/rights.xml", "<rights/>")))
	add("obfuscated-font.epub", "accept", "encryption.xml covers only a font", extra(file("META-INF/encryption.xml", enc("OEBPS/f.otf")), file("OEBPS/f.otf", "not really a font")))

	add("huge-image.epub", "book_too_complex", "PNG header claims 60000 x 60000", extra(entry{name: "OEBPS/i.png", data: png(60000, 60000)}))
	add("empty-spine.epub", "book_too_complex", "no spine items", book{spine: -1})
	add("long-spine.epub", "book_too_complex", "5,001 spine items", book{spine: 5001})

	laughs := `<!DOCTYPE package [<!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;&a;&a;&a;&a;&a;&a;&a;"><!ENTITY c "&b;&b;&b;&b;&b;&b;&b;&b;&b;&b;"><!ENTITY d "&c;&c;&c;&c;&c;&c;&c;&c;&c;&c;">]>`
	ext := `<!DOCTYPE package [<!ENTITY x SYSTEM "file:///etc/passwd">]>`
	add("billion-laughs-opf.epub", "not_an_epub", "entity expansion in the OPF", book{prolog: laughs, title: "&d;"})
	add("external-entity-opf.epub", "not_an_epub", "external entity in the OPF", book{prolog: ext, title: "&x;"})
	for _, x := range []struct{ name, dtd, ref string }{{"billion-laughs-chapter", laughs, "&d;"}, {"external-entity-chapter", ext, "&x;"}} {
		es := book{}.entries()
		es[len(es)-1].data = []byte(`<?xml version="1.0"?>` + strings.Replace(x.dtd, "DOCTYPE package", "DOCTYPE html", 1) + `<html xmlns="http://www.w3.org/1999/xhtml"><body><p>` + x.ref + `</p></body></html>`)
		write(x.name+".epub", "accept", "entities in a chapter; readers must not expand or fetch", pack(es))
	}

	const canary = "http://canary.invalid/"
	const flag = "window.BABEL_CANARY=1;fetch('" + canary + "js')"
	client := func(name, note string, b book) { add(name+".epub", "accept", note, b) }
	client("script-everywhere", "scripts in every position", book{
		head:    `<script>` + flag + `</script><script src="s.js"></script>`,
		chapter: `<script>` + flag + `</script><p onclick="` + flag + `">x</p><img src="missing.png" onerror="` + flag + `" alt=""/><a href="javascript:` + flag + `">x</a><svg xmlns="http://www.w3.org/2000/svg" onload="` + flag + `"><script>` + flag + `</script></svg>`,
		extra:   []entry{file("OEBPS/s.js", flag)},
	})
	client("remote-image", "image from the network", book{chapter: `<img src="` + canary + `img" alt=""/>`})
	client("remote-css", "stylesheet import from the network", book{head: `<style>@import url("` + canary + `css"); body { background: url(` + canary + `bg) }</style><link rel="stylesheet" href="` + canary + `link.css"/><link rel="prefetch" href="` + canary + `prefetch"/>`})
	client("meta-refresh", "meta refresh", book{head: `<meta http-equiv="refresh" content="0;url=` + canary + `refresh"/>`})
	client("iframe", "iframe, object and embed", book{chapter: `<iframe src="` + canary + `frame"></iframe><object data="` + canary + `object"></object><embed src="` + canary + `embed"/>`})
	client("form", "form that posts out", book{chapter: `<form action="` + canary + `form" method="post"><input name="password" type="password"/><button>Send</button></form>`})
	client("base", "base element", book{head: `<base href="` + canary + `"/>`, chapter: `<img src="rel.png" alt=""/>`})
	client("bad-links", "javascript, intent, file and content links", book{chapter: `<p><a href="javascript:alert(1)">js</a> <a href="intent://x#Intent;scheme=http;end">intent</a> <a href="file:///etc/passwd">file</a> <a href="content://x/y">content</a> <a href="tel:123">tel</a></p>`})
	client("svg-chapter-script", "script inside inline SVG", book{chapter: `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><script>` + flag + `</script><image xlink:href="` + canary + `svgimg"/></svg>`})
	client("deep-nesting", "10,000 nested elements", book{chapter: strings.Repeat("<div>", 10000) + "x" + strings.Repeat("</div>", 10000)})
	client("long-paragraph", "one 5 MB paragraph", book{chapter: "<p>" + words(5<<20) + "</p>"})
	client("rtl-override-title", "right-to-left override in the title", book{title: "Safe\u202Egnp.exe"})
	client("html-title", "markup in the title", book{title: `&lt;img src=x onerror=alert(1)&gt;`})
	client("path-title", "path characters in the title", book{title: `../../etc/passwd`})
	client("lua-title", "Lua in the title", book{title: `"]]os.execute("x")--`})
	client("long-title", "5,000 character title", book{title: strings.Repeat("Long ", 1000)})

	// Cases for limits the first set did not prove.
	understated := pack(append(book{}.entries(), entry{name: "OEBPS/lie.bin", data: []byte(strings.Repeat("more than it says ", 100))}))
	last := bytes.LastIndex(understated, []byte{'P', 'K', 1, 2})
	binary.LittleEndian.PutUint32(understated[last+24:], 10)
	write("understated-size.epub", "not_an_epub", "an entry unpacks to more than its header says", understated)

	part := pack(append(book{}.entries(), entry{name: "OEBPS/a.txt", data: []byte(strings.Repeat("a", 100))}, entry{name: "OEBPS/b.txt", data: []byte(strings.Repeat("b", 100))}))
	last = bytes.LastIndex(part, []byte{'P', 'K', 1, 2})
	prev := bytes.LastIndex(part[:last], []byte{'P', 'K', 1, 2})
	binary.LittleEndian.PutUint32(part[prev+20:], binary.LittleEndian.Uint32(part[prev+20:])+40)
	write("partly-overlapping.epub", "unsafe_archive", "one entry runs into the next", part)

	dtd := func(root string) string { return strings.Replace(laughs, "DOCTYPE package", "DOCTYPE "+root, 1) }
	es := book{}.entries()
	es[1].data = []byte(dtd("container") + strings.Replace(strings.TrimPrefix(container, `<?xml version="1.0"?>`), `media-type=`, `id="&d;" media-type=`, 1))
	write("entity-container.epub", "not_an_epub", "entity expansion in container.xml", pack(es))
	add("entity-encryption.epub", "not_an_epub", "entity expansion in encryption.xml", extra(
		file("META-INF/encryption.xml", dtd("encryption")+`<encryption><EncryptedData><CipherData><CipherReference URI="&d;"/></CipherData></EncryptedData></encryption>`)))
	add("nested-encryption.epub", "copy_protected", "EncryptedData inside EncryptedData", extra(
		file("META-INF/encryption.xml", `<encryption>`+strings.Repeat("<EncryptedData>", 200)+strings.Repeat(`<CipherReference URI="f.otf"/>`, 20000)+strings.Repeat("</EncryptedData>", 200)+`</encryption>`)))
	var attrs strings.Builder
	for i := range 120_000 {
		fmt.Fprintf(&attrs, ` a%d=""`, i)
	}
	// The same flood, hidden behind quotes that only a naive scan would pair.
	for _, c := range [][2]string{{"attribute-flood-pi", "<?x ' ?>"}, {"attribute-flood-doctype", "<!DOCTYPE package [<!-- ' -->]>"}} {
		name, prefix := c[0], c[1]
		add(name+".epub", "book_too_complex", "120,000 attributes after a stray quote", book{prolog: prefix, title: "<x" + attrs.String() + "/>"})
	}
	add("attribute-flood.epub", "book_too_complex", "one element with 120,000 attributes", book{prolog: "<!-- x -->", title: "<x" + attrs.String() + "/>"})

	bigPNG := append(png(100, 100)[:33], padded(21<<20)...)
	add("image-over-20mib.epub", "book_too_complex", "PNG over 20 MiB", extra(entry{name: "OEBPS/i.png", data: bigPNG}))
	add("css-over-10mib.epub", "book_too_complex", "one CSS entry over 10 MiB", extra(entry{name: "OEBPS/big.css", data: padded(11 << 20)}))
	// A 12-bit JPEG, which many decoders can show and Go can't measure.
	jpeg12 := []byte{0xff, 0xd8, 0xff, 0xc1, 0x00, 0x0b, 12, 0xff, 0xff, 0xff, 0xff, 1, 1, 0x11, 0, 0xff, 0xd9}
	add("jpeg-12-bit.epub", "book_too_complex", "12-bit JPEG claiming 65535 x 65535", extra(entry{name: "OEBPS/i.jpg", data: jpeg12}))
	bmp := append([]byte("BM\x36\x00\x00\x00\x00\x00\x00\x00\x36\x00\x00\x00\x28\x00\x00\x00"), 0x60, 0xea, 0, 0, 0x60, 0xea, 0, 0)
	add("bmp-image.epub", "book_too_complex", "BMP claiming 60000 x 60000", extra(entry{name: "OEBPS/i.dat", data: bmp}))

	j, _ := json.MarshalIndent(list, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), append(j, '\n'), 0o644); err != nil {
		log.Fatal(err)
	}
}

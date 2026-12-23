package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"html"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Opening lines of books long in the public domain, for development.
var samples = []struct{ title, author, text string }{
	{"Pride and Prejudice", "Jane Austen", "It is a truth universally acknowledged, that a single man in possession of a good fortune, must be in want of a wife."},
	{"Moby-Dick", "Herman Melville", "Call me Ishmael. Some years ago—never mind how long precisely—having little or no money in my purse, I thought I would sail about a little."},
	{"A Tale of Two Cities", "Charles Dickens", "It was the best of times, it was the worst of times, it was the age of wisdom, it was the age of foolishness."},
}

func sampleEPUB(title, author, text string) ([]byte, error) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	add := func(name, body string, method uint16) error {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err == nil {
			_, err = w.Write([]byte(body))
		}
		return err
	}
	t, a := html.EscapeString(title), html.EscapeString(author)
	chapter := func(n string) string {
		return `<?xml version="1.0" encoding="utf-8"?><html xmlns="http://www.w3.org/1999/xhtml"><head><title>` + t + `</title></head><body><h1>Chapter ` + n + `</h1>` +
			strings.Repeat("<p>"+html.EscapeString(text)+"</p>\n", 40) + `</body></html>`
	}
	err := errors.Join(
		add("mimetype", "application/epub+zip", zip.Store),
		add("META-INF/container.xml", `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="c.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`, zip.Deflate),
		add("c.opf", `<?xml version="1.0" encoding="utf-8"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:identifier id="id">urn:babel:sample</dc:identifier><dc:title>`+t+`</dc:title><dc:creator>`+a+`</dc:creator><dc:language>en</dc:language></metadata><manifest><item id="a" href="a.xhtml" media-type="application/xhtml+xml"/><item id="b" href="b.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="a"/><itemref idref="b"/></spine></package>`, zip.Deflate),
		add("a.xhtml", chapter("1"), zip.Deflate),
		add("b.xhtml", chapter("2"), zip.Deflate),
		z.Close(),
	)
	return buf.Bytes(), err
}

// devBooks puts sample books in an empty books folder.
func devBooks(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(entries) > 0 {
		return nil
	}
	for _, s := range samples {
		data, err := sampleEPUB(s.title, s.author, s.text)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, s.title+".epub"), data, 0o600); err != nil {
			return err
		}
	}
	return nil
}

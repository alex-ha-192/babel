package locate

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type corpus struct {
	Books []struct {
		File  string
		Cases []testCase
	}
}

type testCase struct {
	ID, Kind, Href string
	Xpointer       string `json:"xpointer"`
	End            string `json:"xpointer_end"`
	Text           struct{ Before, Exact, After string }
}

var prefix = regexp.MustCompile(`^/body/DocFragment(\[\d+\])?/body`)

// TestCorpus runs every case the real engine answered.
func TestCorpus(t *testing.T) {
	files, _ := filepath.Glob("../../../testdata/xpointer/cases/*.json")
	if len(files) == 0 {
		t.Fatal("no cases")
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var all corpus
		if err := json.Unmarshal(data, &all); err != nil {
			t.Fatal(err)
		}
		total, wrong := 0, map[string]int{}
		for _, b := range all.Books {
			z, err := zip.OpenReader("../../../testdata/xpointer/" + b.File)
			if err != nil {
				t.Fatal(err)
			}
			chapters := map[string]*Chapter{}
			for _, tc := range b.Cases {
				c := chapters[tc.Href]
				if c == nil {
					f, err := z.Open(tc.Href)
					if err != nil {
						t.Fatal(err)
					}
					data, _ := io.ReadAll(f)
					if c, err = Parse(data); err != nil {
						t.Fatal(tc.Href, err)
					}
					chapters[tc.Href] = c
				}
				total++
				exact := Canon(tc.Text.Exact)
				cut := prefix.FindString(tc.Xpointer)
				start, ok := c.At(tc.Xpointer[len(cut):])
				report := func(kind string, format string, args ...any) {
					if wrong[kind]++; wrong[kind] <= 6 {
						t.Errorf("%s: "+format, append([]any{tc.ID}, args...)...)
					}
				}
				if !ok && c.split() {
					continue
				}
				if !ok || !c.Has(start, exact) {
					got := ""
					if ok {
						got = string(c.canon[start:min(start+20, len(c.canon))])
					}
					report("to text", "%s gave %q (%v), want %.40q", tc.Xpointer, got, ok, string(exact))
					continue
				}
				if tc.End != "" {
					end, ok := c.At(tc.End[len(cut):])
					if !ok || end-start != len(exact) && len(exact) < 10000 {
						report("end", "%s gave %d, want %d", tc.End, end-start, len(exact))
					}
				}
				// And back again, as for a phone: from the quote to the pointer.
				found, sure, ok := c.Find(tc.Text.Before, tc.Text.Exact, tc.Text.After, start)
				if !ok {
					report("find", "quote not found")
					continue
				}
				if !sure {
					continue // marked approximate
				}
				if p, ok := c.Start(found); ok && cut+p != tc.Xpointer {
					report("start", "pointer %s, engine %s", cut+p, tc.Xpointer)
				}
				if tc.End != "" {
					if p, ok := c.End(found + len(exact)); ok && cut+p != tc.End {
						report("end pointer", "pointer %s, engine %s", cut+p, tc.End)
					}
				}
			}
			z.Close()
		}
		t.Log(filepath.Base(file), total, "cases", wrong)
	}
}

type testBook struct {
	spine    []string
	chapters []*Chapter
}

func (b *testBook) SHA256() string  { return "sum" }
func (b *testBook) Spine() []string { return b.spine }
func (b *testBook) Chapter(i int) (*Chapter, error) {
	return b.chapters[i], nil
}
func (b *testBook) Lengths() []int {
	out := make([]int, len(b.chapters))
	for i, c := range b.chapters {
		out[i] = c.Len()
	}
	return out
}

// TestConvertCorpus sends every case from the Kobo to the server, and what
// comes out from the phone back again. Exact answers must be right.
func TestConvertCorpus(t *testing.T) {
	data, err := os.ReadFile("../../../testdata/xpointer/cases/v2026.07.1.json")
	if err != nil {
		t.Fatal(err)
	}
	var all corpus
	if err := json.Unmarshal(data, &all); err != nil {
		t.Fatal(err)
	}
	var total, fromKobo, fromPhone, back int
	for _, raw := range all.Books {
		z, err := zip.OpenReader("../../../testdata/xpointer/" + raw.File)
		if err != nil {
			t.Fatal(err)
		}
		book := &testBook{}
		for _, tc := range raw.Cases {
			i, _, ok := split(tc.Xpointer)
			if !ok {
				t.Fatal(tc.Xpointer)
			}
			for len(book.spine) <= i {
				book.spine = append(book.spine, "")
				book.chapters = append(book.chapters, &Chapter{})
			}
			if book.spine[i] == "" {
				f, err := z.Open(tc.Href)
				if err != nil {
					t.Fatal(err)
				}
				xhtml, _ := io.ReadAll(f)
				book.spine[i] = tc.Href
				if book.chapters[i], err = Parse(xhtml); err != nil {
					t.Fatal(err)
				}
			}
		}
		z.Close()
		for _, tc := range raw.Cases {
			total++
			index, _, _ := split(tc.Xpointer)
			text := &Text{tc.Text.Before, tc.Text.Exact, tc.Text.After}
			highlight := tc.End != ""
			kobo := Convert(book, Locator{FileSHA256: "sum", SpineIndex: index, Text: text, XPointer: tc.Xpointer, XPointerEnd: tc.End}, highlight)
			if kobo.Precision != Exact {
				continue
			}
			fromKobo++
			c := book.chapters[index]
			at := int(*kobo.Progression*float64(c.Len()) + 0.5)
			if !c.Has(at, Canon(text.Exact)) || kobo.Href != tc.Href {
				t.Errorf("%s: phone would be sent to the wrong place", tc.ID)
			}
			phone := Convert(book, Locator{FileSHA256: "sum", SpineIndex: index, Href: tc.Href, Progression: kobo.Progression, Text: text}, highlight)
			if phone.Precision != Exact {
				continue
			}
			fromPhone++
			if phone.XPointer == "" {
				continue
			}
			back++
			// Where the file has one chapter the engine leaves out the number.
			want, wantEnd := tc.Xpointer, tc.End
			if len(book.spine) == 1 {
				want, wantEnd = strings.Replace(want, "DocFragment[1]", "DocFragment", 1), strings.Replace(wantEnd, "DocFragment[1]", "DocFragment", 1)
			}
			if phone.XPointer != want || phone.XPointerEnd != wantEnd {
				t.Errorf("%s: exact but wrong: %s %s, engine %s %s", tc.ID, phone.XPointer, phone.XPointerEnd, want, wantEnd)
			}
		}
	}
	t.Logf("%d cases; exact from Kobo %d, from phone %d, with a pointer %d", total, fromKobo, fromPhone, back)
	// Falling back to approximate is allowed, but not as a habit.
	if fromKobo*100 < total*95 || back*100 < total*80 {
		t.Error("too many approximate answers")
	}
}

func (c *Chapter) split() bool {
	return slices.ContainsFunc(c.nodes, func(n *node) bool { return n.split })
}

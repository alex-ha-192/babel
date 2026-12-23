package locate

import "testing"

// FuzzConvert checks that no chapter and no locator can make conversion panic.
func FuzzConvert(f *testing.F) {
	f.Add(`<html><body><p>One <em>two</em> three.</p></body></html>`, "/body/DocFragment/body/p/text().2", "two", 0.5)
	f.Add(`<body><pre>  a
b</pre><!-- c --><p style="display: none">d</p>&nbsp;<br></body>`, "/body/DocFragment[1]/body/pre/text()[1].3", "b", -1.0)
	f.Fuzz(func(t *testing.T, xhtml, xpointer, quote string, progression float64) {
		c, err := Parse([]byte(xhtml))
		if err != nil {
			return
		}
		b := &testBook{spine: []string{"c"}, chapters: []*Chapter{c}}
		for _, highlight := range []bool{false, true} {
			Convert(b, Locator{FileSHA256: "sum", XPointer: xpointer, XPointerEnd: xpointer, Text: &Text{Exact: quote}}, highlight)
			Convert(b, Locator{FileSHA256: "sum", Progression: &progression, Text: &Text{Exact: quote}}, highlight)
		}
	})
}

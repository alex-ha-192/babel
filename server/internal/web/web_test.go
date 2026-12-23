package web

import (
	"io/fs"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// TestNoMarkupSinks covers the script half of S-19 and the rule against inline
// script and style.
func TestNoMarkupSinks(t *testing.T) {
	sinks := regexp.MustCompile(`innerHTML|outerHTML|insertAdjacentHTML|document\.write|\beval\b|new Function|DOMParser|createContextualFragment|srcdoc|setAttribute\(\s*["'](on|style)`)
	inline := regexp.MustCompile(`(?i)\sstyle=|\son[a-z]+=|<script>|<style|javascript:`)
	external := regexp.MustCompile(`(src|href)="(https?:)?//|url\(\s*["']?(https?:)?//|@import`)
	fs.WalkDir(files, ".", func(p string, d fs.DirEntry, err error) error {
		if d.IsDir() || strings.HasSuffix(p, ".woff2") || strings.HasSuffix(p, ".txt") {
			return nil
		}
		b, _ := files.ReadFile(p)
		if m := sinks.Find(b); m != nil {
			t.Error(p, "uses", string(m))
		}
		if m := external.Find(b); m != nil {
			t.Error(p, "loads from elsewhere:", string(m))
		}
		if strings.HasSuffix(p, ".html") {
			if m := inline.Find(b); m != nil {
				t.Error(p, "has inline", string(m))
			}
		}
		return nil
	})
}

func TestServesOnlyItsOwnFiles(t *testing.T) {
	for path, want := range map[string]int{"/": 200, "/static/app.js": 200, "/static/../web.go": 404, "/static/": 404, "/web.go": 404, "/static/x": 404} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/", nil)
		r.URL.Path = path
		Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Error(path, w.Code)
		}
	}
}

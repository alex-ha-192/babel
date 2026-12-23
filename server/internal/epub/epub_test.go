package epub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

const hostile = "../../../testdata/hostile"

func check(data []byte) (*Book, error) {
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	return Check(ctx, bytes.NewReader(data), int64(len(data)))
}

// TestHostile covers S-14, S-15 and S-16.
func TestHostile(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(hostile, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var list []struct{ File, Expect string }
	if err := json.Unmarshal(raw, &list); err != nil || len(list) < 40 {
		t.Fatal(err, len(list))
	}
	for _, c := range list {
		data, err := os.ReadFile(filepath.Join(hostile, c.File))
		if err != nil {
			t.Fatal(err)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err = check(data)
		runtime.ReadMemStats(&after)
		got := "accept"
		var e *Error
		if errors.As(err, &e) {
			got = e.Code
		} else if err != nil {
			got = err.Error()
		}
		if got != c.Expect {
			t.Errorf("%s: got %s (%v), want %s", c.File, got, err, c.Expect)
		}
		// Everything allocated, including what was freed, stays far below the limit.
		if used := after.TotalAlloc - before.TotalAlloc; used > 256<<20 {
			t.Errorf("%s: allocated %d MiB", c.File, used>>20)
		}
	}
}

func TestISBN(t *testing.T) {
	for in, want := range map[string]string{
		"urn:isbn:978-0-306-40615-7": "9780306406157", "0-306-40615-2": "0306406152",
		"9780306406158": "", "1234567890123": "", "hello": "",
	} {
		if got := ISBN(in); got != want {
			t.Error(in, got)
		}
	}
}

func FuzzCheck(f *testing.F) {
	for _, n := range []string{"obfuscated-font.epub", "symlink.epub", "overlapping-entries.epub", "form.epub"} {
		data, err := os.ReadFile(filepath.Join(hostile, n))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 1<<20 {
			check(data)
		}
	})
}

func FuzzPackage(f *testing.F) {
	f.Add([]byte(`<package><metadata><title>a</title></metadata><manifest/><spine/></package>`))
	f.Fuzz(func(t *testing.T, data []byte) { parseXML(context.Background(), data) })
}

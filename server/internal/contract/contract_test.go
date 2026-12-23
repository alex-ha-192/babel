package contract

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

type golden struct {
	Name    string `json:"name"`
	Invalid bool   `json:"invalid_request"`
	Request struct {
		Method string `json:"method"`
		Path   string `json:"path"`
		Auth   string `json:"auth"`
		Body   any    `json:"body"`
	} `json:"request"`
	Response struct {
		Status int `json:"status"`
		Body   any `json:"body"`
	} `json:"response"`
}

func TestGoldenFiles(t *testing.T) {
	spec, err := Load("../../../docs/plan/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob("../../../testdata/contract/*.json")
	if err != nil || len(files) == 0 {
		t.Fatal("no golden files", err)
	}
	covered, codes := map[string]bool{}, map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var g golden
		if err := json.Unmarshal(b, &g); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if g.Name+".json" != filepath.Base(f) {
			t.Errorf("%s: name does not match the file", f)
		}
		path, ok := cutPrefix(g.Request.Path)
		if !ok {
			t.Errorf("%s: path lacks /api/v1", f)
			continue
		}
		op, ok := spec.Match(g.Request.Method, path)
		if !ok {
			t.Errorf("%s: no operation for %s %s", f, g.Request.Method, path)
			continue
		}
		if g.Response.Status < 300 {
			covered[op] = true
		}
		if g.Request.Body != nil || spec.jsonSchema(obj(spec.operation(op)["requestBody"])) != nil && g.Response.Status < 300 {
			err := spec.CheckRequest(op, g.Request.Body)
			if g.Invalid && err == nil {
				t.Errorf("%s: request should be invalid", f)
			} else if !g.Invalid && err != nil {
				t.Errorf("%s: %v", f, err)
			}
		}
		if err := spec.CheckResponse(op, g.Response.Status, g.Response.Body); err != nil {
			t.Errorf("%s: %v", f, err)
		}
		if g.Response.Status >= 400 {
			if e := obj(obj(g.Response.Body)["error"]); e != nil {
				codes[e["code"].(string)] = true
			}
		}
	}
	for _, op := range spec.Operations() {
		if !covered[op] {
			t.Errorf("no successful golden case for %s", op)
		}
	}
	for _, c := range obj(obj(obj(obj(spec.doc["components"])["schemas"])["Error"])["properties"])["error"].(node)["properties"].(node)["code"].(node)["enum"].([]any) {
		if !codes[c.(string)] {
			t.Errorf("no golden case for error code %s", c)
		}
	}
}

func cutPrefix(p string) (string, bool) {
	const prefix = "/api/v1"
	if len(p) < len(prefix) || p[:len(prefix)] != prefix {
		return "", false
	}
	return p[len(prefix):], true
}

// The checker must actually reject things.
func TestRejects(t *testing.T) {
	spec, err := Load("../../../docs/plan/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]struct{ schema, body string }{
		"unknown field": {"Credentials", `{"username":"a","password":"b","x":1}`},
		"missing":       {"Credentials", `{"username":"a"}`},
		"bad uuid":      {"Uuid", `"ABC"`},
		"bad time":      {"Time", `"2027-01-01T00:00:00Z"`},
		"range":         {"Fraction", `1.5`},
		"bad op":        {"Op", `{"type":"position"}`},
	} {
		var x any
		if err := json.Unmarshal([]byte(v.body), &x); err != nil {
			t.Fatal(err)
		}
		if spec.Schema(v.schema, x) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

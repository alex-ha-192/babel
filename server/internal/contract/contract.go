// Package contract checks requests and responses against docs/plan/openapi.yaml.
// It is only used by tests.
package contract

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

type node = map[string]any

// Spec is a parsed OpenAPI document.
type Spec struct{ doc node }

// Load reads an OpenAPI YAML file.
func Load(path string) (*Spec, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var d node
	if err := yaml.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	return &Spec{d}, nil
}

func obj(v any) node { m, _ := v.(node); return m }

func (s *Spec) deref(n node) node {
	for {
		ref, ok := n["$ref"].(string)
		if !ok {
			return n
		}
		cur := s.doc
		for _, p := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
			cur = obj(cur[p])
		}
		if cur == nil {
			panic("contract: broken $ref " + ref)
		}
		n = cur
	}
}

// Operations lists every "METHOD /template" in the document.
func (s *Spec) Operations() []string {
	var out []string
	for path, v := range obj(s.doc["paths"]) {
		for method := range obj(v) {
			if method != "parameters" {
				out = append(out, strings.ToUpper(method)+" "+path)
			}
		}
	}
	slices.Sort(out)
	return out
}

// Match finds the operation for a method and a path without the /api/v1 prefix.
func (s *Spec) Match(method, path string) (string, bool) {
	path, _, _ = strings.Cut(path, "?")
	got := strings.Split(path, "/")
	best, bestVars := "", math.MaxInt
	for tmpl := range obj(s.doc["paths"]) {
		want := strings.Split(tmpl, "/")
		if len(want) != len(got) || obj(obj(s.doc["paths"])[tmpl])[strings.ToLower(method)] == nil {
			continue
		}
		vars, ok := 0, true
		for i := range want {
			if strings.HasPrefix(want[i], "{") {
				vars++
			} else if want[i] != got[i] {
				ok = false
			}
		}
		if ok && vars < bestVars {
			best, bestVars = tmpl, vars
		}
	}
	return strings.ToUpper(method) + " " + best, best != ""
}

func (s *Spec) operation(op string) node {
	method, path, _ := strings.Cut(op, " ")
	return obj(obj(obj(s.doc["paths"])[path])[strings.ToLower(method)])
}

func (s *Spec) jsonSchema(n node) node {
	return obj(obj(obj(s.deref(n)["content"])["application/json"])["schema"])
}

// CheckRequest validates a JSON request body for an operation.
func (s *Spec) CheckRequest(op string, body any) error {
	rb := obj(s.operation(op)["requestBody"])
	sc := s.jsonSchema(rb)
	if sc == nil {
		if body != nil {
			return fmt.Errorf("%s takes no JSON body", op)
		}
		return nil
	}
	if body == nil {
		return fmt.Errorf("%s needs a body", op)
	}
	return s.check(sc, body, "request")
}

// CheckResponse validates a JSON response body for an operation and status.
func (s *Spec) CheckResponse(op string, status int, body any) error {
	responses := obj(s.operation(op)["responses"])
	r := obj(responses[strconv.Itoa(status)])
	if r == nil && status >= 400 {
		r = obj(responses["default"])
	}
	if r == nil {
		return fmt.Errorf("%s does not document status %d", op, status)
	}
	sc := s.jsonSchema(r)
	if sc == nil {
		if body != nil && obj(s.deref(r)["content"]) == nil {
			return fmt.Errorf("%s %d has no body in the contract", op, status)
		}
		return nil
	}
	if body == nil {
		return fmt.Errorf("%s %d needs a body", op, status)
	}
	return s.check(sc, body, "response")
}

// Schema validates a value against a named component schema.
func (s *Spec) Schema(name string, v any) error {
	return s.check(node{"$ref": "#/components/schemas/" + name}, v, name)
}

func typeOK(t string, v any) bool {
	switch t {
	case "object":
		_, ok := v.(node)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "number":
		_, ok := v.(float64)
		return ok
	case "integer":
		f, ok := v.(float64)
		return ok && f == math.Trunc(f)
	case "null":
		return v == nil
	}
	return false
}

func num(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}

func strs(v any) []string {
	if one, ok := v.(string); ok {
		return []string{one}
	}
	var out []string
	list, _ := v.([]any)
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

// check supports the subset of JSON Schema that openapi.yaml uses.
func (s *Spec) check(sc node, v any, at string) error {
	sc = s.deref(sc)
	if alts, ok := sc["oneOf"].([]any); ok {
		var errs []string
		n := 0
		for _, a := range alts {
			if err := s.check(obj(a), v, at); err != nil {
				errs = append(errs, err.Error())
			} else {
				n++
			}
		}
		if n != 1 {
			return fmt.Errorf("%s: matches %d of oneOf: %s", at, n, strings.Join(errs, "; "))
		}
		return nil
	}
	if types := strs(sc["type"]); len(types) > 0 {
		if !slices.ContainsFunc(types, func(t string) bool { return typeOK(t, v) }) {
			return fmt.Errorf("%s: want %v, got %T", at, types, v)
		}
	}
	if c, ok := sc["const"]; ok && c != v {
		return fmt.Errorf("%s: want %v", at, c)
	}
	if e, ok := sc["enum"].([]any); ok && !slices.Contains(e, v) {
		return fmt.Errorf("%s: %v not in enum", at, v)
	}
	switch x := v.(type) {
	case string:
		n := float64(utf8.RuneCountInString(x))
		if m, ok := num(sc["maxLength"]); ok && n > m {
			return fmt.Errorf("%s: too long", at)
		}
		if m, ok := num(sc["minLength"]); ok && n < m {
			return fmt.Errorf("%s: too short", at)
		}
		if p, ok := sc["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(x) {
			return fmt.Errorf("%s: %q does not match %s", at, x, p)
		}
		if sc["format"] == "date-time" {
			if _, err := time.Parse("2006-01-02T15:04:05.000Z", x); err != nil {
				return fmt.Errorf("%s: %q is not UTC with milliseconds", at, x)
			}
		}
	case float64:
		if m, ok := num(sc["minimum"]); ok && x < m {
			return fmt.Errorf("%s: below minimum", at)
		}
		if m, ok := num(sc["maximum"]); ok && x > m {
			return fmt.Errorf("%s: above maximum", at)
		}
	case []any:
		if m, ok := num(sc["maxItems"]); ok && float64(len(x)) > m {
			return fmt.Errorf("%s: too many items", at)
		}
		if items := obj(sc["items"]); items != nil {
			for i, e := range x {
				if err := s.check(items, e, fmt.Sprintf("%s[%d]", at, i)); err != nil {
					return err
				}
			}
		}
	case node:
		for _, r := range strs(sc["required"]) {
			if _, ok := x[r]; !ok {
				return fmt.Errorf("%s: missing %q", at, r)
			}
		}
		props := obj(sc["properties"])
		for k, e := range x {
			p := obj(props[k])
			if p == nil {
				if sc["additionalProperties"] == false {
					return fmt.Errorf("%s: unknown field %q", at, k)
				}
				continue
			}
			if err := s.check(p, e, at+"."+k); err != nil {
				return err
			}
		}
	}
	return nil
}

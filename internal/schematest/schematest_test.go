package schematest

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// validate checks doc against schema for the keywords the schemas/ files use:
// type, const, enum, required, properties, additionalProperties, items,
// oneOf, minLength, minimum and exclusiveMaximum. It returns the first problem.
func validate(schema map[string]any, doc any, path string) error {
	if c, ok := schema["const"]; ok && fmt.Sprint(c) != fmt.Sprint(doc) {
		return fmt.Errorf("%s: want const %v, got %v", path, c, doc)
	}
	if e, ok := schema["enum"].([]any); ok {
		found := false
		for _, v := range e {
			found = found || fmt.Sprint(v) == fmt.Sprint(doc)
		}
		if !found {
			return fmt.Errorf("%s: %v is not one of %v", path, doc, e)
		}
	}
	if t, ok := schema["type"]; ok {
		types := []string{}
		switch x := t.(type) {
		case string:
			types = append(types, x)
		case []any:
			for _, v := range x {
				types = append(types, v.(string))
			}
		}
		if !slices.ContainsFunc(types, func(ty string) bool { return isType(ty, doc) }) {
			return fmt.Errorf("%s: %T does not match type %v", path, doc, types)
		}
	}
	if n, ok := doc.(float64); ok {
		if m, ok := schema["minimum"].(float64); ok && n < m {
			return fmt.Errorf("%s: %v < minimum %v", path, n, m)
		}
		if m, ok := schema["exclusiveMaximum"].(float64); ok && n >= m {
			return fmt.Errorf("%s: %v >= exclusiveMaximum %v", path, n, m)
		}
	}
	if s, ok := doc.(string); ok {
		if m, ok := schema["minLength"].(float64); ok && float64(len(s)) < m {
			return fmt.Errorf("%s: string shorter than %v", path, m)
		}
	}
	if obj, ok := doc.(map[string]any); ok {
		if err := validateObject(schema, obj, path); err != nil {
			return err
		}
	}
	if arr, ok := doc.([]any); ok {
		if items, ok := schema["items"].(map[string]any); ok {
			for i, el := range arr {
				if err := validate(items, el, fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
		}
	}
	if alts, ok := schema["oneOf"].([]any); ok {
		matches := 0
		for _, a := range alts {
			if validate(a.(map[string]any), doc, path) == nil {
				matches++
			}
		}
		if matches != 1 {
			return fmt.Errorf("%s: matches %d of the oneOf alternatives, want exactly 1", path, matches)
		}
	}
	return nil
}

func validateObject(schema map[string]any, obj map[string]any, path string) error {
	props, _ := schema["properties"].(map[string]any)
	if req, ok := schema["required"].([]any); ok {
		for _, r := range req {
			if _, ok := obj[r.(string)]; !ok {
				return fmt.Errorf("%s: missing required %q", path, r)
			}
		}
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		sub, known := props[k].(map[string]any)
		if !known {
			if schema["additionalProperties"] == false {
				return fmt.Errorf("%s: unexpected property %q", path, k)
			}
			continue
		}
		if err := validate(sub, obj[k], path+"."+k); err != nil {
			return err
		}
	}
	return nil
}

func isType(t string, v any) bool {
	switch t {
	case "object":
		_, ok := v.(map[string]any)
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
	case "null":
		return v == nil
	case "number":
		_, ok := v.(float64)
		return ok
	case "integer":
		f, ok := v.(float64)
		return ok && f == float64(int64(f))
	}
	return false
}

func loadSchema(t *testing.T, name string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "schemas", name))
	if err != nil {
		t.Fatal(err)
	}
	var s map[string]any
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("%s is not valid JSON: %v", name, err)
	}
	return s
}

func decode(t *testing.T, data []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, data)
	}
	return v
}

func golden(t *testing.T, pkg, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", pkg, "testdata", "golden", name))
	if err != nil {
		t.Fatalf("golden fixture missing (run the %s tests with -update): %v", pkg, err)
	}
	return b
}

func lines(b []byte) [][]byte {
	var out [][]byte
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if len(sc.Bytes()) > 0 {
			out = append(out, append([]byte(nil), sc.Bytes()...))
		}
	}
	return out
}

func TestGoldenFixturesMatchSchemas(t *testing.T) {
	t.Parallel()
	tests := []struct {
		schema, pkg, file string
		jsonl             bool
	}{
		{"case.schema.json", "cases", "cases.jsonl", true},
		{"recorded-from.schema.json", "cases", "recorded-from.json", false},
		{"manifest.schema.json", "manifest", "manifest.json", false},
		{"audit.schema.json", "audit", "audit.jsonl", true},
		{"analyze.schema.json", "analyze", "analyze.json", false},
	}
	for _, tc := range tests {
		t.Run(tc.file, func(t *testing.T) {
			t.Parallel()
			schema := loadSchema(t, tc.schema)
			data := golden(t, tc.pkg, tc.file)
			docs := [][]byte{data}
			if tc.jsonl {
				docs = lines(data)
			}
			if len(docs) == 0 {
				t.Fatal("empty fixture")
			}
			for i, d := range docs {
				if err := validate(schema, decode(t, d), "$"); err != nil {
					t.Errorf("%s #%d: %v", tc.file, i+1, err)
				}
			}
		})
	}
}

// TestValidatorRejects keeps the small validator honest: a schema that cannot
// fail would make the fixture test meaningless.
func TestValidatorRejects(t *testing.T) {
	t.Parallel()
	schema := loadSchema(t, "case.schema.json")
	good := `{"v":1,"id":"a","fn":"f","args":[],"result":{"ok":1},"args_after":[],"stdout":"","source":"fuzz"}`
	if err := validate(schema, decode(t, []byte(good)), "$"); err != nil {
		t.Fatalf("good case rejected: %v", err)
	}
	bad := map[string]string{
		"wrong version":    strings.Replace(good, `"v":1`, `"v":2`, 1),
		"unknown property": strings.Replace(good, `"v":1`, `"v":1,"x":0`, 1),
		"missing field":    strings.Replace(good, `"stdout":"",`, ``, 1),
		"bad source":       strings.Replace(good, `"fuzz"`, `"dream"`, 1),
		"ok and err":       strings.Replace(good, `{"ok":1}`, `{"ok":1,"err":{"type":"E","message":""}}`, 1),
		"empty result":     strings.Replace(good, `{"ok":1}`, `{}`, 1),
		"args not array":   strings.Replace(good, `"args":[]`, `"args":{}`, 1),
		"empty id":         strings.Replace(good, `"id":"a"`, `"id":""`, 1),
	}
	for name, doc := range bad {
		if validate(schema, decode(t, []byte(doc)), "$") == nil {
			t.Errorf("%s: schema accepted a bad case", name)
		}
	}
	tol := loadSchema(t, "manifest.schema.json")["properties"].(map[string]any)["float_tolerance"].(map[string]any)
	for _, v := range []any{1.0, -0.5, "x"} {
		if validate(tol, v, "$") == nil {
			t.Errorf("float_tolerance accepted %v", v)
		}
	}
	for _, v := range []any{nil, 0.0, 1e-9} {
		if err := validate(tol, v, "$"); err != nil {
			t.Errorf("float_tolerance rejected %v: %v", v, err)
		}
	}
}

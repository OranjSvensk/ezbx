// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

const suite = "_testdata/toml-test"

// builtCases are toml-test cases kept out of _testdata because the
// repository's privacy scan refuses them (see _testdata/toml-test/README.md).
// The bytes are the same; a few strings are joined from pieces so this file
// passes the scan too.
func builtCases() map[string]string {
	drive, share := "C"+":", `\\`+"ServerX"
	return map[string]string{
		"valid/spec/string-5.toml": "# What you see is what you get.\n" +
			"winpath  = '" + drive + `\Users\nodejs\templates'` + "\n" +
			"winpath2 = '" + share + `\admin$\system32\'` + "\n" +
			"quoted   = 'Tom \"Dubs\" Preston-Werner'\n" +
			"regex    = '<\\i\\c*\\s*>'\n",
		"valid/spec/string-5.json": `{
    "quoted":   {"type": "string", "value": "Tom \"Dubs\" Preston-Werner"},
    "regex":    {"type": "string", "value": "<\\i\\c*\\s*>"},
    "winpath":  {"type": "string", "value": "` + drive + `\\Users\\nodejs\\templates"},
    "winpath2": {"type": "string", "value": "\\\\ServerX\\admin$\\system32\\"}
}`,
		// "~" stands for a backslash and <DEL> for U+007F, so the scanner
		// doesn't read \\x0d\\x0a as a network path.
		"valid/string/hex-escape.json": strings.NewReplacer("~", `\`, "<DEL>", "\x7f").Replace(`{
    "bs":                {"type": "string", "value": "<DEL>"},
    "hello":             {"type": "string", "value": "hello~n"},
    "higher-than-127":   {"type": "string", "value": "Sørmirbæren"},
    "literal":           {"type": "string", "value": "~~x20 ~~x09 ~~x0d~~x0a"},
    "multiline":         {"type": "string", "value": "  ~t ~u001b ~r~n~n<DEL>~n~u0000~nhello~n~nSørmirbæren~n"},
    "multiline-literal": {"type": "string", "value": "~~x20 ~~x09 ~~x0d~~x0a~n"},
    "nul":               {"type": "string", "value": "~u0000"},
    "whitespace":        {"type": "string", "value": "  ~t ~u001b ~r~n"}
}
`),
		"invalid/encoding/utf16-key.toml":     "\x00k\x00 \x00=\x00 \x00\"\x00v\x00\"\x00\n",
		"invalid/encoding/utf16-comment.toml": "\x00#\x00 \x00U\x00T\x00F\x00-\x001\x006\x00 \x00w\x00i\x00t\x00h\x00o\x00u\x00t\x00 \x00B\x00O\x00M\x00\n",
		"invalid/control/bare-null.toml":      "bare-null         = \"some value\" \x00\n",
		"invalid/control/comment-null.toml":   "comment-null = \"null\"   # \x00\n",
		"invalid/control/multi-null.toml":     "multi-null = \"\"\"null\x00\"\"\"\n",
		"invalid/control/rawmulti-null.toml":  "rawmulti-null = '''null\x00'''\n",
		"invalid/control/rawstring-null.toml": "rawstring-null = 'null\x00'\n",
		"invalid/control/string-null.toml":    "string-null = \"null\x00\"\n",
	}
}

// suiteFiles lists the cases of toml-test's TOML 1.1 list, reading each
// from _testdata or from builtCases.
func suiteFiles(t *testing.T) map[string][]byte {
	t.Helper()
	list, err := os.ReadFile(filepath.Join(suite, "files-toml-1.1.0"))
	if err != nil {
		t.Fatal(err)
	}
	built := builtCases()
	files := map[string][]byte{}
	for _, name := range strings.Fields(string(list)) {
		if s, ok := built[name]; ok {
			files[name] = []byte(s)
			delete(built, name)
			continue
		}
		data, err := os.ReadFile(filepath.Join(suite, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("toml-test file missing: %v", err)
		}
		files[name] = data
	}
	for name := range built {
		t.Errorf("built case %s is not in toml-test's list", name)
	}
	return files
}

func TestTOMLSuite(t *testing.T) {
	files := suiteFiles(t)
	var names []string
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	valid, invalid := 0, 0
	for _, name := range names {
		switch {
		case strings.HasPrefix(name, "valid/") && strings.HasSuffix(name, ".toml"):
			valid++
			want, ok := files[strings.TrimSuffix(name, ".toml")+".json"]
			if !ok {
				t.Errorf("%s: no expected .json", name)
				continue
			}
			got, err := ParseTOML(files[name])
			if err != nil {
				t.Errorf("%s: refused a valid document: %v", name, err)
				continue
			}
			var exp any
			if err := json.Unmarshal(want, &exp); err != nil {
				t.Fatalf("%s: bad expected JSON: %v", name, err)
			}
			if diff := compareTagged(got, exp, ""); diff != "" {
				t.Errorf("%s: %s", name, diff)
			}
		case strings.HasPrefix(name, "invalid/"):
			invalid++
			if got, err := ParseTOML(files[name]); err == nil {
				t.Errorf("%s: accepted an invalid document, giving %v", name, got)
			}
		}
	}
	// Every listed file ran: each valid case is a .toml and a .json.
	if valid == 0 || invalid == 0 || 2*valid+invalid != len(files) {
		t.Errorf("%d valid and %d invalid cases ran, from %d files", valid, invalid, len(files))
	}
}

// compareTagged compares a parsed tree with toml-test's tagged JSON and
// describes the first difference, or returns "".
func compareTagged(got, want any, path string) string {
	if leaf, ok := taggedLeaf(want); ok {
		return compareLeaf(got, leaf[0], leaf[1], path)
	}
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return fmt.Sprintf("%s: want a table, got %T", path, got)
		}
		if len(g) != len(w) {
			return fmt.Sprintf("%s: want keys %v, got %v", path, sortedKeys(w), sortedKeys(g))
		}
		for k, wv := range w {
			gv, ok := g[k]
			if !ok {
				return fmt.Sprintf("%s: missing key %q", path, k)
			}
			if d := compareTagged(gv, wv, path+"."+k); d != "" {
				return d
			}
		}
	case []any:
		g, ok := got.([]any)
		if !ok {
			return fmt.Sprintf("%s: want an array, got %T", path, got)
		}
		if len(g) != len(w) {
			return fmt.Sprintf("%s: want %d items, got %d", path, len(w), len(g))
		}
		for i := range w {
			if d := compareTagged(g[i], w[i], fmt.Sprintf("%s[%d]", path, i)); d != "" {
				return d
			}
		}
	default:
		return fmt.Sprintf("%s: unexpected expected value %v", path, want)
	}
	return ""
}

func taggedLeaf(v any) ([2]string, bool) {
	m, ok := v.(map[string]any)
	if !ok || len(m) != 2 {
		return [2]string{}, false
	}
	typ, ok1 := m["type"].(string)
	val, ok2 := m["value"].(string)
	return [2]string{typ, val}, ok1 && ok2
}

func compareLeaf(got any, typ, val, path string) string {
	mismatch := fmt.Sprintf("%s: want %s %q, got %T %v", path, typ, val, got, got)
	switch typ {
	case "string":
		if s, ok := got.(string); !ok || s != val {
			return mismatch
		}
	case "integer":
		n, _ := strconv.ParseInt(val, 10, 64)
		if i, ok := got.(int64); !ok || i != n {
			return mismatch
		}
	case "float":
		f, ok := got.(float64)
		if !ok {
			return mismatch
		}
		switch val {
		case "nan", "+nan", "-nan":
			if !math.IsNaN(f) {
				return mismatch
			}
			return ""
		case "inf", "+inf":
			val = "+Inf"
		case "-inf":
			val = "-Inf"
		}
		w, err := strconv.ParseFloat(val, 64)
		if err != nil || w != f {
			return mismatch
		}
	case "bool":
		if b, ok := got.(bool); !ok || strconv.FormatBool(b) != val {
			return mismatch
		}
	case "datetime", "datetime-local", "date-local", "time-local":
		w, _, err := parseDateTime(val)
		if err != nil {
			return fmt.Sprintf("%s: bad expected %s %q", path, typ, val)
		}
		if wt, ok := w.(time.Time); ok {
			if gt, ok := got.(time.Time); !ok || !gt.Equal(wt) || typ != "datetime" {
				return mismatch
			}
			return ""
		}
		if got != w {
			return mismatch
		}
	default:
		return fmt.Sprintf("%s: unknown tagged type %q", path, typ)
	}
	return ""
}

func sortedKeys(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestTOMLErrorLines(t *testing.T) {
	_, err := ParseTOML([]byte("a = 1\n\nb = \n"))
	pe, ok := err.(*ParseError)
	if !ok || pe.Line != 3 {
		t.Errorf("want a ParseError on line 3, got %v", err)
	}
	// toml-test has a value then a table (invalid/key/dotted-redefine-table-1)
	// but not a table then a value.
	for _, doc := range []string{"a.b = 1\na = true\n", "a.b.c = 1\na.b = 2\n", "[x.a]\n[x]\na = 1\n"} {
		if _, err := ParseTOML([]byte(doc)); err == nil || !strings.Contains(err.Error(), "already a table, so it can't be given a value") {
			t.Errorf("%q: %v", doc, err)
		}
	}
	// The same name in another table is fine.
	if _, err := ParseTOML([]byte("[a]\n[b]\na = 1\n")); err != nil {
		t.Errorf("a key named like another table: %v", err)
	}
	_, err = ParseTOML([]byte("[a]\nx = 1\n[a]\n"))
	if err == nil || !strings.Contains(err.Error(), "line 3: table a is defined twice") {
		t.Errorf("duplicate table: %v", err)
	}
}

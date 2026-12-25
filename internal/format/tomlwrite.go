// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// WriteTOML writes a tree as a TOML document. Keys are sorted; a table's
// plain values come before its sub-tables, which are indented two spaces a
// level; a list of tables is written as [[headers]], and any other list on
// one line, with tables inside it written inline. A nil value is left out.
// json.Number values are written as numbers.
func WriteTOML(tree map[string]any) ([]byte, error) {
	m, _ := normalizeNumbers(tree).(map[string]any)
	w := &tomlWriter{}
	if err := w.table(nil, m); err != nil {
		return nil, err
	}
	return []byte(w.b.String()), nil
}

type tomlWriter struct {
	b       strings.Builder
	written bool
}

func (w *tomlWriter) write(s string) {
	w.b.WriteString(s)
	w.written = true
}

// newline writes a line break, except at the very start.
func (w *tomlWriter) newline() {
	if w.written {
		w.b.WriteByte('\n')
	}
}

func indent(depth int) string {
	if depth <= 0 {
		return ""
	}
	return strings.Repeat("  ", depth)
}

// isTableList reports a non-empty list holding only tables.
func isTableList(v any) bool {
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return false
	}
	for _, item := range list {
		if _, ok := item.(map[string]any); !ok {
			return false
		}
	}
	return true
}

func (w *tomlWriter) table(key Key, m map[string]any) error {
	var direct, sub []string
	for k, v := range m {
		switch {
		case v == nil:
		case isTableList(v):
			sub = append(sub, k)
		default:
			if _, ok := v.(map[string]any); ok {
				sub = append(sub, k)
			} else {
				direct = append(direct, k)
			}
		}
	}
	sort.Strings(direct)
	sort.Strings(sub)
	for _, k := range direct {
		full := append(append(Key(nil), key...), k)
		s, err := tomlValue(full, m[k])
		if err != nil {
			return err
		}
		w.write(indent(len(full)-1) + quoteKey(k) + " = " + s)
		w.newline()
	}
	for _, k := range sub {
		full := append(append(Key(nil), key...), k)
		if t, ok := m[k].(map[string]any); ok {
			if len(full) == 1 {
				w.newline() // a blank line between top-level tables
			}
			w.write(indent(len(full)-1) + "[" + full.String() + "]")
			w.newline()
			if err := w.table(full, t); err != nil {
				return err
			}
			continue
		}
		for _, item := range m[k].([]any) {
			w.newline()
			w.write(indent(len(full)-1) + "[[" + full.String() + "]]")
			w.newline()
			if err := w.table(full, item.(map[string]any)); err != nil {
				return err
			}
		}
	}
	return nil
}

// tomlValue writes one value on one line.
func tomlValue(key Key, v any) (string, error) {
	switch t := v.(type) {
	case string:
		return quoteTOML(t), nil
	case bool:
		return strconv.FormatBool(t), nil
	case int:
		return strconv.Itoa(t), nil
	case int64:
		return strconv.FormatInt(t, 10), nil
	case float64:
		return formatFloat(t), nil
	case json.Number:
		return t.String(), nil
	case time.Time:
		return t.Format(time.RFC3339Nano), nil
	case LocalDate:
		return t.String(), nil
	case LocalTime:
		return t.String(), nil
	case LocalDateTime:
		return t.String(), nil
	case []any:
		parts := make([]string, 0, len(t))
		for _, item := range t {
			if item == nil {
				return "", fmt.Errorf("%s: a TOML list can't hold null", key)
			}
			s, err := tomlValue(key, item)
			if err != nil {
				return "", err
			}
			parts = append(parts, s)
		}
		return "[" + strings.Join(parts, ", ") + "]", nil
	case map[string]any:
		// Plain values first, then tables and lists of tables, each sorted.
		var plain, tables []string
		for _, k := range sortedKeysOf(t) {
			_, isMap := t[k].(map[string]any)
			switch {
			case t[k] == nil:
			case isMap || isTableList(t[k]):
				tables = append(tables, k)
			default:
				plain = append(plain, k)
			}
		}
		parts := make([]string, 0, len(t))
		for _, k := range append(plain, tables...) {
			s, err := tomlValue(append(append(Key(nil), key...), k), t[k])
			if err != nil {
				return "", err
			}
			parts = append(parts, quoteKey(k)+" = "+s)
		}
		return "{" + strings.Join(parts, ", ") + "}", nil
	}
	return "", fmt.Errorf("%s: can't write %T as TOML", key, v)
}

// formatFloat writes a float as TOML: the shortest form that reads back
// the same, always with a decimal point or exponent.
func formatFloat(f float64) string {
	switch {
	case math.IsNaN(f):
		if math.Signbit(f) {
			return "-nan"
		}
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return s
}

// quoteTOML writes s as a one-line TOML basic string.
func quoteTOML(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

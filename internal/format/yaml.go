// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"bytes"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// WriteYAML writes a tree as block-style YAML, keys sorted. Strings are
// always quoted, so no value can change type when it is read back (YAML
// would read an unquoted no as false).
func WriteYAML(tree map[string]any) ([]byte, error) {
	var b bytes.Buffer
	writeYAMLMap(&b, tree, 0)
	return b.Bytes(), nil
}

var plainYAMLKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func yamlKey(k string) string {
	if plainYAMLKey.MatchString(k) {
		return k
	}
	return strconv.Quote(k)
}

func yamlScalar(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return strconv.Quote(t)
	default:
		return fmt.Sprint(t)
	}
}

func writeYAMLMap(b *bytes.Buffer, m map[string]any, indent int) {
	if len(m) == 0 {
		b.WriteString("{}\n")
		return
	}
	pad := strings.Repeat(" ", indent)
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		key := yamlKey(k)
		switch val := m[k].(type) {
		case map[string]any:
			if len(val) == 0 {
				fmt.Fprintf(b, "%s%s: {}\n", pad, key)
			} else {
				b.WriteString(pad + key + ":\n")
				writeYAMLMap(b, val, indent+2)
			}
		case []any:
			if len(val) == 0 {
				fmt.Fprintf(b, "%s%s: []\n", pad, key)
			} else {
				b.WriteString(pad + key + ":\n")
				writeYAMLList(b, val, indent+2)
			}
		default:
			fmt.Fprintf(b, "%s%s: %s\n", pad, key, yamlScalar(val))
		}
	}
}

func writeYAMLList(b *bytes.Buffer, list []any, indent int) {
	pad := strings.Repeat(" ", indent)
	for _, item := range list {
		switch val := item.(type) {
		case map[string]any:
			if len(val) == 0 {
				fmt.Fprintf(b, "%s- {}\n", pad)
				continue
			}
			var sub bytes.Buffer
			writeYAMLMap(&sub, val, indent+2)
			trimmed := strings.TrimPrefix(sub.String(), pad+"  ")
			fmt.Fprintf(b, "%s- %s", pad, trimmed)
		default:
			fmt.Fprintf(b, "%s- %s\n", pad, yamlScalar(val))
		}
	}
}

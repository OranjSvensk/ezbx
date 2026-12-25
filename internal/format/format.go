// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

// Package format reads and writes ezbx's structured text formats without
// third-party code: TOML (ezbx.toml, and config files written for
// harnesses), JSON (manifests and catalogues) and YAML (written only).
//
// Every format works on the same tree of Go values, so code that reads or
// writes settings doesn't care which format they came from:
//
//   - a table or object is map[string]any
//   - an array is []any
//   - a string is string, an integer int64, a float float64, a boolean bool
//   - TOML's dates and times are time.Time (with an offset), LocalDateTime,
//     LocalDate and LocalTime
//
// A format that can't read (YAML, for now) has a nil Parse.
package format

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Format is one text format: how to read it into a tree and write a tree
// back. Parse is nil for a format ezbx only writes.
type Format struct {
	Name       string
	Extensions []string // file name endings, with the dot
	Parse      func(data []byte) (map[string]any, error)
	Write      func(tree map[string]any) ([]byte, error)
}

var formats = map[string]Format{
	"toml": {Name: "toml", Extensions: []string{".toml"}, Parse: ParseTOML, Write: WriteTOML},
	"json": {Name: "json", Extensions: []string{".json"}, Parse: ParseJSON, Write: WriteJSON},
	"yaml": {Name: "yaml", Extensions: []string{".yaml", ".yml"}, Write: WriteYAML},
}

// ByName finds a format by its name: toml, json, yaml (or yml).
func ByName(name string) (Format, error) {
	n := strings.ToLower(name)
	if n == "yml" {
		n = "yaml"
	}
	f, ok := formats[n]
	if !ok {
		return Format{}, fmt.Errorf("unknown format %q (known: %s)", name, strings.Join(Names(), ", "))
	}
	return f, nil
}

// ForFile finds the format for a file from its name's ending.
func ForFile(path string) (Format, error) {
	ext := strings.ToLower(filepath.Ext(path))
	for _, f := range formats {
		for _, e := range f.Extensions {
			if e == ext {
				return f, nil
			}
		}
	}
	return Format{}, fmt.Errorf("%s: no known format for files ending in %q", path, ext)
}

// Names lists the known formats, sorted.
func Names() []string {
	var out []string
	for n := range formats {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Read parses data in the format, or says the format can't be read.
func (f Format) Read(data []byte) (map[string]any, error) {
	if f.Parse == nil {
		return nil, fmt.Errorf("ezbx writes %s but doesn't read it", strings.ToUpper(f.Name))
	}
	return f.Parse(data)
}

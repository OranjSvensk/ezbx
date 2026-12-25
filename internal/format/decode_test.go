// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"reflect"
	"strings"
	"testing"
)

type caseBox struct {
	Workspace string   `toml:"workspace"`
	Tools     []string `toml:"tools"`
	Allow     []string `toml:"allow"`
	CPUs      float64  `toml:"cpus"`
	Board     *struct {
		URL string `toml:"url"`
	} `toml:"board"`
}

func TestDecodeCase(t *testing.T) {
	var b caseBox
	unknown, err := DecodeTOML([]byte("WORKSPACE = 'fold'\nworkspace = 'exact'\nWorkSpace = 'fold2'\n"), &b)
	if err != nil || len(unknown) != 0 || b.Workspace != "exact" {
		t.Errorf("exact name must win: %q %v %v", b.Workspace, unknown, err)
	}
	b = caseBox{}
	if _, err := DecodeTOML([]byte("Workspace = 'only'\n"), &b); err != nil || b.Workspace != "only" {
		t.Errorf("a key differing only by case still sets the field: %q %v", b.Workspace, err)
	}
}

func TestDecodeShapes(t *testing.T) {
	var b caseBox
	unknown, err := DecodeTOML([]byte("tools = []\ncpus = 2\nextra = 1\n[board]\nurl = 'u'\n[more]\nx = 1\n"), &b)
	if err != nil {
		t.Fatal(err)
	}
	if b.Tools == nil || len(b.Tools) != 0 || b.Allow != nil {
		t.Errorf("tools = [] must be empty, not nil, and a left-out list nil: %#v %#v", b.Tools, b.Allow)
	}
	if b.CPUs != 2 || b.Board == nil || b.Board.URL != "u" {
		t.Errorf("decoded %+v", b)
	}
	var keys []string
	for _, k := range unknown {
		keys = append(keys, k.String())
	}
	if got := strings.Join(keys, ","); got != "extra,more,more.x" {
		t.Errorf("unknown keys: %s", got)
	}
	if _, err := DecodeTOML([]byte("cpus = 'two'\n"), &b); err == nil || err.Error() != "cpus: expected a number, found a string" {
		t.Errorf("wrong type: %v", err)
	}
	if !reflect.DeepEqual(Key{"a", "b c"}.String(), `a."b c"`) {
		t.Error("key quoting")
	}
}

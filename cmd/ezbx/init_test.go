// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWriteConfigKeepsThePrevious(t *testing.T) {
	file := filepath.Join(t.TempDir(), "new", "ezbx.toml")
	if err := writeConfig(file, "first"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file + ".previous"); err == nil {
		t.Error("nothing to keep the first time")
	}
	if err := writeConfig(file, "second"); err != nil {
		t.Fatal(err)
	}
	now, _ := os.ReadFile(file)
	prev, _ := os.ReadFile(file + ".previous")
	if string(now) != "second" || string(prev) != "first" {
		t.Errorf("now %q, previous %q", now, prev)
	}
	if _, err := os.Stat(file + ".new"); err == nil {
		t.Error("temporary file left behind")
	}
	if runtime.GOOS != "windows" {
		for _, f := range []string{file, file + ".previous"} {
			if st, _ := os.Stat(f); st.Mode().Perm() != 0o600 {
				t.Errorf("%s mode %o", f, st.Mode().Perm())
			}
		}
		if st, _ := os.Stat(filepath.Dir(file)); st.Mode().Perm() != 0o700 {
			t.Errorf("folder mode %o", st.Mode().Perm())
		}
	}
}

func TestEnvName(t *testing.T) {
	for s, want := range map[string]bool{"ENGINE_API_KEY": true, "_K": true, "k1": true, "": false, "1K": false, "sk-abc": false, "A B": false} {
		if envName(s) != want {
			t.Errorf("%q: want %v", s, want)
		}
	}
}

func TestInitRefusesBadFlags(t *testing.T) {
	t.Setenv("EZBX_HOME", t.TempDir())
	for name, args := range map[string][]string{
		"url without http":          {"--url", "127.0.0.1:1"},
		"later and url":             {"--later", "--url", "http://127.0.0.1:1"},
		"key value":                 {"--key-env", "sk-abc def"},
		"extra word":                {"now"},
		"old engine flag":           {"--engine", "auto"},
		"unknown profile":           {"--profile", "nope"},
		"list-profiles and profile": {"--list-profiles", "--profile", "offline"},
		"list-profiles and url":     {"--list-profiles", "--url", "http://127.0.0.1:1"},
		"list-profiles and plan":    {"--list-profiles", "--plan"},
	} {
		if code := run(append([]string{"init"}, args...), devNull{}, devNull{}); code != 2 {
			t.Errorf("%s: exit %d", name, code)
		}
	}
}

func TestInitListProfilesAndUnknownProfile(t *testing.T) {
	var out, errOut strings.Builder
	if code := run([]string{"init", "--list-profiles"}, &out, &errOut); code != 0 || errOut.Len() != 0 {
		t.Fatalf("exit %d stderr=%q", code, errOut.String())
	}
	for _, want := range []string{"offline", "hermes-discord", "mcp-worker", "open", "python-ml", "research", "web-dev", "registry.npmjs.org", "pypi.org", "arxiv.org"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("--list-profiles missing %q\n%s", want, out.String())
		}
	}

	out.Reset()
	errOut.Reset()
	if code := run([]string{"init", "--profile", "nope"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "offline, hermes-discord, mcp-worker, open, python-ml, research, web-dev") {
		t.Errorf("unknown profile: code=%d stderr=%q", code, errOut.String())
	}
}

type devNull struct{}

func (devNull) Write(p []byte) (int, error) { return len(p), nil }

// Two places on one Windows drive are measured once, and both are named.
func TestDiskChecks(t *testing.T) {
	dir := t.TempDir()
	got := diskChecks(filepath.Join(dir, "state"), filepath.Join(dir, "docker"))
	if runtime.GOOS == "windows" {
		if len(got) != 1 || got[0].What != "the state folder (snapshots) and Docker's images" {
			t.Fatalf("one drive: %+v", got)
		}
	} else if len(got) != 2 {
		t.Fatalf("two places: %+v", got)
	}
	if got[0].Err != nil || got[0].Free == 0 {
		t.Errorf("free space: %+v", got[0])
	}
	if only := diskChecks(dir, ""); len(only) != 1 || only[0].What != "the state folder (snapshots)" {
		t.Errorf("without Docker's folder: %+v", only)
	}
}

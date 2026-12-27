// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OranjSvensk/ezbx/v2/internal/config"
)

func TestParseInterleaved(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	b := fs.String("box", "", "")
	words, rest, err := parseInterleaved(fs, []string{"allow", "--box", "x", "github.com", "--", "--box", "y", "-p"})
	if err != nil || *b != "x" || strings.Join(words, " ") != "allow github.com" || strings.Join(rest, " ") != "--box y -p" {
		t.Errorf("words %v rest %v box %q err %v", words, rest, *b, err)
	}
	fs = flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.String("box", "", "")
	if _, _, err := parseInterleaved(fs, []string{"on", "--bogus"}); err == nil {
		t.Error("unknown flags are refused")
	}
}

func cfgWith(t *testing.T, harnesses string) *config.Config {
	c, err := config.Parse("version = 1\n[box.t]\nworkspace = '/w'\nharnesses = " + harnesses + "\n")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestShellArgs(t *testing.T) {
	tg := target{name: "t", cfg: cfgWith(t, `["pi"]`)}
	got, err := shellArgs(tg, "", nil, true)
	if err != nil || strings.Join(got, " ") != "exec -i -t -w /workspace ezbx-t-box bash" {
		t.Errorf("%v %v", got, err)
	}
	got, err = shellArgs(tg, "pi", []string{"-p", "hi"}, false)
	if err != nil || strings.Join(got, " ") != "exec -i -w /workspace -e PI_OFFLINE=1 -e PI_SKIP_VERSION_CHECK=1 ezbx-t-box pi -p hi" {
		t.Errorf("%v %v", got, err)
	}
	for _, a := range got {
		if a == "-u" || a == "--user" || a == "--privileged" || strings.HasPrefix(a, "--user=") {
			t.Errorf("shell must run as the box's own user: %v", got)
		}
	}
	if _, err := shellArgs(tg, "nope", nil, true); err == nil {
		t.Error("unknown harness")
	}
	if _, err := shellArgs(tg, "", []string{"x"}, true); err == nil {
		t.Error("words after -- without a harness")
	}
	tg.cfg = cfgWith(t, `["other"]`)
	if _, err := shellArgs(tg, "pi", nil, true); err == nil || !strings.Contains(err.Error(), "doesn't have Pi") {
		t.Errorf("a harness the box doesn't have: %v", err)
	}
	tg.cfg = nil // no config: any known harness
	if _, err := shellArgs(tg, "pi", nil, true); err != nil {
		t.Error(err)
	}
}

func TestEngineChoice(t *testing.T) {
	c, err := config.Parse("version = 1\n[box.t]\nworkspace = '/w'\nharnesses = ['pi']\n[engine]\nurl = 'http://127.0.0.1:53000'\nkey_env = 'K'\nhost = 'localhost:53000'\n")
	if err != nil {
		t.Fatal(err)
	}
	loaded := c.Engine

	// A new address drops the key and Host header of the old one.
	got, err := engineChoice(c, "http://127.0.0.1:18080", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := (config.Engine{API: "auto", URL: "http://127.0.0.1:18080"}); got.Engine != want {
		t.Errorf("new url: %+v", got.Engine)
	}
	if c.Engine != loaded {
		t.Error("the loaded config must not change")
	}

	// The same address (a trailing slash aside) keeps them; --api changes only the kind.
	got, err = engineChoice(c, "http://127.0.0.1:53000/", "lmstudio")
	if err != nil {
		t.Fatal(err)
	}
	if want := (config.Engine{API: "lmstudio", URL: "http://127.0.0.1:53000", KeyEnv: "K", Host: "localhost:53000"}); got.Engine != want {
		t.Errorf("same url: %+v", got.Engine)
	}

	// No flags: the config's server as it is.
	if got, err = engineChoice(c, "", ""); err != nil || got.Engine != loaded {
		t.Errorf("no flags: %+v %v", got.Engine, err)
	}
	if _, err := engineChoice(c, "127.0.0.1:18080", ""); err == nil {
		t.Error("--url without http")
	}
}

func TestGatewayAllowFile(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "hosts")
	os.WriteFile(bad, []byte("github.com\n10.0.0.1\n"), 0o600)
	for name, file := range map[string]string{"missing": filepath.Join(dir, "none"), "broken": bad} {
		var errOut strings.Builder
		if code := run([]string{"gateway", "serve", "--upstream", "http://127.0.0.1:1", "--allow-file", file}, io.Discard, &errOut); code != 2 {
			t.Errorf("%s: exit %d (%s)", name, code, errOut.String())
		}
	}
}

func TestResolveBox(t *testing.T) {
	home := t.TempDir()
	t.Setenv("EZBX_HOME", home)
	t.Setenv("EZBX_CONFIG", "")
	tg, err := resolveBox("", "")
	if err != nil || tg.name != "main" || tg.cfg != nil {
		t.Errorf("no config: %+v %v", tg, err)
	}
	os.WriteFile(filepath.Join(home, "ezbx.toml"), []byte("version = 1\n[box.work]\nworkspace = '/w'\nharnesses = ['pi']\n"), 0o600)
	if tg, err = resolveBox("", ""); err != nil || tg.name != "work" || tg.cfg == nil {
		t.Errorf("config: %+v %v", tg, err)
	}
	if tg, _ = resolveBox("", "other"); tg.name != "other" {
		t.Error("--box wins")
	}
	if _, err = resolveBox("", "Bad Name"); err == nil {
		t.Error("bad box name")
	}
	if _, err = resolveBox(filepath.Join(home, "missing.toml"), ""); err == nil {
		t.Error("a named config must load")
	}
	if b := tg.box(); b != nil {
		t.Errorf("box other isn't in the config: %+v", b)
	}
	if _, err := tg.needBox(); err == nil || !strings.Contains(err.Error(), `box "other" isn't in ezbx.toml (it has work)`) {
		t.Errorf("needBox for a box the config lacks: %v", err)
	}

	// With several boxes, the box is never guessed.
	os.WriteFile(filepath.Join(home, "ezbx.toml"), []byte("version = 1\n[box.work]\nworkspace = '/w'\nharnesses = ['pi']\n[box.play]\nworkspace = '/p'\nnetwork = 'on'\nharnesses = ['pi']\n"), 0o600)
	if _, err = resolveBox("", ""); err == nil || !strings.Contains(err.Error(), "--box NAME") {
		t.Errorf("two boxes, no --box: %v", err)
	} else if _, ok := err.(usageError); !ok {
		t.Errorf("two boxes, no --box, is a usage mistake: %T", err)
	}
	tg, err = resolveBox("", "play")
	if err != nil {
		t.Fatal(err)
	}
	if b, err := tg.needBox(); err != nil || b.Network != "on" || configMode(tg) != "on" {
		t.Errorf("play: %+v %v", b, err)
	}

	// A broken default ezbx.toml is reported rather than treated as missing.
	os.WriteFile(filepath.Join(home, "ezbx.toml"), []byte("version = 1\nnetwrok = 'off'\n"), 0o600)
	if _, err = resolveBox("", ""); err == nil || !strings.Contains(err.Error(), "unknown setting") {
		t.Errorf("broken default config: %v", err)
	}
	// An explicit EZBX_CONFIG that doesn't exist must fail to load.
	t.Setenv("EZBX_CONFIG", filepath.Join(home, "absent.toml"))
	if _, err = resolveBox("", ""); err == nil {
		t.Error("missing EZBX_CONFIG must return an error")
	}
}

func TestWithAllowFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "hosts")
	os.WriteFile(f, []byte("# saved\npypi.org\n"), 0o600)
	got, err := withAllowFile([]string{"github.com"}, f)
	if err != nil || strings.Join(got, ",") != "github.com,pypi.org" {
		t.Errorf("%v %v", got, err)
	}
	if got, _ := withAllowFile([]string{"github.com"}, ""); strings.Join(got, ",") != "github.com" {
		t.Error(got)
	}
}

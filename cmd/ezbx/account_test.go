// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/OranjSvensk/ezbx/v2/internal/box"
	"github.com/OranjSvensk/ezbx/v2/internal/config"
	"github.com/OranjSvensk/ezbx/v2/internal/paths"
	"github.com/OranjSvensk/ezbx/v2/internal/setup"
)

func accountConfig(t *testing.T, root, settings string) (*config.Config, error) {
	t.Helper()
	return config.Parse(fmt.Sprintf("version = 1\n[box.vt]\nworkspace = '%s'\nmemory = '2g'\n%s", filepath.ToSlash(filepath.Join(root, "work")), settings))
}

func TestAccountBoxNeedsNoModelServer(t *testing.T) {
	root := t.TempDir()
	dirs := paths.Dirs{Config: filepath.Join(root, "config"), State: filepath.Join(root, "state")}
	// Port 1 has no server, so this fails if ezbx asks for a model list.
	cfg, err := accountConfig(t, root, "network = 'allow'\nallow = ['example.com']\nharnesses = ['claude']\naccount = ['claude']\n[engine]\nurl = 'http://127.0.0.1:1'\n")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := makePlan(t.Context(), cfg, "vt", dirs, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.HomeFiles) != 0 || plan.Upstream != "" {
		t.Errorf("an account box got the local model's settings: %+v", plan)
	}
	if want := []string{"api.anthropic.com", "claude.ai", "example.com", "platform.claude.com"}; !slices.Equal(plan.Allow, want) {
		t.Errorf("allowlist %v, want %v", plan.Allow, want)
	}
	if plan.Env["CLAUDE_CONFIG_DIR"] != "/home/agent/.claude-account" || plan.Env["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"] != "1" {
		t.Errorf("environment %v isn't the account's", plan.Env)
	}
	if flags := strings.Join(plan.GatewayArgs(), " "); !strings.Contains(flags, "--no-engine") || strings.Contains(flags, "--upstream") {
		t.Errorf("gateway flags: %s", flags)
	}
	tg := target{name: "vt", cfg: cfg}
	argv, err := shellArgs(tg, "claude", nil, false)
	if err != nil || !slices.Contains(argv, "CLAUDE_CONFIG_DIR="+plan.Env["CLAUDE_CONFIG_DIR"]) || !slices.Contains(argv, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1") {
		t.Errorf("ezbx shell doesn't use the account settings: %v %v", argv, err)
	}
}

func TestCodexAccountGetsItsOwnSettings(t *testing.T) {
	root := t.TempDir()
	cfg, err := accountConfig(t, root, "network = 'allow'\nharnesses = ['codex']\naccount = ['codex']\n")
	if err != nil {
		t.Fatal(err)
	}
	dirs := paths.Dirs{Config: filepath.Join(root, "config"), State: filepath.Join(root, "state")}
	plan, err := makePlan(t.Context(), cfg, "vt", dirs, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.HomeFiles) != 1 || plan.HomeFiles[0].Path != ".codex-account/config.toml" || strings.Contains(string(plan.HomeFiles[0].Data), "model") {
		t.Errorf("unexpected settings: %+v", plan.HomeFiles)
	}
	if want := []string{"auth.openai.com", "chatgpt.com"}; !slices.Equal(plan.Allow, want) || plan.Env["CODEX_HOME"] != "/home/agent/.codex-account" {
		t.Errorf("allowlist %v, environment %v", plan.Allow, plan.Env)
	}
}

func TestAntigravityNeedsAnAccount(t *testing.T) {
	for settings, ok := range map[string]bool{"account = ['agy']\n": true, "": false} {
		cfg, err := accountConfig(t, t.TempDir(), "network = 'allow'\nharnesses = ['agy']\n"+settings)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := cfg.Get("vt")
		if _, err := boxHarnesses(b); (err == nil) != ok {
			t.Errorf("%q: got %v", settings, err)
		}
	}
}

func TestAccountBesideALocalModelStillNeedsTheServer(t *testing.T) {
	root := t.TempDir()
	cfg, err := accountConfig(t, root, "network = 'allow'\nharnesses = ['claude', 'pi']\naccount = ['claude']\n[engine]\nurl = 'http://127.0.0.1:1'\n")
	if err != nil {
		t.Fatal(err)
	}
	dirs := paths.Dirs{Config: filepath.Join(root, "config"), State: filepath.Join(root, "state")}
	if _, err := makePlan(t.Context(), cfg, "vt", dirs, io.Discard); box.CodeOf(err) != box.CodeEngineUnavailable {
		t.Errorf("got %v, want %s", err, box.CodeEngineUnavailable)
	}
}

func TestAccountSettingsRefused(t *testing.T) {
	root := t.TempDir()
	for settings, want := range map[string]string{
		"network = 'allow'\nharnesses = ['pi']\naccount = ['claude']\n": "isn't in harnesses",
		"harnesses = ['claude']\naccount = ['claude']\n":                `needs network = "allow"`,
	} {
		if _, err := accountConfig(t, root, settings); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", settings, err, want)
		}
	}
	cfg, err := accountConfig(t, root, "network = 'on'\nharnesses = ['pi']\naccount = ['pi']\n")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := cfg.Get("vt")
	if _, err := boxHarnesses(b); err == nil || !strings.Contains(err.Error(), "can't be used with an account yet") {
		t.Errorf("a harness with no account support was accepted: %v", err)
	}
}

func TestAccountSurvivesConfigRewrites(t *testing.T) {
	cfg, err := accountConfig(t, t.TempDir(), "network = 'allow'\nharnesses = ['claude', 'pi']\naccount = ['claude']\n")
	if err != nil {
		t.Fatal(err)
	}
	read := func(a setup.Answers) *config.Box {
		t.Helper()
		c, err := config.Parse(setup.ConfigText(a, time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := c.Get("vt")
		return b
	}
	a := setup.FromConfig(cfg)
	if got := read(a).Account; !slices.Equal(got, []string{"claude"}) {
		t.Errorf("account became %v", got)
	}
	other, _ := setup.FromConfigBox(cfg, "new")
	other.Workspace, other.Harnesses = filepath.Join(t.TempDir(), "new"), []string{"pi"}
	if got := read(other).Account; !slices.Equal(got, []string{"claude"}) {
		t.Errorf("adding a box changed the other box's account to %v", got)
	}
	a.Harnesses = []string{"pi"}
	if got := read(a).Account; len(got) != 0 {
		t.Errorf("a removed harness kept its account setting: %v", got)
	}
}

func TestCreateWithAnAccount(t *testing.T) {
	work := t.TempDir()
	t.Setenv("EZBX_HOME", t.TempDir())
	code, env, _ := createJSON(t, "--box", "a", "--workspace", filepath.Join(work, "a"), "--network", "allow", "--harness", "claude", "--account", "claude", "--tools", "none")
	if code != 0 {
		t.Fatalf("create failed: %+v", env)
	}
	if code, env, _ := createJSON(t, "--box", "agy", "--workspace", filepath.Join(work, "agy"), "--network", "allow", "--harness", "agy", "--account", "agy", "--tools", "none"); code != 0 {
		t.Fatalf("create with Antigravity failed: %+v", env)
	}
	for _, bad := range [][]string{
		{"--network", "allow", "--harness", "agy"},
		{"--network", "allow", "--harness", "pi", "--account", "pi"},
		{"--network", "allow", "--harness", "pi", "--account", "claude"},
		{"--network", "off", "--harness", "claude", "--account", "claude"},
	} {
		args := append([]string{"--box", "b", "--workspace", filepath.Join(work, "b")}, bad...)
		if code, _, _ := createJSON(t, args...); code != 2 {
			t.Errorf("%v: exit code %d, want 2", bad, code)
		}
	}
}

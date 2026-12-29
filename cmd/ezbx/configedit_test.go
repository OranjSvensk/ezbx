// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OranjSvensk/ezbx/v2/internal/config"
)

func TestBoxUpdatePreservesEngineModelsAndOtherBoxes(t *testing.T) {
	home, work := createHome(t)
	cfgFile := filepath.Join(home, "ezbx.toml")
	secrets := filepath.Join(home, "secrets")
	if err := os.MkdirAll(secrets, 0o700); err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(secrets, "board.key")
	if err := os.WriteFile(keyFile, []byte("example-board-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	initial := "version = 1\n" +
		"[box.main]\nworkspace = '" + filepath.Join(work, "main") + "'\nnetwork = 'off'\nharnesses = ['pi']\ntools = ['pack:coding']\n" +
		"[box.other]\nworkspace = '" + filepath.Join(work, "other") + "'\nnetwork = 'airgap'\nharnesses = ['codex']\n" +
		"[engine]\nurl = 'http://127.0.0.1:53890'\napi = 'openai'\nkey_env = 'MY_KEY'\ndefault_model = 'my-model'\n" +
		"[models.'my-model']\nreasoning = true\ncontext = 65536\n"
	if err := os.WriteFile(cfgFile, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	// --plan previews without modifying ezbx.toml.
	var out, errOut bytes.Buffer
	if code := run([]string{"box", "update", "--box", "main", "--tools", "pack:coding,ffmpeg", "--board-url", "http://127.0.0.1:18087/mcp", "--board-key-file", keyFile, "--plan", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("box update plan: %d %s %s", code, out.String(), errOut.String())
	}
	var planRes struct {
		OK   bool `json:"ok"`
		Data struct {
			Changed bool     `json:"changed"`
			Applied bool     `json:"applied"`
			Changes []string `json:"changes"`
			Preview string   `json:"preview"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &planRes); err != nil || !planRes.OK || !planRes.Data.Changed || planRes.Data.Applied || len(planRes.Data.Changes) < 2 {
		t.Fatalf("unexpected plan: %v %s", err, out.String())
	}
	afterPlan, _ := os.ReadFile(cfgFile)
	if string(afterPlan) != initial {
		t.Fatal("--plan modified ezbx.toml")
	}

	// Apply changes to main; engine, models, and other must remain intact.
	out.Reset()
	errOut.Reset()
	if code := run([]string{"box", "update", "--box", "main", "--tools", "pack:coding,ffmpeg", "--board-url", "http://127.0.0.1:18087/mcp", "--board-key-file", keyFile, "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("box update apply: %d %s %s", code, out.String(), errOut.String())
	}
	cfg, err := config.Load(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Engine.URL != "http://127.0.0.1:53890" || cfg.Engine.KeyEnv != "MY_KEY" || cfg.Engine.DefaultModel != "my-model" {
		t.Errorf("engine was altered: %+v", cfg.Engine)
	}
	if m, ok := cfg.Models["my-model"]; !ok || m.ContextWindow != 65536 || m.Reasoning == nil || !*m.Reasoning {
		t.Errorf("models were altered: %+v", cfg.Models)
	}
	other, _ := cfg.Get("other")
	if other.Network != "airgap" || other.Harnesses[0] != "codex" {
		t.Errorf("other box was altered: %+v", other)
	}
	mainBox, _ := cfg.Get("main")
	if strings.Join(mainBox.Tools, ",") != "pack:coding,ffmpeg" || mainBox.Board == nil || mainBox.Board.KeyFile != keyFile {
		t.Errorf("main box not updated: %+v", mainBox)
	}
}

func TestEngineSetDropsOldKeyOnNewURL(t *testing.T) {
	home, work := createHome(t)
	cfgFile := filepath.Join(home, "ezbx.toml")
	initial := "version = 1\n" +
		"[box.main]\nworkspace = '" + filepath.Join(work, "main") + "'\nharnesses = ['pi']\n" +
		"[box.main.board]\nurl = 'http://127.0.0.1:18087/mcp'\nkey_env = 'BOARD_KEY'\n" +
		"[engine]\nurl = 'http://127.0.0.1:53890'\napi = 'openai'\nkey_env = 'OLD_KEY'\ndefault_model = 'old-model'\n" +
		"[models.'keep-me']\ncontext = 32768\n"
	if err := os.WriteFile(cfgFile, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"engine", "set", "--url", "http://127.0.0.1:18080", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("engine set: %d %s %s", code, out.String(), errOut.String())
	}
	cfg, err := config.Load(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Engine.URL != "http://127.0.0.1:18080" || cfg.Engine.KeyEnv != "" || cfg.Engine.DefaultModel != "" {
		t.Errorf("expected new url with old key/default cleared: %+v", cfg.Engine)
	}
	mainBox, _ := cfg.Get("main")
	if mainBox.Board == nil || mainBox.Board.KeyEnv != "BOARD_KEY" || cfg.Models["keep-me"].ContextWindow != 32768 {
		t.Errorf("box board or models were altered: %+v %+v", mainBox.Board, cfg.Models)
	}
}

func TestDoctorSnapshotReviewResetJSON(t *testing.T) {
	home, work := createHome(t)
	cfgFile := filepath.Join(home, "ezbx.toml")
	ws := filepath.Join(work, "main")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "hello.txt"), []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Doctor --json returns contract error envelope on broken config.
	if err := os.WriteFile(cfgFile, []byte("version = 1\nbad = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"doctor", "--config", cfgFile, "--json"}, &out, &errOut); code != 1 || !strings.Contains(out.String(), `"code":"config_invalid"`) {
		t.Fatalf("doctor broken config json: %d %s / %s", code, out.String(), errOut.String())
	}

	// Write a valid config and exercise snapshot/review/rewind/reset JSON.
	if err := os.WriteFile(cfgFile, []byte("version = 1\n[box.main]\nworkspace = '"+ws+"'\nharnesses = ['pi']\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"snapshot", "-m", "initial", "--json"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), `"ok":true`) {
		t.Fatalf("snapshot json: %d %s / %s", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"snapshot", "list", "--json"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), `"note":"initial"`) {
		t.Fatalf("snapshot list json: %d %s / %s", code, out.String(), errOut.String())
	}
	if err := os.WriteFile(filepath.Join(ws, "hello.txt"), []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"review", "--diff", "--json"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), `"hello.txt"`) || !strings.Contains(out.String(), `"diffs"`) {
		t.Fatalf("review diff json: %d %s / %s", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"rewind", "--json"}, &out, &errOut); code != 2 || !strings.Contains(out.String(), `"code":"invalid_args"`) {
		t.Fatalf("rewind --json without --yes: %d %s / %s", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"reset", "--list", "--json"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), `"backups":[]`) {
		t.Fatalf("reset --list --json: %d %s / %s", code, out.String(), errOut.String())
	}
}

func TestBoxUpdatePreservesReadOnlyRulesAndEditsAllow(t *testing.T) {
	home, work := createHome(t)
	cfgFile := filepath.Join(home, "ezbx.toml")
	docs := filepath.Join(work, "docs")
	notes := filepath.Join(work, "notes")
	ws := filepath.Join(work, "main")
	for _, d := range []string{docs, notes, ws} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	initial := "version = 1\n" +
		"[box.main]\nworkspace = '" + ws + "'\nnetwork = 'allow'\nallow = ['example.com', 'api.github.com']\nharnesses = ['pi']\n" +
		"[[box.main.readonly]]\npath = '" + docs + "'\nname = 'team-docs'\nmask = ['secret.yml']\nunmask = ['.npmrc']\n"
	if err := os.WriteFile(cfgFile, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if code := run([]string{"box", "update", "--box", "main", "--readonly", docs, "--readonly", notes, "--add-allow", "Registry.NPMJS.org", "--add-allow", "example.com", "--remove-allow", "api.github.com", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("box update failed: %d %s %s", code, out.String(), errOut.String())
	}
	cfg, err := config.Load(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := cfg.Get("main")
	if strings.Join(b.Allow, ",") != "example.com,registry.npmjs.org" {
		t.Errorf("unexpected allowlist: %v", b.Allow)
	}
	if len(b.ReadOnly) != 2 {
		t.Fatalf("expected 2 readonly entries, got %+v", b.ReadOnly)
	}
	if b.ReadOnly[0].Name != "team-docs" || strings.Join(b.ReadOnly[0].Mask, ",") != "secret.yml" || strings.Join(b.ReadOnly[0].Unmask, ",") != ".npmrc" {
		t.Errorf("lost custom readonly rules: %+v", b.ReadOnly[0])
	}
	if b.ReadOnly[1].Name != "notes" {
		t.Errorf("unexpected second readonly entry: %+v", b.ReadOnly[1])
	}

	// Conflicting and invalid allow flags are refused.
	for _, args := range [][]string{
		{"box", "update", "--box", "main", "--allow", "a.example", "--add-allow", "b.example", "--json"},
		{"box", "update", "--box", "main", "--clear-allow", "--remove-allow", "a.example", "--json"},
		{"box", "update", "--box", "main", "--add-allow", "127.0.0.1", "--json"},
	} {
		out.Reset()
		errOut.Reset()
		if code := run(args, &out, &errOut); code != 2 {
			t.Errorf("%v: got exit %d, want 2 (%s %s)", args, code, out.String(), errOut.String())
		}
	}
}

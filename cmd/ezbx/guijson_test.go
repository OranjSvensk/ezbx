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
)

func TestConfigShowJSONRedactsSecrets(t *testing.T) {
	home, work := createHome(t)
	secretsDir := filepath.Join(home, "secrets")
	if err := os.MkdirAll(secretsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	boardSecret := "super-secret-board-value-99"
	engineSecret := "super-secret-engine-value-88"
	boardKeyFile := filepath.Join(secretsDir, "board.key")
	if err := os.WriteFile(boardKeyFile, []byte(boardSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_ENGINE_KEY", engineSecret)

	// Create a box with board key_file and an engine using key_env.
	code, env, stderr := createJSON(t, "--box", "alpha", "--workspace", filepath.Join(work, "alpha"),
		"--url", "http://127.0.0.1:18080", "--key-env", "TEST_ENGINE_KEY",
		"--board-url", "http://127.0.0.1:18087/mcp", "--board-key-file", boardKeyFile)
	if code != 0 {
		t.Fatalf("create alpha: %d %v %s", code, env, stderr)
	}
	// Refuse a board key file inside the workspace.
	code, env, _ = createJSON(t, "--box", "beta", "--workspace", filepath.Join(work, "beta"),
		"--board-url", "http://127.0.0.1:18087/mcp", "--board-key-file", filepath.Join(work, "beta", "board.key"))
	if code != 2 || errCode(env) != "invalid_args" {
		t.Fatalf("expected workspace key_file refusal: %d %v", code, env)
	}

	var out, errOut bytes.Buffer
	if code := run([]string{"config", "show", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("config show: %d %s %s", code, out.String(), errOut.String())
	}
	raw := out.String()
	if strings.Contains(raw, boardSecret) || strings.Contains(raw, engineSecret) {
		t.Fatalf("config show leaked a secret value: %s", raw)
	}
	var res struct {
		OK   bool          `json:"ok"`
		Data configSummary `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Data.Engine.KeyStatus != "set" || len(res.Data.Boxes) != 1 {
		t.Fatalf("unexpected summary: %+v", res)
	}
	b := res.Data.Boxes[0]
	if b.Board == nil || b.Board.KeySource != "key_file" || b.Board.KeyStatus != "set" {
		t.Fatalf("unexpected board summary: %+v", b.Board)
	}
}

func TestCatalogJSONCommands(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"init", "--list-profiles", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("list-profiles json: %d %s", code, errOut.String())
	}
	var profiles []map[string]any
	if err := json.Unmarshal(out.Bytes(), &profiles); err != nil || len(profiles) == 0 {
		t.Fatalf("profiles json: %v %s", err, out.String())
	}

	out.Reset()
	errOut.Reset()
	if code := run([]string{"tools", "list", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("tools list json: %d %s", code, errOut.String())
	}
	var cat struct {
		Packs []map[string]any `json:"packs"`
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(out.Bytes(), &cat); err != nil || len(cat.Packs) == 0 || len(cat.Tools) == 0 {
		t.Fatalf("tools json: %v %s", err, out.String())
	}

	createHome(t)
	out.Reset()
	errOut.Reset()
	if code := run([]string{"net", "--json", "off"}, &out, &errOut); code != 2 || !strings.Contains(out.String(), `"code":"invalid_args"`) {
		t.Fatalf("net --json with mode should be refused: %d %s %s", code, out.String(), errOut.String())
	}
}

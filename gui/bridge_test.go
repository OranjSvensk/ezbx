// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBridgeConfigAndRedaction(t *testing.T) {
	file := filepath.Join(t.TempDir(), "gui-sidecars.json")
	m := newBridgeManager(file)
	if err := m.SetConfig("main", BridgeConfig{Command: "python3", Args: []string{"bridge.py"}, PortURL: "http://localhost:18087/mcp"}); err != nil {
		t.Fatal(err)
	}
	reloaded := newBridgeManager(file)
	cfg, ok := reloaded.GetConfig("main")
	if !ok || cfg.Command != "python3" || len(cfg.Args) != 1 {
		t.Fatalf("expected persisted bridge config: %+v %v", cfg, ok)
	}
	if got := hostPortFromURL("http://host.docker.internal:18087/mcp"); got != "127.0.0.1:18087" {
		t.Errorf("hostPortFromURL = %q", got)
	}
	if got := redactBridgeLine("BOARD_WORKER_TOKEN=example-secret-123"); strings.Contains(got, "example-secret-123") {
		t.Errorf("redactBridgeLine leaked token: %q", got)
	}
}

func TestFixGitCRLFValidation(t *testing.T) {
	empty := t.TempDir()
	if res := fixGitCRLF(empty); res.OK {
		t.Error("expected refusal when .git is absent")
	}
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if res := fixGitCRLF(repo); res.OK {
		// git config requires a valid git repo, not just an empty .git dir.
		t.Log("git accepted minimal .git directory")
	}
}

// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package box

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OranjSvensk/ezbx/v2/internal/config"
)

func TestBoardKeyFileAndStatus(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	ws := filepath.Join(dir, "workspace")
	ro := filepath.Join(dir, "readonly")
	secrets := filepath.Join(home, "secrets")
	for _, d := range []string{ws, ro, secrets} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	token := "brd-example-token-12345"
	keyPath := filepath.Join(secrets, "board.key")
	if err := os.WriteFile(keyPath, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := ResolveBoardKeyFile("~/secrets/board.key", home, ws, []string{ro})
	if err != nil || got != keyPath {
		t.Fatalf("ResolveBoardKeyFile = %q, %v; want %q", got, err, keyPath)
	}
	for _, bad := range []string{
		filepath.Join(ws, "board.key"),
		filepath.Join(ro, "board.key"),
		"relative.key",
	} {
		if _, err := ResolveBoardKeyFile(bad, home, ws, []string{ro}); err == nil {
			t.Errorf("expected refusal for %q", bad)
		}
	}

	read, err := ReadBoardKeyFile(keyPath)
	if err != nil || read != token {
		t.Fatalf("ReadBoardKeyFile = %q, %v", read, err)
	}
	if src, st := BoardKeyStatus(&config.Board{URL: "http://127.0.0.1:18087/mcp", KeyFile: "~/secrets/board.key"}, home, nil); src != "key_file" || st != "set" {
		t.Errorf("BoardKeyStatus(set) = %q, %q", src, st)
	}
	if src, st := BoardKeyStatus(&config.Board{URL: "http://127.0.0.1:18087/mcp", KeyFile: filepath.Join(secrets, "gone.key")}, home, nil); src != "key_file" || st != "missing" {
		t.Errorf("BoardKeyStatus(missing) = %q, %q", src, st)
	}

	badPath := filepath.Join(secrets, "bad.key")
	if err := os.WriteFile(badPath, []byte("has spaces secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadBoardKeyFile(badPath); err == nil || strings.Contains(err.Error(), "has spaces") {
		t.Errorf("invalid key error should not leak content: %v", err)
	}
	if src, st := BoardKeyStatus(&config.Board{URL: "http://127.0.0.1:18087/mcp", KeyFile: badPath}, home, nil); src != "key_file" || st != "invalid" {
		t.Errorf("BoardKeyStatus(invalid) = %q, %q", src, st)
	}

	envFn := func(k string) string {
		if k == "BOARD_TOKEN" {
			return token
		}
		return ""
	}
	if src, st := BoardKeyStatus(&config.Board{URL: "http://127.0.0.1:18087/mcp", KeyEnv: "BOARD_TOKEN"}, home, envFn); src != "key_env" || st != "set" {
		t.Errorf("BoardKeyStatus(env set) = %q, %q", src, st)
	}
	if src, st := BoardKeyStatus(&config.Board{URL: "http://127.0.0.1:18087/mcp", KeyEnv: "MISSING_TOKEN"}, home, envFn); src != "key_env" || st != "empty" {
		t.Errorf("BoardKeyStatus(env empty) = %q, %q", src, st)
	}

	p := Plan{Board: &config.Board{URL: "http://127.0.0.1:18087/mcp", KeyFile: keyPath}}
	if k, err := (&Runner{}).boardKey(p); err != nil || k != token {
		t.Errorf("Runner.boardKey(key_file) = %q, %v", k, err)
	}
}

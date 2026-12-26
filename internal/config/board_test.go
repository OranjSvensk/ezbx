// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package config

import "testing"

func TestBoardURL(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1:18081/mcp", "https://localhost/mcp", "http://172.17.0.1:18081/services/mcp",
		"http://host.docker.internal:18081/mcp", "http://HOST.DOCKER.INTERNAL:18081/mcp",
	} {
		if _, err := BoardURL(raw); err != nil {
			t.Errorf("refused %q: %v", raw, err)
		}
	}
	for _, raw := range []string{
		"", "http://127.0.0.1:18081", "https://example.com/mcp", "http://169.254.169.254/mcp",
		"http://127.0.0.1:0/mcp", "http://127.0.0.1:65536/mcp", "http://127.0.0.1:/mcp",
		"http://example@127.0.0.1/mcp", "http://127.0.0.1/mcp?", "http://127.0.0.1/mcp#",
		"http://127.0.0.1/mcp/../admin", "http://127.0.0.1//mcp", "http://127.0.0.1/%6dcp",
		"http://127.0.0.1/mcp/", "http://127.0.0.1/mcp%5cadmin",
	} {
		if _, err := BoardURL(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestBoardKeySources(t *testing.T) {
	good := []Board{
		{URL: "http://127.0.0.1:18087/mcp", KeyEnv: "BOARD_KEY"},
		{URL: "http://127.0.0.1:18087/mcp", KeyFile: "~/secrets/board.key"},
		{URL: "http://127.0.0.1:18087/mcp", KeyFile: `C:\Users\Example\secrets\board.key`},
		{URL: "http://127.0.0.1:18087/mcp", KeyFile: "/home/example/.config/ezbx/board.key"},
	}
	for _, b := range good {
		if err := b.Check(); err != nil {
			t.Errorf("refused %+v: %v", b, err)
		}
	}
	if good[0].KeySource() != "key_env" || good[1].KeySource() != "key_file" || (Board{}).KeySource() != "" {
		t.Error("unexpected KeySource values")
	}
	bad := []Board{
		{URL: "http://127.0.0.1:18087/mcp"},
		{URL: "http://127.0.0.1:18087/mcp", KeyEnv: "BOARD_KEY", KeyFile: "~/board.key"},
		{URL: "http://127.0.0.1:18087/mcp", KeyEnv: "not-valid"},
		{URL: "http://127.0.0.1:18087/mcp", KeyFile: "relative/board.key"},
		{URL: "http://127.0.0.1:18087/mcp", KeyFile: "   "},
		{URL: "http://127.0.0.1:18087/mcp", KeyFile: "/tmp/bad\nfile"},
	}
	for _, b := range bad {
		if err := b.Check(); err == nil {
			t.Errorf("accepted invalid board config %+v", b)
		}
	}
}

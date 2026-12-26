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

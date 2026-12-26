// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"testing"
)

func TestCheckBoardHostAcceptsDockerDesktopAlias(t *testing.T) {
	docker := func(context.Context, []byte, ...string) ([]byte, error) {
		t.Fatal("Docker Desktop board validation must not inspect a Linux bridge")
		return nil, nil
	}
	if err := checkBoardHost(t.Context(), docker, "", "http://host.docker.internal:18081/mcp"); err != nil {
		t.Fatalf("host alias was refused: %v", err)
	}
}

func TestCheckBoardHostKeepsNativeLinuxBridgeRequirement(t *testing.T) {
	docker := func(context.Context, []byte, ...string) ([]byte, error) {
		return []byte(`[{"Gateway":"172.17.0.1"}]`), nil
	}
	if err := checkBoardHost(t.Context(), docker, "1001:1001", "http://host.docker.internal:18081/mcp"); err == nil {
		t.Fatal("native Linux accepted a Docker Desktop-only host alias")
	}
	if err := checkBoardHost(t.Context(), docker, "1001:1001", "http://172.17.0.1:18081/mcp"); err != nil {
		t.Fatalf("native Linux bridge address was refused: %v", err)
	}
}

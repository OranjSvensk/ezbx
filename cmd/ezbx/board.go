// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/OranjSvensk/ezbx/v2/internal/box"
	"github.com/OranjSvensk/ezbx/v2/internal/config"
)

func checkBoardHost(ctx context.Context, docker box.Docker, gatewayUser, raw string) error {
	u, err := config.BoardURL(raw)
	if err != nil {
		return err
	}
	if gatewayUser == "" {
		switch u.Hostname() {
		case "localhost", "127.0.0.1", "::1":
			return nil
		}
		if strings.EqualFold(u.Hostname(), "host.docker.internal") {
			return nil
		}
		return fmt.Errorf("on Docker Desktop, set board.url to the host loopback listener")
	}
	out, err := docker(ctx, nil, "network", "inspect", "--format", "{{json .IPAM.Config}}", "bridge")
	if err != nil {
		return fmt.Errorf("checking the native Docker bridge: %w", err)
	}
	var subnets []struct{ Gateway string }
	if err := json.Unmarshal(out, &subnets); err != nil {
		return fmt.Errorf("Docker did not report its bridge addresses")
	}
	for _, subnet := range subnets {
		if subnet.Gateway == u.Hostname() {
			return nil
		}
	}
	return fmt.Errorf("on native Linux, set board.url to the host address on Docker's default bridge and bind the MCP service or a host forwarder there")
}

type boardState struct {
	Configured bool   `json:"configured"`
	State      string `json:"state"`
	Endpoint   string `json:"endpoint,omitempty"`
	KeySource  string `json:"keySource,omitempty"`
}

func configuredBoardState(b *config.Board) *boardState {
	if b != nil {
		return &boardState{Configured: true, State: "stopped", KeySource: b.KeySource()}
	}
	return nil
}

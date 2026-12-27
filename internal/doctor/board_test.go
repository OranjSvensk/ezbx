// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package doctor

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/OranjSvensk/ezbx/v2/internal/box"
)

func TestCheckBoardDistinguishesHostBridgeFailure(t *testing.T) {
	var gw, agent containerInfo
	gw.NetworkSettings.Networks = map[string]struct {
		Aliases   []string `json:"Aliases"`
		DNSNames  []string `json:"DNSNames"`
		IPAddress string   `json:"IPAddress"`
	}{
		"ezbx-main-inside": {IPAddress: "172.20.0.2"},
	}
	gw.Mounts = []struct {
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
		RW          bool   `json:"RW"`
	}{
		{Source: "/state/board-key", Destination: box.BoardKeyMount, RW: false},
	}
	args := map[string]string{"--board-key-file": box.BoardKeyMount, "--admin": "127.0.0.1:9000"}

	runCase := func(dialErr error, probeOut string, probeErr error) Report {
		var r Report
		cfg := HostConfig{
			BoardURL: "http://127.0.0.1:18087/mcp",
			Dial:     func(context.Context, string) error { return dialErr },
			Docker:   func(context.Context, ...string) ([]byte, error) { return []byte(probeOut), probeErr },
		}
		checkBoard(context.Background(), &r, cfg, gw, agent, args, "ezbx-main-inside", "ezbx-main-gateway",
			"http://127.0.0.1:18087/mcp", "/mcp", "172.20.0.2:8001", "off", "recreate")
		return r
	}

	// Host port stopped.
	r := runCase(errors.New("refused"), "", errors.New("bad gateway"))
	if !hasCheck(r, "host listener", Fail, "nothing is listening on 127.0.0.1:18087") ||
		!hasCheck(r, "upstream transport", Fail, "because nothing is listening on 127.0.0.1:18087") {
		t.Errorf("stopped bridge report: %+v", r.Checks)
	}

	// Host port listening, gateway cannot reach it.
	r = runCase(nil, "", errors.New("bad gateway"))
	if !hasCheck(r, "host listener", Pass, "listening on 127.0.0.1:18087") ||
		!hasCheck(r, "upstream transport", Fail, "host port 127.0.0.1:18087 is listening, but the gateway could not connect") {
		t.Errorf("gateway-only failure report: %+v", r.Checks)
	}

	// Both reachable.
	r = runCase(nil, `{"reachable":true}`, nil)
	if !hasCheck(r, "host listener", Pass, "listening on 127.0.0.1:18087") ||
		!hasCheck(r, "upstream transport", Pass, "reachable from this computer and the gateway") {
		t.Errorf("healthy bridge report: %+v", r.Checks)
	}
}

func hasCheck(r Report, name string, status Status, detailSub string) bool {
	for _, c := range r.Checks {
		if c.Name == name && c.Status == status && strings.Contains(c.Detail, detailSub) {
			return true
		}
	}
	return false
}

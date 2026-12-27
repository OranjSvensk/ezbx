// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OranjSvensk/ezbx/v2/internal/config"
	"github.com/OranjSvensk/ezbx/v2/internal/gateway"
	"github.com/OranjSvensk/ezbx/v2/internal/paths"
)

// The config and the gateway check the same limit; a value one accepts and
// the other refuses would make the gateway fail to start.
func TestMaxModelRequestsLimitsAgree(t *testing.T) {
	if config.MaxModelRequestsLimit != gateway.MaxModelRequestsLimit {
		t.Fatalf("config allows %d, the gateway %d", config.MaxModelRequestsLimit, gateway.MaxModelRequestsLimit)
	}
}

func TestPlanCarriesMaxModelRequests(t *testing.T) {
	root := t.TempDir()
	dirs := paths.Dirs{Config: filepath.Join(root, "config"), State: filepath.Join(root, "state")}
	spec := fmt.Sprintf("version = 1\n[box.vt]\nworkspace = '%s'\nharnesses = ['pi']\nmemory = '2g'\nnetwork = 'airgap'\n[gateway]\nmax_model_requests = 2\n", filepath.ToSlash(filepath.Join(root, "work")))
	cfg, err := config.Parse(spec)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := makePlan(t.Context(), cfg, "vt", dirs, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if flags := strings.Join(plan.GatewayArgs(), " "); !strings.Contains(flags, "--max-model-requests 2") {
		t.Errorf("the gateway isn't given the limit: %s", flags)
	}
}

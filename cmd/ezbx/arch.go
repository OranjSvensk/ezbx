// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/OranjSvensk/ezbx/v2/harnesses"
	"github.com/OranjSvensk/ezbx/v2/internal/harness"
	"github.com/OranjSvensk/ezbx/v2/internal/images"
)

// dockerArch is the CPU architecture of the containers the Docker engine
// runs, in Docker's names (amd64, arm64). Tests replace it.
var dockerArch = func(ctx context.Context) (string, error) {
	out, err := dockerIn(ctx, nil, "version", "--format", "{{.Server.Arch}}")
	if err != nil {
		return "", fmt.Errorf("couldn't ask Docker for its CPU architecture: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// checkArch refuses, before anything is built, a box image holding a
// harness whose pinned install doesn't run on arch. Without the check the
// build fails deep inside npm or pip with an error about the platform.
func checkArch(arch string, specs []images.Spec) error {
	for _, s := range specs {
		bad := harness.Unsupported(s.Harnesses, arch) // none for the gateway
		if len(bad) == 0 {
			continue
		}
		all, err := harness.LoadFS(harnesses.FS)
		if err != nil {
			return fmt.Errorf("internal error loading harnesses: %w", err)
		}
		var ok []string
		for _, m := range all {
			if m.Verified.Status == "verified" && m.Supports(arch) {
				ok = append(ok, m.ID)
			}
		}
		fix := "Keep only harnesses that run on " + arch + " with ezbx harness add ID or ezbx harness remove ID (add --box NAME when ezbx.toml has several boxes)."
		if len(ok) > 0 {
			fix += " Harnesses that run on " + arch + ": " + strings.Join(ok, ", ") + "."
		}
		return fmt.Errorf("this Docker engine runs %s containers, and the pinned install of %s runs only on %s. %s",
			arch, strings.Join(bad, ", "), otherArches(s.Harnesses, bad), fix)
	}
	return nil
}

// otherArches names the architectures the refused harnesses do support.
func otherArches(hs []harness.Manifest, ids []string) string {
	seen := map[string]bool{}
	var out []string
	for _, m := range hs {
		for _, id := range ids {
			if m.ID != id {
				continue
			}
			for _, a := range m.Architectures {
				if !seen[a] {
					seen[a] = true
					out = append(out, a)
				}
			}
		}
	}
	return strings.Join(out, " and ")
}

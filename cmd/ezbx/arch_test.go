// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"

	"github.com/OranjSvensk/ezbx/v2/harnesses"
	"github.com/OranjSvensk/ezbx/v2/internal/harness"
	"github.com/OranjSvensk/ezbx/v2/internal/images"
)

// The shipped manifests: every harness builds on amd64, and all but the
// Antigravity CLI on arm64.
// Changing a manifest's architectures should change this test on purpose.
func TestShippedArchitectures(t *testing.T) {
	all, err := harness.LoadFS(harnesses.FS)
	if err != nil {
		t.Fatal(err)
	}
	for arch, want := range map[string]string{"amd64": "", "arm64": "agy"} {
		if got := strings.Join(harness.Unsupported(all, arch), ","); got != want {
			t.Errorf("not on %s: %s, want %s", arch, got, want)
		}
	}
}

func TestCheckArch(t *testing.T) {
	gw, every, err := imageSpecs(nil, []string{"claude", "codex", "hermes", "omp", "openclaw", "opencode", "pi"})
	if err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		if err := checkArch(arch, nil); err != nil {
			t.Errorf("%s with nothing to build: %v", arch, err)
		}
		if err := checkArch(arch, []images.Spec{gw, every}); err != nil {
			t.Errorf("all seven harnesses on %s: %v", arch, err)
		}
	}

	// A harness pinned for one architecture only is refused on another,
	// before anything is built, and the refusal names the ones that fit.
	legacy := images.Spec{Kind: "box", Harnesses: []harness.Manifest{
		{ID: "legacy", Architectures: []string{"amd64"}},
		{ID: "pi", Architectures: []string{"amd64", "arm64"}},
	}}
	if err := checkArch("amd64", []images.Spec{gw, legacy}); err != nil {
		t.Errorf("an amd64-only harness on amd64: %v", err)
	}
	err = checkArch("arm64", []images.Spec{gw, legacy})
	if err == nil {
		t.Fatal("an amd64-only harness was accepted on arm64")
	}
	msg := err.Error()
	for _, want := range []string{"runs arm64 containers", "of legacy runs only on amd64", "ezbx harness remove ID", "run on arm64: claude, codex, hermes, omp, openclaw, opencode, pi."} {
		if !strings.Contains(msg, want) {
			t.Errorf("the refusal lacks %q; it was\n%s", want, msg)
		}
	}

	// The shipped harnesses are refused where neither pinned build runs.
	err = checkArch("riscv64", []images.Spec{gw, every})
	if err == nil || !strings.Contains(err.Error(), "runs only on amd64 and arm64") {
		t.Errorf("all seven on riscv64: %v", err)
	}
	// The gateway image alone is never refused: it builds for any CPU.
	if err := checkArch("riscv64", []images.Spec{gw}); err != nil {
		t.Errorf("gateway on another architecture: %v", err)
	}
}

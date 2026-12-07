package main

import (
	"strings"
	"testing"

	"github.com/OranjSvensk/ezbx/harnesses"
	"github.com/OranjSvensk/ezbx/internal/harness"
	"github.com/OranjSvensk/ezbx/internal/images"
)

// The shipped manifests: which harnesses build on arm64 today. Changing a
// manifest's architectures should change this test on purpose.
func TestShippedArchitectures(t *testing.T) {
	all, err := harness.LoadFS(harnesses.FS)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(harness.Unsupported(all, "arm64"), ","); got != "claude,codex,hermes,omp,opencode" {
		t.Errorf("x86-64 only: %s", got)
	}
	if got := harness.Unsupported(all, "amd64"); len(got) != 0 {
		t.Errorf("not on amd64: %v", got)
	}
}

func TestCheckArch(t *testing.T) {
	_, pi, err := imageSpecs(nil, []string{"pi", "openclaw"})
	if err != nil {
		t.Fatal(err)
	}
	gw, mixed, err := imageSpecs(nil, []string{"claude", "pi", "codex"})
	if err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		if err := checkArch(arch, nil); err != nil {
			t.Errorf("%s with nothing to build: %v", arch, err)
		}
		if err := checkArch(arch, []images.Spec{gw, pi}); err != nil {
			t.Errorf("pi and openclaw on %s: %v", arch, err)
		}
	}
	if err := checkArch("amd64", []images.Spec{gw, mixed}); err != nil {
		t.Errorf("claude, pi and codex on amd64: %v", err)
	}
	err = checkArch("arm64", []images.Spec{gw, pi, mixed})
	if err == nil {
		t.Fatal("claude and codex were accepted on arm64")
	}
	msg := err.Error()
	for _, want := range []string{"runs arm64 containers", "of claude, codex runs only on amd64", "ezbx harness remove ID", "run on arm64: openclaw, pi."} {
		if !strings.Contains(msg, want) {
			t.Errorf("the refusal lacks %q; it was\n%s", want, msg)
		}
	}
	// The gateway image alone is never refused: it builds for any CPU.
	if err := checkArch("riscv64", []images.Spec{gw}); err != nil {
		t.Errorf("gateway on another architecture: %v", err)
	}
}

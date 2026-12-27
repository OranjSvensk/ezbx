// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OranjSvensk/ezbx/v2/internal/config"
)

func TestHermesAutoStartConfigAndBoxUpdate(t *testing.T) {
	// Refused when hermes isn't in the box's harnesses.
	if _, err := config.Parse("version = 1\n[box.main]\nworkspace = '/w'\nharnesses = ['pi']\n[box.main.hermes]\nauto_start = true\n"); err == nil {
		t.Fatal("expected refusal when hermes is missing from harnesses")
	}

	home, work := createHome(t)
	cfgFile := filepath.Join(home, "ezbx.toml")
	initial := "version = 1\n[box.main]\nworkspace = '" + filepath.Join(work, "main") + "'\nharnesses = ['hermes']\n"
	if err := os.WriteFile(cfgFile, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"box", "update", "--box", "main", "--hermes-autostart", "--json"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), `"hermesAutoStart":true`) {
		t.Fatalf("enable autostart: %d %s / %s", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"config", "show", "--json"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), `"hermesAutoStart":true`) {
		t.Fatalf("config show autostart: %d %s / %s", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"box", "update", "--box", "main", "--no-hermes-autostart", "--json"}, &out, &errOut); code != 0 || strings.Contains(out.String(), `"hermesAutoStart":true`) {
		t.Fatalf("disable autostart: %d %s / %s", code, out.String(), errOut.String())
	}

	// Refused when hermes.discord is set without hermes in harnesses.
	if _, err := config.Parse("version = 1\n[box.main]\nworkspace = '/w'\nharnesses = ['pi']\n[box.main.hermes]\ndiscord = true\n"); err == nil {
		t.Fatal("expected refusal when hermes is missing for hermes.discord")
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"box", "update", "--box", "main", "--hermes-autostart", "--hermes-discord", "--json"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), `"hermesDiscord":true`) || !strings.Contains(out.String(), `"hermesAutoStart":true`) {
		t.Fatalf("enable discord+autostart: %d %s / %s", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"box", "update", "--box", "main", "--no-hermes-discord", "--json"}, &out, &errOut); code != 0 || strings.Contains(out.String(), `"hermesDiscord":true`) || !strings.Contains(out.String(), `"hermesAutoStart":true`) {
		t.Fatalf("disable discord while keeping autostart: %d %s / %s", code, out.String(), errOut.String())
	}
}

func TestHermesCLIValidation(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"hermes", "bogus", "--json"}, &out, &errOut); code != 2 || !strings.Contains(out.String(), `"code":"invalid_args"`) {
		t.Fatalf("bad verb: %d %s / %s", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"hermes", "logs", "--lines", "999", "--json"}, &out, &errOut); code != 2 || !strings.Contains(out.String(), `"code":"invalid_args"`) {
		t.Fatalf("bad lines: %d %s / %s", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"hermes", "status", "extra", "--json"}, &out, &errOut); code != 2 || !strings.Contains(out.String(), `"code":"invalid_args"`) {
		t.Fatalf("extra arg: %d %s / %s", code, out.String(), errOut.String())
	}
}

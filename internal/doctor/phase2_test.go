// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package doctor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceGitChecks(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "main.py"), []byte("print('hi')\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	secret := "example-remote-token-value"
	gitFn := func(_ context.Context, _ string, args ...string) (string, error) {
		key := strings.Join(args, " ")
		switch key {
		case "config --local --get core.autocrlf":
			return "", nil
		case "config --get core.autocrlf":
			return "true", nil
		case "remote":
			return "origin\n", nil
		case "remote get-url origin":
			return "https://example:" + secret + "@github.com/example/repo.git", nil
		case "config --local --get user.name":
			return "", nil
		case "config --local --get user.email":
			return "", nil
		}
		return "", nil
	}
	var r Report
	workspaceGitChecks(context.Background(), &r, HostConfig{Workspace: ws, WindowsHost: true, Git: gitFn})
	if !hasCheck(r, "line endings (CRLF)", Warn, "CRLF") {
		t.Errorf("expected CRLF warning: %+v", r.Checks)
	}
	if !hasCheck(r, "git remotes", Warn, "upstream is not configured") {
		t.Errorf("expected missing upstream warning: %+v", r.Checks)
	}
	if !hasCheck(r, "no embedded remote credentials", Fail, "origin") {
		t.Errorf("expected embedded credentials failure: %+v", r.Checks)
	}
	if !hasCheck(r, "repo-local git identity", Warn, "user.name or user.email is missing") {
		t.Errorf("expected missing identity warning: %+v", r.Checks)
	}
	for _, c := range r.Checks {
		if strings.Contains(c.Detail, secret) || strings.Contains(c.Fix, secret) {
			t.Fatalf("doctor leaked remote credential: %+v", c)
		}
	}

	// Clean repo with LF, origin + upstream, no embedded credentials, local identity.
	cleanWS := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cleanWS, ".git"), 0o700)
	_ = os.WriteFile(filepath.Join(cleanWS, "main.py"), []byte("print('hi')\n"), 0o600)
	cleanGit := func(_ context.Context, _ string, args ...string) (string, error) {
		switch strings.Join(args, " ") {
		case "config --local --get core.autocrlf":
			return "false", nil
		case "config --get core.autocrlf":
			return "false", nil
		case "remote":
			return "origin\nupstream\n", nil
		case "remote get-url origin":
			return "https://github.com/example/fork.git", nil
		case "remote get-url upstream":
			return "git@github.com:org/repo.git", nil
		case "config --local --get user.name":
			return "Example Dev", nil
		case "config --local --get user.email":
			return "dev@users.noreply.github.com", nil
		}
		return "", nil
	}
	var cr Report
	workspaceGitChecks(context.Background(), &cr, HostConfig{Workspace: cleanWS, WindowsHost: true, Git: cleanGit})
	if cr.Failed() || cr.Count()[Warn] != 0 {
		t.Errorf("expected clean repo to pass all checks: %+v", cr.Checks)
	}
}

func TestApplyHermesProbeAndRedactLog(t *testing.T) {
	var r Report
	applyHermesProbe(&r, HermesProbe{
		DiscordToken:  "set",
		AllowedUsers:  "empty",
		DiscordImport: false,
		SQLiteVersion: "3.40.1",
		State:         "stale",
	})
	if !hasCheck(r, "DISCORD_BOT_TOKEN", Pass, "value hidden") {
		t.Errorf("token check: %+v", r.Checks)
	}
	if !hasCheck(r, "DISCORD_ALLOWED_USERS", Warn, "empty") {
		t.Errorf("allowed users check: %+v", r.Checks)
	}
	if !hasCheck(r, "discord.py dependency", Fail, "not importable") {
		t.Errorf("discord.py check: %+v", r.Checks)
	}
	if !hasCheck(r, "SQLite WAL support", Warn, "3.40.1") {
		t.Errorf("sqlite warning: %+v", r.Checks)
	}
	if !hasCheck(r, "Hermes gateway", Warn, "stale gateway.pid") {
		t.Errorf("stale check: %+v", r.Checks)
	}

	// Without DISCORD_BOT_TOKEN set, missing discord.py should warn rather than fail doctor.
	var noDiscord Report
	applyHermesProbe(&noDiscord, HermesProbe{
		DiscordToken:  "missing",
		AllowedUsers:  "missing",
		DiscordImport: false,
		SQLiteVersion: "3.40.1",
		State:         "starting",
	})
	if noDiscord.Failed() {
		t.Errorf("expected missing discord.py without token not to fail: %+v", noDiscord.Checks)
	}
	if !hasCheck(noDiscord, "discord.py dependency", Warn, "optional") {
		t.Errorf("expected optional warning for discord.py without token: %+v", noDiscord.Checks)
	}

	var okR Report
	applyHermesProbe(&okR, HermesProbe{
		DiscordToken:  "set",
		AllowedUsers:  "set",
		DiscordImport: true,
		SQLiteVersion: "3.45.1",
		State:         "connected",
	})
	if okR.Failed() || okR.Count()[Warn] != 0 {
		t.Errorf("healthy hermes probe failed: %+v", okR.Checks)
	}

	sample := "DISCORD_BOT_TOKEN=abc123\nGH_TOKEN: 'example-tok'\nraw " +
		strings.Repeat("A", 24) + "." + strings.Repeat("B", 6) + "." + strings.Repeat("C", 30)
	redacted := RedactLog(sample)
	if strings.Contains(redacted, "abc123") || strings.Contains(redacted, "example-tok") || strings.Contains(redacted, strings.Repeat("C", 30)) {
		t.Fatalf("RedactLog failed to mask secret: %q", redacted)
	}
}

// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package doctor

import (
	"bytes"
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// GitRunner executes a git command inside a repo and returns trimmed stdout.
// Swappable in tests.
type GitRunner func(ctx context.Context, dir string, args ...string) (string, error)

func defaultGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return strings.TrimSpace(out.String()), err
}

func workspaceGitChecks(ctx context.Context, r *Report, cfg HostConfig) {
	if cfg.Workspace == "" {
		return
	}
	const group = "Workspace & Git"
	entries, err := os.ReadDir(cfg.Workspace)
	if err != nil {
		r.add(group, "workspace folder", Warn, "could not read "+cfg.Workspace, "Check that the workspace folder exists and is accessible.")
		return
	}
	if len(entries) == 0 {
		r.add(group, "workspace folder", Pass, "exists (empty)", "")
		return
	}
	r.add(group, "workspace folder", Pass, "exists and is non-empty", "")

	repoDir := findGitRepo(cfg.Workspace)
	if repoDir == "" {
		return
	}
	runGit := cfg.Git
	if runGit == nil {
		runGit = defaultGit
	}
	windows := cfg.WindowsHost
	if !cfg.WindowsHost && cfg.Git == nil {
		windows = runtime.GOOS == "windows"
	}

	// 1. CRLF / core.autocrlf mismatch check for Windows -> Linux mounts.
	localAuto, _ := runGit(ctx, repoDir, "config", "--local", "--get", "core.autocrlf")
	effectiveAuto, _ := runGit(ctx, repoDir, "config", "--get", "core.autocrlf")
	crlfFiles := sampleCRLFFiles(repoDir, 40)
	switch {
	case windows && (strings.EqualFold(effectiveAuto, "true") || (crlfFiles > 0 && !strings.EqualFold(localAuto, "false"))):
		detail := "Windows Git core.autocrlf is enabled on a Linux-mounted workspace"
		if crlfFiles > 0 {
			detail = "found CRLF line endings in sampled files on a Linux-mounted workspace"
		}
		r.add(group, "line endings (CRLF)", Warn, detail,
			"Set repo-local LF line endings with: git -C \""+repoDir+"\" config --local core.autocrlf false (then re-checkout files on the host if needed).")
	default:
		r.add(group, "line endings (CRLF)", Pass, "no CRLF/autocrlf mismatch detected in sample", "")
	}

	// 2. Remotes presence and embedded-credential scan (never prints secrets).
	remotesRaw, err := runGit(ctx, repoDir, "remote")
	remotes := map[string]bool{}
	if err == nil {
		for _, line := range strings.Split(remotesRaw, "\n") {
			if name := strings.TrimSpace(line); name != "" {
				remotes[name] = true
			}
		}
	}
	switch {
	case remotes["origin"] && remotes["upstream"]:
		r.add(group, "git remotes", Pass, "origin and upstream configured (for private repos, run git fetch upstream on the host)", "")
	case remotes["origin"]:
		r.add(group, "git remotes", Warn, "origin is set, but upstream is not configured",
			"If this is a fork, add upstream on the host and fetch it there so private repo credentials stay outside the box.")
	default:
		r.add(group, "git remotes", Warn, "no origin remote configured", "")
	}

	var credRemotes []string
	for name := range remotes {
		rawURL, err := runGit(ctx, repoDir, "remote", "get-url", name)
		if err != nil {
			continue
		}
		if urlHasEmbeddedCredentials(rawURL) {
			credRemotes = append(credRemotes, name)
		}
	}
	if len(credRemotes) > 0 {
		r.add(group, "no embedded remote credentials", Fail, "remote URL contains embedded credentials: "+strings.Join(credRemotes, ", "),
			"Remove tokens/passwords from the Git remote URL and keep host credentials outside the workspace.")
	} else if len(remotes) > 0 {
		r.add(group, "no embedded remote credentials", Pass, "no HTTP(S) credentials found in remote URLs", "")
	}

	// 3. Repo-local author identity.
	userName, _ := runGit(ctx, repoDir, "config", "--local", "--get", "user.name")
	userEmail, _ := runGit(ctx, repoDir, "config", "--local", "--get", "user.email")
	if userName != "" && userEmail != "" {
		r.add(group, "repo-local git identity", Pass, userName+" <"+userEmail+">", "")
	} else {
		r.add(group, "repo-local git identity", Warn, "repo-local user.name or user.email is missing",
			"Set them for this repo with git -C \""+repoDir+"\" config --local user.name and user.email.")
	}
}

func findGitRepo(workspace string) string {
	if _, err := os.Stat(filepath.Join(workspace, ".git")); err == nil {
		return workspace
	}
	// Check one level down for workspaces holding a single cloned repo.
	entries, err := os.ReadDir(workspace)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		sub := filepath.Join(workspace, e.Name())
		if _, err := os.Stat(filepath.Join(sub, ".git")); err == nil {
			return sub
		}
	}
	return ""
}

func sampleCRLFFiles(repoDir string, limit int) int {
	checked := 0
	found := 0
	_ = filepath.WalkDir(repoDir, func(p string, d os.DirEntry, err error) error {
		if err != nil || checked >= limit {
			return filepath.SkipAll
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == ".venv" || name == "venv" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() == 0 || info.Size() > 128<<10 {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil || bytes.IndexByte(data, 0) >= 0 {
			return nil // skip binary files
		}
		checked++
		if bytes.Contains(data, []byte("\r\n")) {
			found++
		}
		return nil
	})
	return found
}

func urlHasEmbeddedCredentials(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return u.User != nil && (u.User.Username() != "" || hasPassword(u.User))
}

func hasPassword(u *url.Userinfo) bool {
	_, ok := u.Password()
	return ok
}

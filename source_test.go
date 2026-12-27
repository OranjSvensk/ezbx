// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package ezbx

import (
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// The project's name is ezbx, in prose, code and file names alike. The old
// spellings must not come back: any case of "ez" + "box", with or without a
// space (ezbx-box, the box image's name, is fine). Checks every file git
// tracks or would add, or, outside a git checkout, the carried files.
func TestOneBrandName(t *testing.T) {
	old := regexp.MustCompile(`(?i)\bez[ _]?` + `box`)
	for _, s := range []string{"EZ" + "Box", "ez" + "box", "Ez" + "box", "EZ " + "Box", "ez_" + "box", "the EZ" + "BOX tool"} {
		if !old.MatchString(s) {
			t.Errorf("the check misses %q", s)
		}
	}
	for _, s := range []string{"ezbx", "ezbx-box", "ezbx-box:38dd62af2351", "freezbox"} {
		if old.MatchString(s) {
			t.Errorf("the check wrongly flags %q", s)
		}
	}
	var files []string
	if out, err := exec.Command("git", "ls-files", "--cached", "--others", "--exclude-standard").Output(); err == nil {
		files = strings.Split(strings.TrimSpace(string(out)), "\n")
	} else {
		_ = fs.WalkDir(Source, ".", func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				files = append(files, p)
			}
			return err
		})
	}
	if len(files) == 0 {
		t.Fatal("no files to check")
	}
	for _, f := range files {
		if old.MatchString(f) {
			t.Errorf("file name %s uses the old name; the project is ezbx", f)
		}
		data, err := os.ReadFile(f)
		if err != nil {
			data, err = fs.ReadFile(Source, f)
		}
		if err != nil {
			continue // removed from disk but still in the index
		}
		for i, line := range strings.Split(string(data), "\n") {
			if m := old.FindString(line); m != "" {
				t.Errorf("%s:%d says %q; the project is ezbx", f, i+1, m)
			}
		}
	}
}

// Nothing git ignores may be carried inside the program: those are private
// files (agent notes, local configs, keys). This needs a git checkout, so it
// is skipped elsewhere.
func TestSourceHoldsNoIgnoredFiles(t *testing.T) {
	var files []string
	err := fs.WalkDir(Source, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, must := range []string{"go.mod", "source.go", "docker/box.Dockerfile", "docker/gateway.Dockerfile", "harnesses/pi/package-lock.json", "catalog/packs/coding.json"} {
		found := false
		for _, f := range files {
			found = found || f == must
		}
		if !found {
			t.Errorf("%s is not carried", must)
		}
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	if err := exec.Command("git", "rev-parse", "--is-inside-work-tree").Run(); err != nil {
		t.Skip("not a git checkout")
	}
	cmd := exec.Command("git", "check-ignore", "--no-index", "--stdin")
	cmd.Stdin = strings.NewReader(strings.Join(files, "\n") + "\n")
	out, err := cmd.Output()
	// check-ignore exits 1 when nothing is ignored.
	if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Errorf("git-ignored files are carried inside the program:\n%s", out)
}

// The extra CA that ezbx build can hand to a build (EZBX_BUILD_CA) must
// never be stored in an image: only RUN steps that mount it as a secret may
// mention it or the variables that point tools at it, and a bundle such a
// step writes (a joined bundle, apt's HTTPS sources) must be removed in
// the same step. The box image must still take it, so its downloads work
// behind such a proxy; the gateway and probe images download nothing.
func TestDockerfilesKeepTheExtraCAOut(t *testing.T) {
	const mount = "--mount=type=secret,id=ezbx_extra_ca"
	tmpPath := regexp.MustCompile(`/tmp/ezbx-[a-z.]+`)
	mentions := regexp.MustCompile(`ezbx_extra_ca|ezbx-ca\.pem|SSL_CERT_FILE|SSL_CERT_DIR|NODE_EXTRA_CA_CERTS|PIP_CERT|REQUESTS_CA_BUNDLE|ezbx-apt|CAInfo`)
	for _, name := range []string{"docker/gateway.Dockerfile", "docker/box.Dockerfile", "docker/probe.Dockerfile"} {
		data, err := fs.ReadFile(Source, name)
		if err != nil {
			t.Fatal(err)
		}
		// Join continued lines into whole instructions, leaving comments out.
		var steps []string
		cur := ""
		for _, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if cur == "" && (trimmed == "" || strings.HasPrefix(trimmed, "#")) {
				continue
			}
			if body, more := strings.CutSuffix(trimmed, "\\"); more {
				cur += body + " "
				continue
			}
			steps = append(steps, cur+trimmed)
			cur = ""
		}
		mounted := 0
		for _, step := range steps {
			if !mentions.MatchString(step) {
				continue
			}
			if !strings.HasPrefix(step, "RUN "+mount) {
				t.Errorf("%s: only a RUN that mounts the extra CA as a secret may mention it: %s", name, step)
				continue
			}
			mounted++
			// Every temporary file or folder the step makes must be removed
			// by the rm that ends it.
			last := step[strings.LastIndex(step, "&& rm ")+1:]
			if !strings.HasPrefix(last, "& rm ") {
				last = ""
			}
			for _, tmp := range tmpPath.FindAllString(step, -1) {
				if !strings.Contains(last, tmp) {
					t.Errorf("%s: a step that uses %s must remove it at its end: %s", name, tmp, step)
				}
			}
		}
		if mounted == 0 && name == "docker/box.Dockerfile" {
			t.Errorf("%s: no download step takes the extra CA", name)
		}
	}
}

// A hand build from the repository root (the command at the top of each
// Dockerfile) gets what .dockerignore lets through, so it must let through
// everything source.go embeds, which is what ezbx build sends, and tools/
// for the probe image.
func TestDockerignoreLetsTheBuildFilesThrough(t *testing.T) {
	src, err := os.ReadFile("source.go")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^//go:embed (.+)$`).FindSubmatch(src)
	if m == nil {
		t.Fatal("source.go has no go:embed line")
	}
	ignore, err := os.ReadFile(".dockerignore")
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{}
	for _, line := range strings.Split(string(ignore), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "!"); ok {
			allowed[strings.TrimSuffix(rest, "/")] = true
		}
	}
	for _, need := range append(strings.Fields(string(m[1])), "tools") {
		if !allowed[need] {
			t.Errorf(".dockerignore leaves out %s, so a hand build from the repository root fails", need)
		}
	}
}

// Go only finds a release from v2 on when the major version ends the module
// path, so the install commands people copy must use the path in go.mod.
func TestInstallCommandsUseTheModulePath(t *testing.T) {
	mod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^module (\S+)`).FindSubmatch(mod)
	if m == nil {
		t.Fatal("go.mod has no module line")
	}
	want := string(m[1]) + "/cmd/ezbx"
	install := regexp.MustCompile(`go install (github\.com/[^@\s]+)@`)
	checked := 0
	for _, name := range []string{"README.md", "docs/getting-started.md", ".github/workflows/release.yml"} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range install.FindAllSubmatch(data, -1) {
			checked++
			if got := string(f[1]); got != want {
				t.Errorf("%s installs %s, want %s", name, got, want)
			}
		}
	}
	if checked == 0 {
		t.Error("found no go install command to check")
	}
}

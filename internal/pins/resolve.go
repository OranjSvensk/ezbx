// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package pins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/OranjSvensk/ezbx/v2/internal/harness"
)

const (
	registryLimit = 1 << 20
	metaLimit     = 512 << 10
	agyManifest   = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_amd64.json"
)

var (
	registryVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,5}$`)
	npmPkgNameRE    = regexp.MustCompile(`^(@[a-z0-9._-]+/)?[a-z0-9_][a-z0-9._-]*$`)
	npmMetaNameRE   = regexp.MustCompile(`^(@[a-z0-9._-]+/)?[a-z0-9._-]+$`)
	npmMetaVerRE    = regexp.MustCompile(`^[0-9.]+(?:-[a-z0-9-]+)?$`)
	sha512SRI       = regexp.MustCompile(`^sha512-[A-Za-z0-9+/]{86}==$`)
	sha512HexRE     = regexp.MustCompile(`^[0-9a-f]{128}$`)
	agyURLRE        = regexp.MustCompile(`^https://storage\.googleapis\.com/antigravity-public/antigravity-cli/\S+\.tar\.gz$`)

	binaryNPMHarnesses = map[string]bool{
		"claude":   true,
		"codex":    true,
		"opencode": true,
	}
	npmAllowedEnv = map[string]bool{
		"PATH": true, "SYSTEMROOT": true, "WINDIR": true, "COMSPEC": true, "PATHEXT": true,
		"HTTPS_PROXY": true, "HTTP_PROXY": true, "NO_PROXY": true, "NODE_EXTRA_CA_CERTS": true,
	}
)

// HTTPClient performs outbound registry requests.
type HTTPClient interface {
	Do(*http.Request) (*http.Response, error)
}

// NPMRunner executes npm in an isolated temporary directory.
type NPMRunner func(ctx context.Context, workDir string, env []string, args ...string) error

// Resolver resolves latest stable upstream harness pins on the host.
type Resolver struct {
	Client HTTPClient
	NPM    NPMRunner
	Now    func() time.Time
}

// Outcome describes what happened while resolving one harness.
type Outcome struct {
	ID       string `json:"id"`
	Bundled  string `json:"bundled"`
	Resolved string `json:"resolved"`
	Source   string `json:"source"`
	Status   string `json:"status"` // updated | up_to_date | skipped
	Note     string `json:"note,omitempty"`
}

// ResolveResult holds the validated override state, files, and per-harness outcomes.
type ResolveResult struct {
	State    State
	Files    map[string][]byte
	Outcomes []Outcome
}

// CompareVersions compares numeric stable versions; trailing zeros pad CalVer segments.
func CompareVersions(a, b string) (int, bool) {
	parse := func(v string) ([6]uint64, bool) {
		var values [6]uint64
		if !registryVersion.MatchString(v) {
			return values, false
		}
		for i, part := range strings.Split(v, ".") {
			n, err := strconv.ParseUint(part, 10, 64)
			if err != nil {
				return values, false
			}
			values[i] = n
		}
		return values, true
	}
	x, ax := parse(a)
	y, by := parse(b)
	if !ax || !by {
		return 0, false
	}
	return slices.Compare(x[:], y[:]), true
}

func (r *Resolver) client() HTTPClient {
	if r.Client != nil {
		return r.Client
	}
	return &http.Client{
		Timeout: 12 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (r *Resolver) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Resolver) getJSON(ctx context.Context, target string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ezbx-harness-resolver")
	resp, err := r.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s returned HTTP %d", target, resp.StatusCode)
	}
	return readLimited(resp.Body, limit)
}

// ResolveLatest queries upstream registries for each harness in selected and
// produces validated data-only pin overrides for harnesses strictly newer than
// the bundled version.
func (r *Resolver) ResolveLatest(ctx context.Context, base fs.FS, selected []harness.Manifest) (ResolveResult, error) {
	res := ResolveResult{
		State:    State{Schema: Schema, Harnesses: map[string]Entry{}},
		Files:    map[string][]byte{},
		Outcomes: make([]Outcome, 0, len(selected)),
	}
	stamp := r.now().UTC().Format(time.RFC3339)
	for _, m := range selected {
		switch {
		case m.ID == "agy" && m.Install.Type == "binary":
			out, entry, files, err := r.resolveAgy(ctx, m, stamp)
			if err != nil {
				return ResolveResult{}, fmt.Errorf("resolve %s: %w", m.ID, err)
			}
			res.Outcomes = append(res.Outcomes, out)
			if entry != nil {
				res.State.Harnesses[m.ID] = *entry
				for k, v := range files {
					res.Files[m.ID+"/"+k] = v
				}
			}
		case m.Install.Type == "npm":
			out, entry, files, err := r.resolveNPM(ctx, base, m, stamp)
			if err != nil {
				return ResolveResult{}, fmt.Errorf("resolve %s: %w", m.ID, err)
			}
			res.Outcomes = append(res.Outcomes, out)
			if entry != nil {
				res.State.Harnesses[m.ID] = *entry
				for k, v := range files {
					res.Files[m.ID+"/"+k] = v
				}
			}
		default:
			res.Outcomes = append(res.Outcomes, Outcome{
				ID:       m.ID,
				Bundled:  m.Install.Version,
				Resolved: m.Install.Version,
				Source:   SourceBundled,
				Status:   "skipped",
				Note:     "requires a verified wheel build; keeping bundled pin " + m.Install.Version,
			})
		}
	}
	return res, nil
}

func (r *Resolver) resolveAgy(ctx context.Context, m harness.Manifest, stamp string) (Outcome, *Entry, map[string][]byte, error) {
	raw, err := r.getJSON(ctx, agyManifest, registryLimit)
	if err != nil {
		return Outcome{}, nil, nil, err
	}
	var meta struct {
		Version     string `json:"version"`
		URL         string `json:"url"`
		DownloadURL string `json:"download_url"`
		DownloadAlt string `json:"downloadUrl"`
		SHA512      string `json:"sha512"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return Outcome{}, nil, nil, fmt.Errorf("invalid Google release manifest: %w", err)
	}
	cmp, ok := CompareVersions(meta.Version, m.Install.Version)
	if !ok {
		return Outcome{}, nil, nil, fmt.Errorf("unsupported version %q in Google release manifest", meta.Version)
	}
	if cmp <= 0 {
		return Outcome{
			ID:       m.ID,
			Bundled:  m.Install.Version,
			Resolved: m.Install.Version,
			Source:   SourceBundled,
			Status:   "up_to_date",
		}, nil, nil, nil
	}
	dlURL := meta.URL
	if dlURL == "" {
		dlURL = meta.DownloadURL
	}
	if dlURL == "" {
		dlURL = meta.DownloadAlt
	}
	if !agyURLRE.MatchString(dlURL) {
		return Outcome{}, nil, nil, fmt.Errorf("invalid release download URL %q", dlURL)
	}
	sha := strings.ToLower(strings.TrimSpace(meta.SHA512))
	if !sha512HexRE.MatchString(sha) {
		return Outcome{}, nil, nil, errors.New("invalid or missing sha512 checksum in Google release manifest")
	}
	release := struct {
		Version string `json:"version"`
		URL     string `json:"url"`
		SHA512  string `json:"sha512"`
	}{
		Version: meta.Version,
		URL:     dlURL,
		SHA512:  sha,
	}
	data, err := json.MarshalIndent(release, "", "  ")
	if err != nil {
		return Outcome{}, nil, nil, err
	}
	data = append(data, '\n')
	entry := &Entry{
		Version:    meta.Version,
		Source:     SourceLocalLatest,
		ResolvedAt: stamp,
		Files:      []string{"release.json"},
	}
	return Outcome{
		ID:       m.ID,
		Bundled:  m.Install.Version,
		Resolved: meta.Version,
		Source:   SourceLocalLatest,
		Status:   "updated",
	}, entry, map[string][]byte{"release.json": data}, nil
}

func (r *Resolver) resolveNPM(ctx context.Context, base fs.FS, m harness.Manifest, stamp string) (Outcome, *Entry, map[string][]byte, error) {
	if !npmPkgNameRE.MatchString(m.Install.Package) {
		return Outcome{}, nil, nil, fmt.Errorf("invalid npm package name %q", m.Install.Package)
	}
	distURL := "https://registry.npmjs.org/-/package/" + url.PathEscape(m.Install.Package) + "/dist-tags"
	raw, err := r.getJSON(ctx, distURL, registryLimit)
	if err != nil {
		return Outcome{}, nil, nil, err
	}
	var tags struct {
		Latest string `json:"latest"`
	}
	if err := json.Unmarshal(raw, &tags); err != nil {
		return Outcome{}, nil, nil, fmt.Errorf("invalid npm dist-tags JSON: %w", err)
	}
	cmp, ok := CompareVersions(tags.Latest, m.Install.Version)
	if !ok {
		return Outcome{}, nil, nil, fmt.Errorf("unsupported npm latest version %q", tags.Latest)
	}
	if cmp <= 0 {
		return Outcome{
			ID:       m.ID,
			Bundled:  m.Install.Version,
			Resolved: m.Install.Version,
			Source:   SourceBundled,
			Status:   "up_to_date",
		}, nil, nil, nil
	}

	origPkg, err := fs.ReadFile(base, "harnesses/"+m.ID+"/package.json")
	if err != nil {
		return Outcome{}, nil, nil, err
	}
	updatedPkg, err := updatePackageJSON(origPkg, m.Install.Version, tags.Latest)
	if err != nil {
		return Outcome{}, nil, nil, err
	}

	var lock []byte
	if binaryNPMHarnesses[m.ID] {
		lock, err = r.buildBinaryNPMLock(ctx, updatedPkg)
	} else {
		lock, err = r.buildFullNPMLock(ctx, m.ID, updatedPkg)
	}
	if err != nil {
		return Outcome{}, nil, nil, err
	}
	if err := ValidateNPMLock(updatedPkg, lock); err != nil {
		return Outcome{}, nil, nil, fmt.Errorf("invalid generated lockfile: %w", err)
	}

	entry := &Entry{
		Version:    tags.Latest,
		Source:     SourceLocalLatest,
		ResolvedAt: stamp,
		Files:      []string{"package-lock.json", "package.json"},
	}
	return Outcome{
		ID:       m.ID,
		Bundled:  m.Install.Version,
		Resolved: tags.Latest,
		Source:   SourceLocalLatest,
		Status:   "updated",
	}, entry, map[string][]byte{"package.json": updatedPkg, "package-lock.json": lock}, nil
}

func updatePackageJSON(orig []byte, oldVer, newVer string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(orig, &doc); err != nil {
		return nil, err
	}
	changes := 0
	for _, section := range []string{"dependencies", "optionalDependencies"} {
		rawSec, ok := doc[section]
		if !ok {
			continue
		}
		sec, ok := rawSec.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("package.json %s must be an object", section)
		}
		for name, v := range sec {
			pin, ok := v.(string)
			if !ok {
				continue
			}
			if pin == oldVer {
				sec[name] = newVer
				changes++
			} else if strings.HasPrefix(pin, "npm:") {
				idx := strings.LastIndex(pin, "@")
				if idx > 0 && strings.HasPrefix(pin[idx+1:], oldVer+"-") {
					sec[name] = pin[:idx+1] + newVer + pin[idx+1+len(oldVer):]
					changes++
				}
			}
		}
	}
	if changes == 0 {
		return nil, errors.New("no exact root package pin matched the bundled harness version")
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

type npmBinaryPkg struct {
	Name                 string            `json:"name"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
}

func (r *Resolver) buildBinaryNPMLock(ctx context.Context, pkgBytes []byte) ([]byte, error) {
	var pkg npmBinaryPkg
	if err := json.Unmarshal(pkgBytes, &pkg); err != nil {
		return nil, err
	}
	if len(pkg.OptionalDependencies) != 2 {
		return nil, fmt.Errorf("expected 2 Linux architecture packages, got %d", len(pkg.OptionalDependencies))
	}
	aliases := make([]string, 0, len(pkg.OptionalDependencies))
	for alias := range pkg.OptionalDependencies {
		aliases = append(aliases, alias)
	}
	sort.Strings(aliases)

	entries := map[string]any{
		"": map[string]any{
			"name":                 pkg.Name,
			"optionalDependencies": pkg.OptionalDependencies,
		},
	}
	arches := map[string]bool{}
	for _, alias := range aliases {
		pin := pkg.OptionalDependencies[alias]
		name, version := alias, pin
		if strings.HasPrefix(pin, "npm:") {
			rest := strings.TrimPrefix(pin, "npm:")
			idx := strings.LastIndex(rest, "@")
			if idx <= 0 {
				return nil, fmt.Errorf("invalid npm alias pin %q", pin)
			}
			name, version = rest[:idx], rest[idx+1:]
		}
		if !npmMetaNameRE.MatchString(name) || !npmMetaVerRE.MatchString(version) {
			return nil, fmt.Errorf("unexpected npm binary package %q@%q", name, version)
		}
		target := "https://registry.npmjs.org/" + url.PathEscape(name) + "/" + url.PathEscape(version)
		data, err := r.getJSON(ctx, target, metaLimit)
		if err != nil {
			return nil, err
		}
		var meta struct {
			Name                 string          `json:"name"`
			Version              string          `json:"version"`
			OS                   []string        `json:"os"`
			CPU                  []string        `json:"cpu"`
			Dependencies         json.RawMessage `json:"dependencies"`
			OptionalDependencies json.RawMessage `json:"optionalDependencies"`
			PeerDependencies     json.RawMessage `json:"peerDependencies"`
			BundleDependencies   json.RawMessage `json:"bundleDependencies"`
			BundledDependencies  json.RawMessage `json:"bundledDependencies"`
			Dist                 struct {
				Tarball   string `json:"tarball"`
				Integrity string `json:"integrity"`
			} `json:"dist"`
			Libc    json.RawMessage `json:"libc"`
			License json.RawMessage `json:"license"`
			Engines json.RawMessage `json:"engines"`
			Bin     json.RawMessage `json:"bin"`
		}
		if err := json.Unmarshal(data, &meta); err != nil {
			return nil, err
		}
		if meta.Name != name || meta.Version != version {
			return nil, fmt.Errorf("npm returned wrong package metadata for %s@%s", name, version)
		}
		for _, rawDeps := range []json.RawMessage{
			meta.Dependencies, meta.OptionalDependencies, meta.PeerDependencies,
			meta.BundleDependencies, meta.BundledDependencies,
		} {
			if hasJSONValue(rawDeps) {
				return nil, fmt.Errorf("binary package %s@%s gained dependencies; review packaging manually", name, version)
			}
		}
		if len(meta.OS) != 1 || meta.OS[0] != "linux" || len(meta.CPU) != 1 || (meta.CPU[0] != "arm64" && meta.CPU[0] != "x64") {
			return nil, fmt.Errorf("unexpected platform for %s@%s", name, version)
		}
		arches[meta.CPU[0]] = true
		node := map[string]any{
			"version":   version,
			"resolved":  meta.Dist.Tarball,
			"integrity": meta.Dist.Integrity,
			"os":        meta.OS,
			"cpu":       meta.CPU,
			"optional":  true,
		}
		if alias != name {
			node["name"] = name
		}
		for k, raw := range map[string]json.RawMessage{
			"libc": meta.Libc, "license": meta.License, "engines": meta.Engines, "bin": meta.Bin,
		} {
			if len(bytes.TrimSpace(raw)) > 0 {
				node[k] = raw
			}
		}
		entries["node_modules/"+alias] = node
	}
	if !arches["arm64"] || !arches["x64"] {
		return nil, errors.New("both linux arm64 and x64 binary packages are required")
	}
	lock := map[string]any{
		"name":            pkg.Name,
		"lockfileVersion": 3,
		"requires":        true,
		"packages":        entries,
	}
	out, err := json.MarshalIndent(lock, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func hasJSONValue(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null" && s != "false" && s != "{}" && s != "[]"
}

func (r *Resolver) buildFullNPMLock(ctx context.Context, id string, pkgBytes []byte) ([]byte, error) {
	runner := r.NPM
	if runner == nil {
		if _, err := exec.LookPath("npm"); err != nil {
			return nil, fmt.Errorf("npm must be on PATH to resolve %s with --latest", id)
		}
		runner = defaultNPMRunner
	}
	temp, err := os.MkdirTemp("", "ezbx-refresh-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(temp)

	if err := os.WriteFile(filepath.Join(temp, "package.json"), pkgBytes, 0o600); err != nil {
		return nil, err
	}
	emptyCfg := filepath.Join(temp, "npmrc")
	if err := os.WriteFile(emptyCfg, nil, 0o600); err != nil {
		return nil, err
	}
	env := make([]string, 0, 16)
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if ok && npmAllowedEnv[strings.ToUpper(k)] {
			env = append(env, kv)
		}
	}
	env = append(env, "HOME="+temp, "USERPROFILE="+temp, "TMPDIR="+temp)
	args := []string{
		"install", "--package-lock-only", "--ignore-scripts", "--no-audit", "--no-fund",
		"--include=optional", "--lockfile-version=3", "--registry=https://registry.npmjs.org/",
		"--userconfig", emptyCfg, "--globalconfig", emptyCfg + ".global",
		"--cache", filepath.Join(temp, "cache"), "--fetch-retries=1", "--fetch-timeout=30000",
	}
	if err := runner(ctx, temp, env, args...); err != nil {
		return nil, fmt.Errorf("npm lock generation failed for %s: %w", id, err)
	}
	lock, err := os.ReadFile(filepath.Join(temp, "package-lock.json"))
	if err != nil {
		return nil, fmt.Errorf("npm did not produce package-lock.json for %s: %w", id, err)
	}
	return lock, nil
}

func defaultNPMRunner(ctx context.Context, workDir string, env []string, args ...string) error {
	cmd := exec.CommandContext(ctx, "npm", args...)
	cmd.Dir = workDir
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

// ValidateNPMLock checks that lock is a v3 npm lockfile matching pkg with
// HTTPS registry.npmjs.org tarballs and SHA-512 integrity hashes on every
// non-bundled entry.
func ValidateNPMLock(pkgBytes, lockBytes []byte) error {
	var pkg struct {
		Dependencies         map[string]string `json:"dependencies"`
		OptionalDependencies map[string]string `json:"optionalDependencies"`
	}
	if err := json.Unmarshal(pkgBytes, &pkg); err != nil {
		return fmt.Errorf("invalid package.json: %w", err)
	}
	var lock struct {
		LockfileVersion int `json:"lockfileVersion"`
		Packages        map[string]struct {
			Dependencies         map[string]string `json:"dependencies"`
			OptionalDependencies map[string]string `json:"optionalDependencies"`
			Resolved             string            `json:"resolved"`
			Integrity            string            `json:"integrity"`
			Link                 bool              `json:"link"`
			InBundle             bool              `json:"inBundle"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(lockBytes, &lock); err != nil {
		return fmt.Errorf("invalid package-lock.json: %w", err)
	}
	root, ok := lock.Packages[""]
	if lock.LockfileVersion != 3 || !ok {
		return errors.New("npm did not generate a v3 lock")
	}
	if !equalStringMap(root.Dependencies, pkg.Dependencies) || !equalStringMap(root.OptionalDependencies, pkg.OptionalDependencies) {
		return errors.New("lock roots do not match the exact requested pins")
	}
	for _, deps := range []map[string]string{pkg.Dependencies, pkg.OptionalDependencies} {
		for name := range deps {
			if _, exists := lock.Packages["node_modules/"+name]; !exists {
				return fmt.Errorf("missing direct package or architecture artifact: %s", name)
			}
		}
	}
	isPinned := func(name string) bool {
		row, exists := lock.Packages[name]
		if !exists || row.Link || !sha512SRI.MatchString(row.Integrity) {
			return false
		}
		u, err := url.Parse(row.Resolved)
		if err != nil {
			return false
		}
		return u.Scheme == "https" && u.Host == "registry.npmjs.org" &&
			strings.HasSuffix(u.Path, ".tgz") && u.RawQuery == "" && u.Fragment == ""
	}
	for name, row := range lock.Packages {
		if name == "" || isPinned(name) {
			continue
		}
		if row.InBundle && row.Resolved == "" && row.Integrity == "" && !row.Link {
			parent := name
			found := false
			for {
				idx := strings.LastIndex(parent, "/node_modules/")
				if idx < 0 {
					break
				}
				parent = parent[:idx]
				if isPinned(parent) {
					found = true
					break
				}
			}
			if found {
				continue
			}
			return errors.New("bundled dependency has no registry-pinned parent")
		}
		return errors.New("lock contains a non-registry package or missing SHA-512 integrity")
	}
	return nil
}

func equalStringMap(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

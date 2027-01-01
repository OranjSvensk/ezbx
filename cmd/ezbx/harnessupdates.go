// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/OranjSvensk/ezbx/v2/internal/harness"
)

const registryLimit = 1 << 20

var registryVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,5}$`)
var npmRegistryName = regexp.MustCompile(`^(@[a-z0-9._-]+/)?[a-z0-9_][a-z0-9._-]*$`)
var pipRegistryName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

type registryGetter interface {
	Do(*http.Request) (*http.Response, error)
}

type harnessUpdate struct {
	ID       string `json:"id"`
	Package  string `json:"package"`
	Registry string `json:"registry"`
	Pinned   string `json:"pinned"`
	Latest   string `json:"latest,omitempty"`
	Status   string `json:"status"`
	Detail   string `json:"detail,omitempty"`
}

func registryClient() *http.Client {
	return &http.Client{
		Timeout: 8 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// Compare numeric stable versions; trailing zeros pad CalVer release segments.
func compareRegistryVersions(a, b string) (int, bool) {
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

func checkHarnessUpdate(ctx context.Context, client registryGetter, m harness.Manifest) harnessUpdate {
	row := harnessUpdate{ID: m.ID, Package: m.Install.Package, Pinned: m.Install.Version, Status: "unavailable"}
	target := ""
	switch m.Install.Type {
	case "binary":
		if m.ID != "agy" {
			row.Status = "unsupported"
			return row
		}
		row.Registry = "google"
		target = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_amd64.json"
	case "npm":
		row.Registry = "npm"
		if npmRegistryName.MatchString(row.Package) {
			target = "https://registry.npmjs.org/-/package/" + url.PathEscape(row.Package) + "/dist-tags"
		}
	case "pip":
		if m.ID == "hermes" && m.Install.Tag != "" {
			row.Registry = "github"
			target = "https://api.github.com/repos/NousResearch/hermes-agent/releases/latest"
			break
		}
		row.Registry = "pypi"
		if pipRegistryName.MatchString(row.Package) {
			target = "https://pypi.org/pypi/" + url.PathEscape(row.Package) + "/json"
		}
	default:
		row.Status, row.Detail = "unsupported", "No supported package registry for this installation method."
		return row
	}
	if target == "" {
		row.Detail = "Invalid package name in the embedded manifest."
		return row
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		row.Detail = "Could not construct registry request."
		return row
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ezbx-harness-updates")
	resp, err := client.Do(req)
	if err != nil {
		row.Detail = "Registry request failed or timed out."
		return row
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		row.Detail = fmt.Sprintf("Registry returned HTTP %d.", resp.StatusCode)
		return row
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, registryLimit+1))
	if err != nil || len(payload) > registryLimit {
		row.Detail = "Registry response could not be read within the size limit."
		return row
	}
	var metadata struct {
		Version    string `json:"version"`
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Latest     string `json:"latest"`
		Info       struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"info"`
		URLs []struct {
			Yanked *bool `json:"yanked"`
		} `json:"urls"`
	}
	if json.Unmarshal(payload, &metadata) != nil {
		row.Detail = "Registry returned invalid JSON metadata."
		return row
	}
	latest := metadata.Latest
	if row.Registry == "google" {
		latest = metadata.Version
	}
	if row.Registry == "github" {
		if metadata.Draft || metadata.Prerelease || !strings.HasPrefix(metadata.Tag, "v") {
			row.Detail = "GitHub did not return a stable release tag."
			return row
		}
		latest = strings.TrimPrefix(metadata.Tag, "v")
		row.Detail = "GitHub release tag. The bundled wheel metadata version is " + m.Install.WheelVersion + "."
	}
	if row.Registry == "pypi" {
		latest = metadata.Info.Version
		canonical := func(n string) string {
			return pythonRegistrySeparators.ReplaceAllString(strings.ToLower(n), "-")
		}
		if canonical(metadata.Info.Name) != canonical(row.Package) ||
			!slices.ContainsFunc(metadata.URLs, func(file struct {
				Yanked *bool `json:"yanked"`
			}) bool {
				return file.Yanked != nil && !*file.Yanked
			}) {
			row.Detail = "PyPI did not confirm a non-yanked release of the exact package."
			return row
		}
	}
	cmp, ok := compareRegistryVersions(latest, row.Pinned)
	if !ok {
		row.Detail = "Registry or pinned version is not a supported numeric stable version."
		return row
	}
	row.Latest = latest
	switch {
	case cmp > 0:
		row.Status = "update_available"
	case cmp == 0:
		row.Status = "up_to_date"
	default:
		row.Status = "pinned_ahead"
	}

	return row
}

var pythonRegistrySeparators = regexp.MustCompile(`[-_.]+`)

func runHarnessUpdates(args []string, stdout, stderr io.Writer, client registryGetter) int {
	fs := flag.NewFlagSet("harness updates", flag.ContinueOnError)
	fs.SetOutput(stderr)
	offline := fs.Bool("offline", false, "list bundled versions without contacting registries")
	jsonOut := fs.Bool("json", false, "print registry comparison as JSON")
	ids, rest, err := parseInterleaved(fs, args)
	if err != nil {
		return 2
	}
	if len(rest) > 0 {
		fmt.Fprintln(stderr, "Usage: ezbx harness updates [ID...] [--json]")
		return 2
	}
	known, err := verifiedHarnesses()
	if err != nil {
		return report(stderr, err)
	}
	for _, id := range ids {
		if !slices.ContainsFunc(known, func(m harness.Manifest) bool { return m.ID == id }) {
			return report(stderr, usageError(fmt.Sprintf("unknown verified harness %q", id)))
		}
	}
	selected := make([]harness.Manifest, 0, len(known))
	for _, m := range known {
		if len(ids) == 0 || slices.Contains(ids, m.ID) {
			selected = append(selected, m)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	rows := make([]harnessUpdate, len(selected))
	var wg sync.WaitGroup
	for i, m := range selected {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if *offline {
				rows[i] = harnessUpdate{ID: m.ID, Package: m.Install.Package, Pinned: m.Install.Version, Status: "bundled"}
				return
			}
			rows[i] = checkHarnessUpdate(ctx, client, m)
		}()
	}
	wg.Wait()
	if *jsonOut {
		if err := json.NewEncoder(stdout).Encode(rows); err != nil {
			return report(stderr, err)
		}
	} else {
		for _, row := range rows {
			latest := row.Latest
			if latest == "" {
				latest = "unknown"
			}
			fmt.Fprintf(stdout, "  %-10s %-5s %-14s -> %-14s %s\n", row.ID, row.Registry, row.Pinned, latest, strings.ReplaceAll(row.Status, "_", " "))
			if row.Detail != "" {
				fmt.Fprintf(stdout, "    %s\n", row.Detail)
			}
		}
		fmt.Fprintln(stdout, "Registry check only. No packages, pins, or boxes were changed.")
	}
	if slices.ContainsFunc(rows, func(row harnessUpdate) bool { return row.Status == "unavailable" }) {
		return 1
	}
	return 0
}

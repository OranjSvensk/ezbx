// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/OranjSvensk/ezbx/v2/harnesses"
	"github.com/OranjSvensk/ezbx/v2/internal/box"
	"github.com/OranjSvensk/ezbx/v2/internal/config"
	"github.com/OranjSvensk/ezbx/v2/internal/harness"
	"github.com/OranjSvensk/ezbx/v2/internal/paths"
	"github.com/OranjSvensk/ezbx/v2/internal/pins"
	"github.com/OranjSvensk/ezbx/v2/internal/snapshot"
)

var detectedVersionRE = regexp.MustCompile(`\d+(?:\.\d+){1,4}`)

type boxListEntry struct {
	Name             string   `json:"name"`
	Configured       bool     `json:"configured"`
	State            string   `json:"state"`
	Workspace        string   `json:"workspace,omitempty"`
	NetworkMode      string   `json:"networkMode,omitempty"`
	Harnesses        []string `json:"harnesses"`
	Account          []string `json:"account,omitempty"`
	ImageTag         string   `json:"imageTag,omitempty"`
	ImageCurrent     *bool    `json:"imageCurrent,omitempty"`
	HomeVolumeExists bool     `json:"homeVolumeExists"`
	ContainerCount   int      `json:"containerCount"`
}

type inspectedContainer struct {
	Name     string `json:"name"`
	Role     string `json:"role"`
	Running  bool   `json:"running"`
	Health   string `json:"health,omitempty"`
	Image    string `json:"image,omitempty"`
	Managed  bool   `json:"managed"`
	BoxLabel string `json:"boxLabel"`
}

type inspectedNetwork struct {
	Name     string `json:"name"`
	Role     string `json:"role"`
	Managed  bool   `json:"managed"`
	BoxLabel string `json:"boxLabel"`
}

type inspectedVolume struct {
	Name      string `json:"name"`
	Exists    bool   `json:"exists"`
	Managed   bool   `json:"managed"`
	BoxLabel  string `json:"boxLabel,omitempty"`
	Size      string `json:"size"`
	SizeBytes int64  `json:"sizeBytes"`
}

type inspectedImage struct {
	ID                    string   `json:"id"`
	Name                  string   `json:"name"`
	Kind                  string   `json:"kind,omitempty"`
	Size                  string   `json:"size"`
	Harnesses             []string `json:"harnesses,omitempty"`
	Inputs                string   `json:"inputs,omitempty"`
	OwnedByBox            bool     `json:"ownedByBox"`
	SharedWith            []string `json:"sharedWith,omitempty"`
	InUseByOtherContainer bool     `json:"inUseByOtherContainer"`
	EligibleForBoxCleanup bool     `json:"eligibleForBoxCleanup"`
}

type inspectedStateDir struct {
	Path      string `json:"path"`
	Exists    bool   `json:"exists"`
	Files     int    `json:"files"`
	SizeBytes int64  `json:"sizeBytes"`
	Size      string `json:"size"`
	Snapshots int    `json:"snapshots"`
	Backups   int    `json:"backups"`
}

type inspectedBuildCache struct {
	Size        string `json:"size"`
	Reclaimable string `json:"reclaimable"`
	Available   bool   `json:"available"`
	Note        string `json:"note"`
}

type inspectedStorage struct {
	StateBytes            int64  `json:"stateBytes"`
	StateSize             string `json:"stateSize"`
	VolumeBytes           int64  `json:"volumeBytes"`
	VolumeSize            string `json:"volumeSize"`
	BuildCacheSize        string `json:"buildCacheSize"`
	BuildCacheReclaimable string `json:"buildCacheReclaimable"`
}

type inspectedHarness struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	Package             string `json:"package"`
	BundledVersion      string `json:"bundledVersion"`
	ActiveVersion       string `json:"activeVersion,omitempty"`
	PinSource           string `json:"pinSource,omitempty"`
	InstalledVersion    string `json:"installedVersion"`
	VersionSource       string `json:"versionSource"`
	ImageMatchesBundled bool   `json:"imageMatchesBundled"`
}

type boxInspectReport struct {
	Name               string             `json:"name"`
	Configured         bool               `json:"configured"`
	State              string             `json:"state"`
	Workspace          string             `json:"workspace,omitempty"`
	NetworkMode        string             `json:"networkMode,omitempty"`
	ConfigMode         string             `json:"configNetworkMode,omitempty"`
	Allow              []string           `json:"allow"`
	Harnesses          []string           `json:"harnesses"`
	Account            []string           `json:"account,omitempty"`
	Tools              []string           `json:"tools"`
	EzbxVersion        string             `json:"ezbxVersion"`
	Problems           []string           `json:"problems,omitempty"`
	RenameSupported    bool               `json:"renameSupported"`
	RenameNote         string             `json:"renameNote"`
	Resources          map[string]any     `json:"resources"`
	Storage            inspectedStorage   `json:"storage"`
	InstalledHarnesses []inspectedHarness `json:"installedHarnesses"`
}

const renameBoxNote = "Box Docker IDs stay fixed after creation to preserve the home volume and sign-in; create a new named box to change the ID."

func parseDockerSize(raw string) int64 {
	s := strings.TrimSpace(raw)
	if s == "" || s == "N/A" || s == "-" {
		return -1
	}
	// Strip parenthetical reclaimable suffix like "12.3MB (100%)"
	if i := strings.IndexByte(s, ' '); i > 0 {
		s = s[:i]
	}
	i := 0
	for i < len(s) && ((s[i] >= '0' && s[i] <= '9') || s[i] == '.') {
		i++
	}
	if i == 0 {
		return -1
	}
	val, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return -1
	}
	unit := strings.ToUpper(strings.TrimSpace(s[i:]))
	mult := float64(1)
	switch unit {
	case "", "B":
		mult = 1
	case "KB", "K":
		mult = 1000
	case "KIB":
		mult = 1024
	case "MB", "M":
		mult = 1000 * 1000
	case "MIB":
		mult = 1024 * 1024
	case "GB", "G":
		mult = 1000 * 1000 * 1000
	case "GIB":
		mult = 1024 * 1024 * 1024
	case "TB", "T":
		mult = 1000 * 1000 * 1000 * 1000
	case "TIB":
		mult = 1024 * 1024 * 1024 * 1024
	default:
		return -1
	}
	return int64(val * mult)
}

func readBuildCache(ctx context.Context, r *box.Runner) inspectedBuildCache {
	bc := inspectedBuildCache{
		Size:        "unknown",
		Reclaimable: "unknown",
		Available:   false,
		Note:        "Read-only summary. ezbx never runs global Docker prune.",
	}
	out, err := r.Docker(ctx, nil, "system", "df", "--format", "{{json .}}")
	if err != nil {
		return bc
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		var row struct {
			Type        string `json:"Type"`
			Size        string `json:"Size"`
			Reclaimable string `json:"Reclaimable"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &row) == nil && strings.EqualFold(row.Type, "Build Cache") {
			bc.Size = row.Size
			bc.Reclaimable = row.Reclaimable
			bc.Available = true
			return bc
		}
	}
	return bc
}

func readVolumeSize(ctx context.Context, r *box.Runner, volName string) (string, int64) {
	out, err := r.Docker(ctx, nil, "system", "df", "-v", "--format", "{{json .}}")
	if err != nil {
		return "unknown", -1
	}
	var payload struct {
		Volumes []struct {
			Name string `json:"Name"`
			Size string `json:"Size"`
		} `json:"Volumes"`
	}
	if json.Unmarshal(out, &payload) != nil {
		return "unknown", -1
	}
	for _, v := range payload.Volumes {
		if v.Name == volName {
			if strings.TrimSpace(v.Size) == "" {
				return "unknown", -1
			}
			return v.Size, parseDockerSize(v.Size)
		}
	}
	return "unknown", -1
}

func splitNonEmpty(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func runBoxList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("box list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgFlag := fs.String("config", "", "config file")
	asJSON := fs.Bool("json", false, "print one JSON result")
	words, rest, err := parseInterleaved(fs, args)
	if err != nil {
		return 2
	}
	fail := func(err error) int {
		if *asJSON {
			return writeResult(stdout, "", nil, err)
		}
		return report(stderr, err)
	}
	if len(words) > 0 || len(rest) > 0 {
		return fail(usageError("Usage: ezbx box list [--config FILE] [--json]"))
	}
	dirs, err := paths.Default()
	if err != nil {
		return fail(err)
	}
	cfgFile := dirs.ConfigFile(*cfgFlag, os.Getenv)
	var cfg *config.Config
	if _, err := os.Stat(cfgFile); err == nil {
		cfg, err = config.Load(cfgFile)
		if err != nil {
			return fail(err)
		}
	} else if *cfgFlag != "" || os.Getenv("EZBX_CONFIG") != "" {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r := &box.Runner{Docker: dockerIn}
	entries, err := listBoxes(ctx, r, cfg, dirs)
	if err != nil {
		return fail(err)
	}
	if *asJSON {
		return writeResult(stdout, "", map[string]any{"configFile": cfgFile, "boxes": entries}, nil)
	}
	if len(entries) == 0 {
		fmt.Fprintln(stdout, "No ezbx boxes found.")
		return 0
	}
	for _, e := range entries {
		src := "configured"
		if !e.Configured {
			src = "docker-only"
		}
		fmt.Fprintf(stdout, "  %-24s %-10s %-11s %s\n", e.Name, e.State, src, strings.Join(e.Harnesses, ","))
	}
	return 0
}

func listBoxes(ctx context.Context, r *box.Runner, cfg *config.Config, dirs paths.Dirs) ([]boxListEntry, error) {
	if err := r.CheckDocker(ctx); err != nil {
		return nil, err
	}
	managed, err := r.ListManagedResources(ctx)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	if cfg != nil {
		for _, n := range cfg.Names() {
			names[n] = true
		}
	}
	containersByBox := map[string]int{}
	hasVolume := map[string]bool{}
	for _, res := range managed {
		if res.BoxLabel == "" {
			continue
		}
		names[res.BoxLabel] = true
		switch res.Kind {
		case "container":
			containersByBox[res.BoxLabel]++
		case "volume":
			if res.Name == box.NamesFor(res.BoxLabel).Home {
				hasVolume[res.BoxLabel] = true
			}
		}
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	entries := make([]boxListEntry, 0, len(sorted))
	for _, name := range sorted {
		t := target{name: name, cfg: cfg, dirs: dirs}
		b := t.box()
		entry := boxListEntry{
			Name:             name,
			Configured:       b != nil,
			Harnesses:        []string{},
			HomeVolumeExists: hasVolume[name],
			ContainerCount:   containersByBox[name],
		}
		if b != nil {
			entry.Harnesses = nonNil(b.Harnesses)
			entry.Account = b.Account
			entry.NetworkMode = b.Network
			if ws, err := workspaceOf(b); err == nil {
				entry.Workspace = ws
			}
		}
		if st, err := statusOf(ctx, r, t); err == nil {
			entry.State = st.State
			if st.NetworkMode != "" {
				entry.NetworkMode = st.NetworkMode
			}
			entry.ImageTag = st.ImageTag
			entry.ImageCurrent = st.ImageCurrent
		} else {
			entry.State = "unknown"
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func runBoxInspect(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("box inspect", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgFlag := fs.String("config", "", "config file")
	boxFlag := fs.String("box", "", "box name")
	versions := fs.Bool("versions", false, "probe installed harness versions inside a running box")
	asJSON := fs.Bool("json", false, "print one JSON result")
	words, rest, err := parseInterleaved(fs, args)
	if err != nil {
		return 2
	}
	fail := func(name string, err error) int {
		if *asJSON {
			return writeResult(stdout, name, nil, err)
		}
		return report(stderr, err)
	}
	if len(words) > 0 || len(rest) > 0 {
		return fail(*boxFlag, usageError("Usage: ezbx box inspect [--box NAME] [--config FILE] [--versions] [--json]"))
	}
	t, err := resolveBox(*cfgFlag, *boxFlag)
	if err != nil {
		return fail(*boxFlag, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r := &box.Runner{Docker: dockerIn}
	rep, err := inspectBox(ctx, r, t, *versions)
	if *asJSON {
		return writeResult(stdout, t.name, rep, err)
	}
	if err != nil {
		return report(stderr, err)
	}
	fmt.Fprintf(stdout, "Box %q: %s (configured=%v)\n", rep.Name, rep.State, rep.Configured)
	if rep.Workspace != "" {
		fmt.Fprintf(stdout, "  workspace: %s\n", rep.Workspace)
	}
	fmt.Fprintf(stdout, "  volume:    %s\n", rep.Storage.VolumeSize)
	fmt.Fprintf(stdout, "  state:     %s\n", rep.Storage.StateSize)
	fmt.Fprintf(stdout, "  cache:     %s (reclaimable %s)\n", rep.Storage.BuildCacheSize, rep.Storage.BuildCacheReclaimable)
	for _, h := range rep.InstalledHarnesses {
		ver := h.InstalledVersion
		if ver == "" {
			ver = "unknown"
		}
		fmt.Fprintf(stdout, "  harness %-8s installed=%s bundled=%s (%s)\n", h.ID, ver, h.BundledVersion, h.VersionSource)
	}
	return 0
}

func probeHarnessVersion(ctx context.Context, r *box.Runner, containerName, binary string) string {
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := r.Docker(pctx, nil, "exec", "--user", "agent", containerName, binary, "--version")
	if err != nil {
		return ""
	}
	return detectedVersionRE.FindString(string(out))
}

func inspectBox(ctx context.Context, r *box.Runner, t target, probeVersions bool) (boxInspectReport, error) {
	b := t.box()
	st, err := statusOf(ctx, r, t)
	if err != nil {
		return boxInspectReport{}, err
	}
	n := box.NamesFor(t.name)
	rep := boxInspectReport{
		Name:               t.name,
		Configured:         b != nil,
		State:              st.State,
		Workspace:          st.Workspace,
		NetworkMode:        st.NetworkMode,
		ConfigMode:         st.ConfigMode,
		Allow:              nonNil(st.Allow),
		Harnesses:          []string{},
		Tools:              []string{},
		EzbxVersion:        plainVersion(),
		Problems:           st.Problems,
		RenameSupported:    false,
		RenameNote:         renameBoxNote,
		InstalledHarnesses: []inspectedHarness{},
	}
	if b != nil {
		rep.Harnesses = nonNil(b.Harnesses)
		rep.Account = b.Account
		rep.Tools = nonNil(b.Tools)
	}

	containers := []inspectedContainer{}
	boxRunning := false
	for _, c := range []struct{ name, role string }{
		{n.Box, "box"}, {n.Gateway, "gateway"}, {box.AdminName(t.name), "admin"},
	} {
		f, err := r.LookupOwned(ctx, "container", c.name)
		if err != nil {
			return boxInspectReport{}, err
		}
		if !f.Exists {
			continue
		}
		item := inspectedContainer{Name: c.name, Role: c.role, Managed: f.Managed, BoxLabel: f.BoxLabel}
		if f.Managed && f.BoxLabel == t.name {
			if info, err := r.Inspect(ctx, c.name); err == nil {
				item.Running = info.Running
				item.Health = info.Health
				item.Image = info.Image
				if c.role == "box" {
					boxRunning = info.Running
				}
			}
		}
		containers = append(containers, item)
	}

	networks := []inspectedNetwork{}
	for _, netItem := range []struct{ name, role string }{
		{n.Inside, "inside"}, {n.Outside, "outside"},
	} {
		f, err := r.LookupOwned(ctx, "network", netItem.name)
		if err != nil {
			return boxInspectReport{}, err
		}
		if f.Exists {
			networks = append(networks, inspectedNetwork{Name: netItem.name, Role: netItem.role, Managed: f.Managed, BoxLabel: f.BoxLabel})
		}
	}

	vol := inspectedVolume{Name: n.Home, Size: "not present", SizeBytes: 0}
	vf, err := r.LookupOwned(ctx, "volume", n.Home)
	if err != nil {
		return boxInspectReport{}, err
	}
	if vf.Exists {
		vol.Exists, vol.Managed, vol.BoxLabel = true, vf.Managed, vf.BoxLabel
		vol.Size, vol.SizeBytes = readVolumeSize(ctx, r, n.Home)
	}

	stateDir := t.dirs.Box(t.name)
	stateInfo := inspectedStateDir{Path: stateDir, Size: "0 B"}
	if info, err := os.Stat(stateDir); err == nil && info.IsDir() {
		sz, files := dirSize(stateDir)
		stateInfo.Exists = true
		stateInfo.Files = files
		stateInfo.SizeBytes = sz
		stateInfo.Size = snapshot.Bytes(sz)
		stateInfo.Snapshots = countGlob(filepath.Join(stateDir, "snapshots", "snaps", "*.json"))
		stateInfo.Backups = countGlob(filepath.Join(stateDir, "backups", "*"))
	}

	imgs, err := r.DetailedImages(ctx)
	if err != nil {
		return boxInspectReport{}, err
	}
	usedByOthers, err := imagesUsedByOthers(ctx, r, n, t.name)
	if err != nil {
		return boxInspectReport{}, err
	}
	own, others := imageOwnersWithDirs(t.cfg, t.dirs, t.name)
	allByBox := boxImagesWithDirs(t.cfg, t.dirs)
	inspectedImgs := make([]inspectedImage, 0, len(imgs))
	boxImageInputs := map[string]string{}
	for _, img := range imgs {
		var shared []string
		for otherName, tags := range allByBox {
			if otherName != t.name && slices.Contains(tags, img.Name) {
				shared = append(shared, otherName)
			}
		}
		sort.Strings(shared)
		inUse := usedByOthers[img.Name] || usedByOthers[img.ID]
		eligible := own[img.Name] && others[img.Name] == "" && !inUse
		inspectedImgs = append(inspectedImgs, inspectedImage{
			ID: img.ID, Name: img.Name, Kind: img.Kind, Size: img.Size,
			Harnesses: splitNonEmpty(img.Harnesses), Inputs: img.Inputs,
			OwnedByBox: own[img.Name], SharedWith: shared,
			InUseByOtherContainer: inUse, EligibleForBoxCleanup: eligible,
		})
		if img.Kind == "box" {
			boxImageInputs[img.Name] = img.Inputs
		}
	}

	buildCache := readBuildCache(ctx, r)
	rep.Resources = map[string]any{
		"containers": containers,
		"networks":   networks,
		"volume":     vol,
		"images":     inspectedImgs,
		"stateDir":   stateInfo,
		"buildCache": buildCache,
	}
	rep.Storage = inspectedStorage{
		StateBytes:            stateInfo.SizeBytes,
		StateSize:             stateInfo.Size,
		VolumeBytes:           vol.SizeBytes,
		VolumeSize:            vol.Size,
		BuildCacheSize:        buildCache.Size,
		BuildCacheReclaimable: buildCache.Reclaimable,
	}

	want, _ := expectedImages(t)
	wantBox, hasWantBox := want["box"]
	expectedMatched := hasWantBox && boxImageInputs[wantBox.Tag] == wantBox.Inputs
	allManifests, _ := harness.LoadFS(harnesses.FS)
	pinState, _ := pins.Load(t.dirs.Box(t.name))
	for _, id := range rep.Harnesses {
		m, ok := harness.Find(allManifests, id)
		h := inspectedHarness{ID: id, VersionSource: "unknown"}
		if ok {
			h.Name = m.Name
			h.Package = m.Install.Package
			h.BundledVersion = m.Install.Version
			h.ActiveVersion, h.PinSource = pins.EffectiveVersion(pinState, m)
		}
		if probeVersions && boxRunning && ok && m.Binary != "" {
			if probed := probeHarnessVersion(ctx, r, n.Box, m.Binary); probed != "" {
				h.InstalledVersion = probed
				h.VersionSource = "container_probe"
				h.ImageMatchesBundled = probed == h.BundledVersion
			}
		}
		if h.InstalledVersion == "" && expectedMatched && h.ActiveVersion != "" {
			h.InstalledVersion = h.ActiveVersion
			h.VersionSource = "verified_image"
			h.ImageMatchesBundled = h.InstalledVersion == h.BundledVersion
		}
		rep.InstalledHarnesses = append(rep.InstalledHarnesses, h)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return rep, err
	}
	return rep, nil
}

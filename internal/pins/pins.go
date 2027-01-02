// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

// Package pins stores optional per-box harness pin overrides and overlays them
// onto the embedded build files without replacing any install script or
// manifest.
package pins

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/OranjSvensk/ezbx/v2/internal/harness"
)

const (
	// Schema is the version of pins.json.
	Schema = 1
	// SourceBundled identifies versions embedded inside the ezbx binary.
	SourceBundled = "bundled"
	// SourceLocalLatest identifies versions resolved directly on the host.
	SourceLocalLatest = "local-latest"
	// SourceVerifiedFeed identifies versions obtained from the signed feed.
	SourceVerifiedFeed = "verified-feed"

	stateFileName = "pins.json"
)

var (
	harnessIDRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	// Allowed data files that a pin override may replace. Scripts and
	// manifests are intentionally excluded.
	allowedFiles = map[string]bool{
		"package.json":              true,
		"package-lock.json":         true,
		"release.json":              true,
		"requirements.lock":         true,
		"requirements-discord.lock": true,
	}
	validSources = map[string]bool{
		SourceLocalLatest:  true,
		SourceVerifiedFeed: true,
	}
)

// State describes the active per-box harness pin overrides stored in
// <boxStateDir>/pins/pins.json.
type State struct {
	Schema    int              `json:"schema"`
	Harnesses map[string]Entry `json:"harnesses,omitempty"`
}

// Entry records the overridden version and data files for one harness.
type Entry struct {
	Version    string   `json:"version"`
	Source     string   `json:"source"`
	ResolvedAt string   `json:"resolvedAt,omitempty"`
	Files      []string `json:"files"`
}

// Snapshot holds an in-memory copy of a box's pins directory so a failed build
// can roll back to the previous pin state.
type Snapshot struct {
	Exists   bool
	RawState []byte
	Files    map[string][]byte // keyed by "<id>/<file>"
}

// Dir returns the pin override directory for a box state folder.
func Dir(boxStateDir string) string {
	return filepath.Join(boxStateDir, "pins")
}

// AllowedFile reports whether name is an allowlisted pin data file basename.
func AllowedFile(name string) bool {
	return allowedFiles[name]
}

// Load reads <boxStateDir>/pins/pins.json and validates its contents.
// Missing state returns an empty Schema=1 State with a nil error.
func Load(boxStateDir string) (State, error) {
	if boxStateDir == "" {
		return State{Schema: Schema}, nil
	}
	file := filepath.Join(Dir(boxStateDir), stateFileName)
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return State{Schema: Schema}, nil
	}
	if err != nil {
		return State{}, fmt.Errorf("read pins state %s: %w", file, err)
	}
	st, err := parseState(raw)
	if err != nil {
		return State{}, fmt.Errorf("invalid pins state %s: %w", file, err)
	}
	return st, nil
}

func parseState(raw []byte) (State, error) {
	var st State
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&st); err != nil {
		return State{}, err
	}
	if err := validateState(st); err != nil {
		return State{}, err
	}
	return st, nil
}

func validateState(st State) error {
	if st.Schema != Schema {
		return fmt.Errorf("unsupported pins schema %d", st.Schema)
	}
	for id, e := range st.Harnesses {
		if !harnessIDRE.MatchString(id) {
			return fmt.Errorf("invalid harness id %q", id)
		}
		if !validSources[e.Source] {
			return fmt.Errorf("harness %s: invalid pin source %q", id, e.Source)
		}
		if !registryVersion.MatchString(e.Version) {
			return fmt.Errorf("harness %s: invalid version %q", id, e.Version)
		}
		if len(e.Files) == 0 {
			return fmt.Errorf("harness %s: override must list at least one data file", id)
		}
		seen := map[string]bool{}
		for _, f := range e.Files {
			if !AllowedFile(f) {
				return fmt.Errorf("harness %s: disallowed pin file %q", id, f)
			}
			if seen[f] {
				return fmt.Errorf("harness %s: duplicate pin file %q", id, f)
			}
			seen[f] = true
		}
	}
	return nil
}

// Save validates st and writes the active override files and pins.json into
// <boxStateDir>/pins. If st has no harnesses, the pins directory is removed.
// Missing entries in files fall back to bytes already present in the existing
// pins directory for that harness.
func Save(boxStateDir string, st State, files map[string][]byte) error {
	if boxStateDir == "" {
		return errors.New("cannot save pins without a box state directory")
	}
	st.Schema = Schema
	if len(st.Harnesses) == 0 {
		return Clear(boxStateDir)
	}
	if err := validateState(st); err != nil {
		return err
	}
	root := Dir(boxStateDir)
	// Reject any unexpected or disallowed keys passed in files.
	for key := range files {
		id, name, ok := strings.Cut(key, "/")
		if !ok || strings.Contains(name, "/") || !harnessIDRE.MatchString(id) || !AllowedFile(name) {
			return fmt.Errorf("disallowed pin override file %q", key)
		}
		e, exists := st.Harnesses[id]
		if !exists || !slices.Contains(e.Files, name) {
			return fmt.Errorf("unexpected pin override file %q", key)
		}
	}

	// Materialize all bytes before mutating disk.
	materialized := make(map[string][]byte, len(files))
	for id, e := range st.Harnesses {
		sort.Strings(e.Files)
		st.Harnesses[id] = e
		for _, name := range e.Files {
			key := id + "/" + name
			if data, ok := files[key]; ok {
				materialized[key] = data
				continue
			}
			existing, err := os.ReadFile(filepath.Join(root, id, name))
			if err != nil {
				return fmt.Errorf("missing pin override file %q: %w", key, err)
			}
			materialized[key] = existing
		}
	}

	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}

	// Write each harness's allowlisted files.
	for id, e := range st.Harnesses {
		dir := filepath.Join(root, id)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		want := map[string]bool{}
		for _, name := range e.Files {
			want[name] = true
			dst := filepath.Join(dir, name)
			if err := writeAtomic(dst, materialized[id+"/"+name], 0o600); err != nil {
				return err
			}
		}
		// Remove stale files left inside this harness directory.
		entries, err := os.ReadDir(dir)
		if err == nil {
			for _, ent := range entries {
				if !want[ent.Name()] {
					_ = os.RemoveAll(filepath.Join(dir, ent.Name()))
				}
			}
		}
	}

	// Remove harness directories no longer listed in state.
	entries, err := os.ReadDir(root)
	if err == nil {
		for _, ent := range entries {
			if ent.Name() == stateFileName || ent.Name() == stateFileName+".tmp" {
				continue
			}
			if _, keep := st.Harnesses[ent.Name()]; !keep {
				_ = os.RemoveAll(filepath.Join(root, ent.Name()))
			}
		}
	}

	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeAtomic(filepath.Join(root, stateFileName), raw, 0o600)
}

func writeAtomic(dst string, data []byte, mode os.FileMode) error {
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Clear removes all per-box pin overrides.
func Clear(boxStateDir string) error {
	if boxStateDir == "" {
		return nil
	}
	return os.RemoveAll(Dir(boxStateDir))
}

// Capture copies the box's current pins directory into memory for rollback.
func Capture(boxStateDir string) (Snapshot, error) {
	if boxStateDir == "" {
		return Snapshot{}, nil
	}
	root := Dir(boxStateDir)
	raw, err := os.ReadFile(filepath.Join(root, stateFileName))
	if errors.Is(err, os.ErrNotExist) {
		return Snapshot{Exists: false}, nil
	}
	if err != nil {
		return Snapshot{}, fmt.Errorf("capture pins state: %w", err)
	}
	st, err := parseState(raw)
	if err != nil {
		return Snapshot{}, fmt.Errorf("capture pins state: %w", err)
	}
	snap := Snapshot{
		Exists:   true,
		RawState: raw,
		Files:    make(map[string][]byte),
	}
	for id, e := range st.Harnesses {
		for _, name := range e.Files {
			data, err := os.ReadFile(filepath.Join(root, id, name))
			if err != nil {
				return Snapshot{}, fmt.Errorf("capture pin file %s/%s: %w", id, name, err)
			}
			snap.Files[id+"/"+name] = data
		}
	}
	return snap, nil
}

// Restore restores a pins directory captured by Capture.
func Restore(boxStateDir string, snap Snapshot) error {
	if boxStateDir == "" {
		return nil
	}
	if !snap.Exists {
		return Clear(boxStateDir)
	}
	st, err := parseState(snap.RawState)
	if err != nil {
		return err
	}
	return Save(boxStateDir, st, snap.Files)
}

// PruneStale drops any override whose version is older than or equal to the
// bundled version for that harness, saving or clearing pins.json if changed.
func PruneStale(boxStateDir string, bundled map[string]string) (State, bool, error) {
	st, err := Load(boxStateDir)
	if err != nil {
		return State{}, false, err
	}
	if len(st.Harnesses) == 0 {
		return st, false, nil
	}
	changed := false
	for id, e := range st.Harnesses {
		bv, ok := bundled[id]
		if !ok {
			continue
		}
		if cmp, ok := CompareVersions(e.Version, bv); ok && cmp <= 0 {
			delete(st.Harnesses, id)
			changed = true
		}
	}
	if !changed {
		return st, false, nil
	}
	if err := Save(boxStateDir, st, nil); err != nil {
		return State{}, false, err
	}
	return st, true, nil
}

// EffectiveVersion returns the active version and source for m under st.
func EffectiveVersion(st State, m harness.Manifest) (version, source string) {
	if e, ok := st.Harnesses[m.ID]; ok {
		return e.Version, e.Source
	}
	return m.Install.Version, SourceBundled
}

// OverlayFS layers allowlisted data files from <boxStateDir>/pins over base.
// Scripts, manifests, Dockerfiles, and all other paths always come from base.
func OverlayFS(base fs.FS, boxStateDir string) (fs.FS, State, error) {
	st, err := Load(boxStateDir)
	if err != nil {
		return nil, State{}, err
	}
	if len(st.Harnesses) == 0 {
		return base, st, nil
	}
	allowed := make(map[string]string)
	root := Dir(boxStateDir)
	for id, e := range st.Harnesses {
		for _, name := range e.Files {
			if !AllowedFile(name) {
				continue
			}
			rel := path.Join("harnesses", id, name)
			allowed[rel] = filepath.Join(root, id, name)
		}
	}
	if len(allowed) == 0 {
		return base, st, nil
	}
	return &overlayFS{base: base, files: allowed}, st, nil
}

type overlayFS struct {
	base  fs.FS
	files map[string]string // slash-separated fs path -> host file path
}

func (o *overlayFS) Open(name string) (fs.File, error) {
	if host, ok := o.files[name]; ok {
		data, err := os.ReadFile(host)
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: name, Err: err}
		}
		return &memFile{name: path.Base(name), data: data, r: bytes.NewReader(data)}, nil
	}
	return o.base.Open(name)
}

func (o *overlayFS) ReadFile(name string) ([]byte, error) {
	if host, ok := o.files[name]; ok {
		data, err := os.ReadFile(host)
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: name, Err: err}
		}
		return data, nil
	}
	return fs.ReadFile(o.base, name)
}

type memFile struct {
	name string
	data []byte
	r    *bytes.Reader
}

func (f *memFile) Stat() (fs.FileInfo, error) {
	return memFileInfo{name: f.name, size: int64(len(f.data))}, nil
}
func (f *memFile) Read(p []byte) (int, error) { return f.r.Read(p) }
func (f *memFile) Close() error               { return nil }

type memFileInfo struct {
	name string
	size int64
}

func (i memFileInfo) Name() string       { return i.name }
func (i memFileInfo) Size() int64        { return i.size }
func (i memFileInfo) Mode() fs.FileMode  { return 0o444 }
func (i memFileInfo) ModTime() time.Time { return time.Time{} }
func (i memFileInfo) IsDir() bool        { return false }
func (i memFileInfo) Sys() any           { return nil }

// readLimited drains r up to limit bytes and fails if more data follows.
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response exceeded size limit (%d bytes)", limit)
	}
	return data, nil
}

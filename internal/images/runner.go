// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package images

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Runner runs docker. Docker captures a command's output; Stream lets a long
// command (a build) print straight to the person's terminal.
type Runner struct {
	Docker func(ctx context.Context, stdin []byte, args ...string) ([]byte, error)
	Stream func(ctx context.Context, stdin []byte, args ...string) error
	Out    io.Writer
	Now    func() time.Time
	// NoCache builds every layer again, for an image that may be damaged.
	NoCache bool
	// ExtraCA is a file of extra certificate authorities (PEM) that the
	// build's downloads trust, for a network whose proxy signs HTTPS with its
	// own authority. It reaches only the download steps, as a build secret,
	// so it is never stored in an image and doesn't change the image's name.
	// Empty means none. See docs/build.md.
	ExtraCA string
}

// ExtraCAEnv names the environment variable ezbx build reads ExtraCA from,
// and ExtraCAMountID is the build secret's id in the Dockerfiles.
const (
	ExtraCAEnv     = "EZBX_BUILD_CA"
	ExtraCAMountID = "ezbx_extra_ca"
)

// extraCAArgs is the docker build option that hands the extra authorities
// to the build, or nothing when there are none.
func (r *Runner) extraCAArgs() ([]string, error) {
	if r.ExtraCA == "" {
		return nil, nil
	}
	// docker reads --secret as comma-separated key=value pairs, so a comma
	// in the path would be misread.
	if strings.Contains(r.ExtraCA, ",") {
		return nil, fmt.Errorf("%s is %q, and a path with a comma in it can't be passed to docker build. Move the file to a path without one", ExtraCAEnv, r.ExtraCA)
	}
	abs, err := filepath.Abs(r.ExtraCA)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ExtraCAEnv, err)
	}
	if info, err := os.Stat(abs); err != nil || info.IsDir() || info.Size() == 0 {
		return nil, fmt.Errorf("%s names %s, which isn't a readable certificate file. Point it at a PEM file of certificate authorities, or unset it", ExtraCAEnv, abs)
	}
	return []string{"--secret", "id=" + ExtraCAMountID + ",src=" + abs}, nil
}

// ErrNotBuilt means the image for these inputs isn't on this computer.
type ErrNotBuilt struct{ Tag string }

func (e ErrNotBuilt) Error() string {
	return fmt.Sprintf("the image %s isn't built yet. Run ezbx build (it needs the internet once)", e.Tag)
}

// Check reports whether the spec's image is on this computer and was built
// from these inputs. An image with the right name but another inputs label
// was made some other way, and is refused.
func (r *Runner) Check(ctx context.Context, s Spec) error {
	out, err := r.Docker(ctx, nil, "image", "inspect", "--format", "{{index .Config.Labels \""+InputsLabel+"\"}}", s.Tag())
	if err != nil {
		return ErrNotBuilt{Tag: s.Tag()}
	}
	if got := strings.TrimSpace(string(out)); got != s.Inputs {
		return fmt.Errorf("the image %s wasn't built by ezbx build from these files (its %s label is %q). Remove it, then run ezbx build", s.Tag(), InputsLabel, got)
	}
	return nil
}

// Built is what one build produced, as recorded in images.json.
type Built struct {
	Tag      string            `json:"tag"`
	ID       string            `json:"id"`
	Inputs   string            `json:"inputs"`
	Built    string            `json:"built"`              // RFC 3339
	Previous string            `json:"previous,omitempty"` // the tag this one replaced
	Snapshot string            `json:"debianSnapshot,omitempty"`
	Packages map[string]string `json:"debianPackages,omitempty"`
	Tools    []string          `json:"tools,omitempty"`
	Harness  map[string]string `json:"harnesses,omitempty"` // id -> version reported by the program
}

// Build builds the image, then reads back what it got. The build context
// goes to docker on standard input, so nothing is written to disk.
func (r *Runner) Build(ctx context.Context, s Spec) (Built, error) {
	tar, err := s.Context()
	if err != nil {
		return Built{}, err
	}
	ca, err := r.extraCAArgs()
	if err != nil {
		return Built{}, err
	}
	fmt.Fprintf(r.Out, "building %s (%s image)\n", s.Tag(), s.Kind)
	args := s.BuildArgs()
	var opts []string
	if r.NoCache {
		opts = append(opts, "--no-cache")
	}
	if len(ca) > 0 {
		fmt.Fprintf(r.Out, "trusting the extra certificate authorities in %s for this build's downloads\n", r.ExtraCA)
		opts = append(opts, ca...)
	}
	args = append(append([]string{args[0]}, opts...), args[1:]...)
	if err := r.Stream(ctx, tar, args...); err != nil {
		return Built{}, fmt.Errorf("building %s failed (see the output above): %w", s.Tag(), err)
	}
	if err := r.Check(ctx, s); err != nil {
		return Built{}, fmt.Errorf("after the build: %w", err)
	}
	return r.Observe(ctx, s)
}

// Observe records an image that is on this computer: its ID and, for the box,
// the Debian snapshot and package versions and the harness versions it got.
func (r *Runner) Observe(ctx context.Context, s Spec) (Built, error) {
	b := Built{Tag: s.Tag(), Inputs: s.Inputs, Built: r.now().UTC().Format(time.RFC3339), Tools: s.Tools.IDs()}
	out, err := r.Docker(ctx, nil, "image", "inspect", "--format", "{{.Id}}", s.Tag())
	if err != nil {
		return Built{}, fmt.Errorf("reading the image ID of %s: %w", s.Tag(), err)
	}
	b.ID = strings.TrimSpace(string(out))
	if s.Kind != "box" {
		return b, nil
	}
	// A throwaway container with no network and no privileges prints the
	// facts: the snapshot line, then package=version lines, then one
	// harness:id=version line per harness. Ids and command names are checked
	// when manifests load (letters, digits, dots and dashes), so they are
	// safe as words in the script.
	pkgs := append([]string{"ca-certificates", "git"}, s.Tools.Debian...)
	var pairs []string
	for _, m := range s.Harnesses {
		pairs = append(pairs, m.ID+"="+m.Binary)
	}
	script := `sed -n 's|^URIs: http://snapshot\.debian\.org/archive/debian/||p' /etc/apt/sources.list.d/debian.sources | head -n 1
dpkg-query -W -f '${Package}=${Version}\n' "$@"
for h in ` + strings.Join(pairs, " ") + `; do printf 'harness:%s=%s\n' "${h%%=*}" "$("${h#*=}" --version 2>/dev/null | head -n 1)"; done`
	args := append([]string{"run", "--rm", "--label", ManagedLabel, "--network", "none", "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges", "--entrypoint", "sh", s.Tag(), "-c", script, "sh"}, pkgs...)
	out, err = r.Docker(ctx, nil, args...)
	if err != nil {
		return Built{}, fmt.Errorf("reading the versions in %s: %w", s.Tag(), err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	b.Snapshot = strings.TrimRight(strings.TrimSpace(lines[0]), "/")
	b.Packages = map[string]string{}
	for _, l := range lines[1:] {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		id, isHarness := strings.CutPrefix(k, "harness:")
		switch {
		case !ok:
		case isHarness:
			if b.Harness == nil {
				b.Harness = map[string]string{}
			}
			b.Harness[id] = v
		default:
			b.Packages[k] = v
		}
	}
	return b, nil
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Record is images.json: what was last built on this computer, by kind and
// also by tag so multiple boxes with different images keep their own details.
type Record struct {
	Version int              `json:"version"`
	Images  map[string]Built `json:"images"`
	ByTag   map[string]Built `json:"byTag,omitempty"`
}

// RecordFile is where the record lives: next to ezbx.toml.
func RecordFile(configDir string) string { return filepath.Join(configDir, "images.json") }

// ReadRecord reads the record; a missing file is an empty record.
func ReadRecord(file string) (Record, error) {
	rec := Record{Version: 1, Images: map[string]Built{}, ByTag: map[string]Built{}}
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return rec, nil
	}
	if err != nil {
		return rec, err
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		return rec, fmt.Errorf("%s: %w", file, err)
	}
	if rec.Images == nil {
		rec.Images = map[string]Built{}
	}
	if rec.ByTag == nil {
		rec.ByTag = map[string]Built{}
	}
	return rec, nil
}

// Lookup returns the recorded build for s, checking per-tag records first and
// falling back to older images.json files that stored only Images[kind].
func (rec Record) Lookup(s Spec) (Built, bool) {
	if b, ok := rec.ByTag[s.Tag()]; ok {
		return b, true
	}
	if b, ok := rec.Images[s.Kind]; ok && b.Tag == s.Tag() {
		return b, true
	}
	return Built{}, false
}

// Put stores a build, remembering the tag it replaces (kept by prune) and
// keeping each built tag's metadata in ByTag for multi-box setups.
func (rec *Record) Put(kind string, b Built) {
	if rec.Images == nil {
		rec.Images = map[string]Built{}
	}
	if rec.ByTag == nil {
		rec.ByTag = map[string]Built{}
	}
	if old, ok := rec.Images[kind]; ok && old.Tag != b.Tag {
		b.Previous = old.Tag
	} else if ok {
		b.Previous = old.Previous
	}
	if b.Previous == "" {
		if prev, ok := rec.ByTag[b.Tag]; ok {
			b.Previous = prev.Previous
		}
	}
	rec.Images[kind] = b
	rec.ByTag[b.Tag] = b
}

// Write saves the record through a temporary file, so a crash never leaves
// half a file.
func (rec Record) Write(file string) error {
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// Keep lists the tags prune must leave: the current ones and the ones they
// replaced.
func (rec Record) Keep(current ...Spec) map[string]bool {
	keep := map[string]bool{}
	for _, s := range current {
		keep[s.Tag()] = true
		if b, ok := rec.ByTag[s.Tag()]; ok && b.Previous != "" {
			keep[b.Previous] = true
		}
		if b, ok := rec.Images[s.Kind]; ok {
			if b.Tag == s.Tag() && b.Previous != "" {
				keep[b.Previous] = true
			} else if b.Tag != s.Tag() {
				keep[b.Tag] = true // the last build becomes the one to go back to
			}
		}
	}
	return keep
}

// Old lists ezbx's own gateway and box images that prune may remove: those
// labelled ezbx.managed, with a name, not kept, and not used by any
// container (running or stopped). The used ones are listed apart.
func (r *Runner) Old(ctx context.Context, keep map[string]bool) (old, inUse []string, err error) {
	out, err := r.Docker(ctx, nil, "image", "ls", "--filter", "label="+ManagedLabel, "--format", "{{.Repository}}:{{.Tag}}")
	if err != nil {
		return nil, nil, fmt.Errorf("listing images: %w", err)
	}
	used, err := r.Docker(ctx, nil, "container", "ls", "--all", "--format", "{{.Image}}")
	if err != nil {
		return nil, nil, fmt.Errorf("listing containers: %w", err)
	}
	usedBy := map[string]bool{}
	for _, line := range strings.Split(string(used), "\n") {
		usedBy[strings.TrimSpace(line)] = true
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		tag := strings.TrimSpace(line)
		repo, version, _ := strings.Cut(tag, ":")
		switch {
		case (repo != GatewayRepo && repo != BoxRepo) || version == "" || version == "<none>" || keep[tag]:
		case usedBy[tag]:
			inUse = append(inUse, tag)
		default:
			old = append(old, tag)
		}
	}
	sort.Strings(old)
	sort.Strings(inUse)
	return old, inUse, nil
}

// Remove removes one image by name. Docker refuses an image a container
// still uses, and that refusal is returned.
func (r *Runner) Remove(ctx context.Context, tag string) error {
	if _, err := r.Docker(ctx, nil, "image", "rm", tag); err != nil {
		return fmt.Errorf("removing %s: %w", tag, err)
	}
	return nil
}

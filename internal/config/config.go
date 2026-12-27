// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

// Package config reads and checks ezbx.toml.
//
// Unknown keys are refused, so a typo such as "netwrok" is an error rather
// than a setting that is quietly ignored.
package config

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/OranjSvensk/ezbx/v2/internal/format"
	"github.com/OranjSvensk/ezbx/v2/internal/paths"
	"github.com/OranjSvensk/ezbx/v2/internal/readonly"
)

// Config is the whole file.
type Config struct {
	Version int              `toml:"version"`
	Box     map[string]*Box  `toml:"box"`
	Engine  Engine           `toml:"engine"`
	Models  map[string]Model `toml:"models"`
	Gateway Gateway          `toml:"gateway"`
	names   []string         // box names, sorted
}

// Box is one sandbox: a gateway and a box container.
type Box struct {
	Workspace string     `toml:"workspace"` // the only folder the agent can write to
	Memory    string     `toml:"memory"`    // Docker's form, such as 4g or 512m
	CPUs      float64    `toml:"cpus"`      // 0 means no limit
	PIDs      int        `toml:"pids"`      // process limit
	Network   string     `toml:"network"`   // airgap | off | allow | on
	Allow     []string   `toml:"allow"`     // extra hosts for allow mode
	Harnesses []string   `toml:"harnesses"`
	Account   []string   `toml:"account"` // the harnesses that use your account with their maker, not the local model
	Tools     []string   `toml:"tools"`   // tool ids and "pack:" names; nil when the key is left out
	Board     *Board     `toml:"board"`
	Hermes    *Hermes    `toml:"hermes"`
	ReadOnly  []ReadOnly `toml:"readonly"`
	Snapshots Snapshots  `toml:"snapshots"`
}

// Hermes holds optional runtime settings for the Hermes Agent harness.
type Hermes struct {
	AutoStart bool `toml:"auto_start"` // start `hermes gateway run` when the box starts
	Discord   bool `toml:"discord"`    // install the pinned opt-in discord.py extra in the box image
}

// Snapshots says what snapshots of the workspace leave out and how many
// automatic ones are kept. Empty values mean the defaults.
type Snapshots struct {
	Skip    []string `toml:"skip"`     // names to leave out, at any depth; nil means the defaults
	MaxFile string   `toml:"max_file"` // larger files are left out, such as 100m
	Keep    int      `toml:"keep"`     // automatic snapshots kept
}

// ReadOnly is a folder the agent may read but not change, shown in the box
// as /readonly/<name>. See docs/readonly.md.
type ReadOnly struct {
	Path   string   `toml:"path"`
	Name   string   `toml:"name"`   // under /readonly; the folder's own name, lowercased, if empty
	Mask   []string `toml:"mask"`   // masked on top of readonly.Defaults
	Unmask []string `toml:"unmask"` // defaults to show after all, written exactly
}

// Engine is the model server on this computer: where it is and which API it
// speaks. ezbx works with any server that offers one of the API kinds in
// providers/ (see docs/engine-adapters.md), whatever program runs it.
type Engine struct {
	API    string `toml:"api"`     // auto, or an API kind such as openai or lmstudio
	URL    string `toml:"url"`     // the server's address; the only one ezbx up contacts
	KeyEnv string `toml:"key_env"` // NAME of an environment variable, never the key
	Host   string `toml:"host"`    // Host header to send, like --upstream-host

	// DefaultModel is the model the gateway uses when a request asks for
	// the model "default", so a harness can name one model whatever the
	// server has loaded. It belongs to this server: a new url drops it.
	DefaultModel string `toml:"default_model"`
}

// DefaultAPI means: use the most specific API kind the server answers.
const DefaultAPI = "auto"

// Model holds facts about one model that engines don't report.
type Model struct {
	Name          string `toml:"name"`
	ContextWindow int    `toml:"context"`
	MaxTokens     int    `toml:"max_tokens"`
	Reasoning     *bool  `toml:"reasoning"`
}

// Gateway settings.
type Gateway struct {
	Log *bool `toml:"log"` // keep a request log; on by default

	// MaxModelRequests is how many model requests each box's gateway sends
	// to the engine at once; the rest wait their turn. 0 means no limit.
	MaxModelRequests int `toml:"max_model_requests"`
}

// MaxModelRequestsLimit is the largest gateway.max_model_requests. The
// gateway has the same limit (gateway.MaxModelRequestsLimit).
const MaxModelRequestsLimit = 64

// Defaults used when the file leaves a value out.
// (There is no fixed default memory limit: it comes from Docker's memory.)
const (
	DefaultPIDs    = 512
	DefaultNetwork = "off"
)

// oldEngine explains the engine settings of ezbx 0.2 and earlier, which named
// an engine (engine.use and [engine.<id>] tables) instead of an address.
const oldEngine = `the [engine] section changed: ezbx now works with any server by the API it speaks. Write it as
  [engine]
  url = "http://127.0.0.1:PORT"   # the server's address
  api = "auto"                    # or openai or lmstudio
with key_env and host there too if you had them (ezbx engine detect lists the servers it finds)`

// Load reads and checks a config file.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, &InvalidError{Err: fmt.Errorf("no config file at %s. Copy ezbx.toml.example there and edit it", path)}
		}
		return nil, &InvalidError{Err: err}
	}
	c, err := Parse(string(data))
	if err != nil {
		return nil, &InvalidError{Err: fmt.Errorf("%s: %w", path, err)}
	}
	return c, nil
}

// InvalidError means ezbx.toml can't be used as it is: it is missing,
// unreadable, not valid TOML, or has a setting ezbx refuses. The runtime
// contract reports it as config_invalid.
type InvalidError struct{ Err error }

func (e *InvalidError) Error() string { return e.Err.Error() }
func (e *InvalidError) Unwrap() error { return e.Err }

// Parse reads and checks a config from text.
func Parse(text string) (*Config, error) {
	c, err := parse(text)
	if err != nil {
		return nil, &InvalidError{Err: err}
	}
	return c, nil
}

func parse(text string) (*Config, error) {
	c := &Config{}
	bad, err := format.DecodeTOML([]byte(text), c)
	if err != nil {
		return nil, err // a ParseError already reads "line N: ..."
	}
	if len(bad) > 0 {
		var keys []string
		for _, k := range bad {
			if len(k) >= 2 && k[0] == "engine" && (k[1] == "use" || len(k) > 2) {
				return nil, errors.New(oldEngine)
			}
			keys = append(keys, k.String())
		}
		return nil, fmt.Errorf("unknown setting: %s", strings.Join(keys, ", "))
	}
	if err := c.check(); err != nil {
		return nil, err
	}
	return c, nil
}

var (
	boxNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	memoryRE  = regexp.MustCompile(`^[1-9][0-9]*[kmg]$`)
	envNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	toolRE    = regexp.MustCompile(`^(pack:)?[a-z][a-z0-9-]{0,31}$`)
	hostRE    = regexp.MustCompile(`^(\*\.)?[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
)

// HostName reports whether s is an allowlist entry: a host name such as
// registry.npmjs.org, or *.example.com for the names under it. A wildcard
// over a top-level domain (*.com) is refused, and so is an address such as
// 10.0.0.1: allowlists hold names, never addresses.
func HostName(s string) bool {
	if !hostRE.MatchString(s) {
		return false
	}
	// No top-level domain is all digits, so a last label of digits means
	// the text is an address (or a broken one).
	last := s[strings.LastIndexByte(s, '.')+1:]
	return strings.Trim(last, "0123456789") != ""
}

// NetworkModes are the network modes, from the most closed to the most open:
// airgap (no model route, no internet), off (the model route only), allow
// (the model route and listed hosts) and on (the public internet too).
var NetworkModes = []string{"airgap", "off", "allow", "on"}

// NetworkMode reports whether s is one of the network modes.
func NetworkMode(s string) bool { return slices.Contains(NetworkModes, s) }

// CheckDefaultModel refuses a default model the gateway couldn't use: the
// alias itself, or a name the gateway can't put in a header (up to 200
// printable ASCII characters, the gateway's rule).
func CheckDefaultModel(s string) error {
	switch {
	case s == "default":
		return errors.New(`can't be "default", the alias itself; name a model the server lists`)
	case len(s) > 200:
		return errors.New("is too long (200 characters at most)")
	case strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r > 0x7e }):
		return errors.New("may hold only printable ASCII characters")
	}
	return nil
}

// MemoryValue reports whether s is a memory limit in Docker's form, such as
// 4g or 512m.
func MemoryValue(s string) bool { return memoryRE.MatchString(strings.ToLower(s)) }

// BoxName reports whether s can be used in Docker resource names.
func BoxName(s string) bool { return boxNameRE.MatchString(s) }

func (c *Config) check() error {
	if c.Version != 1 {
		return fmt.Errorf("version must be 1 (found %d)", c.Version)
	}
	if len(c.Box) == 0 {
		return errors.New("no box: add a [box.main] section")
	}
	for name, b := range c.Box {
		if !BoxName(name) {
			return fmt.Errorf("box name %q: use up to 32 lowercase letters, digits and dashes", name)
		}
		if b == nil {
			return fmt.Errorf("box.%s is empty", name)
		}
		if err := b.check(name); err != nil {
			return err
		}
		c.names = append(c.names, name)
	}
	sort.Strings(c.names)
	if err := c.checkWorkspaces(); err != nil {
		return err
	}
	e := &c.Engine
	if e.API == "" {
		e.API = DefaultAPI
	}
	// Which kinds exist is the adapters' business; the command checks api.
	if e.URL != "" && !strings.HasPrefix(e.URL, "http://") && !strings.HasPrefix(e.URL, "https://") {
		return errors.New("engine.url must start with http:// or https://")
	}
	if e.KeyEnv != "" && !envNameRE.MatchString(e.KeyEnv) {
		return errors.New("engine.key_env is the NAME of an environment variable, such as ENGINE_API_KEY, never the key itself")
	}
	if e.KeyEnv != "" && e.URL == "" {
		return errors.New("engine.key_env needs url too, such as url = 'http://127.0.0.1:PORT', so the key is only ever sent to that address")
	}
	if err := CheckDefaultModel(e.DefaultModel); err != nil {
		return errors.New("engine.default_model " + err.Error())
	}
	if n := c.Gateway.MaxModelRequests; n < 0 || n > MaxModelRequestsLimit {
		return fmt.Errorf("gateway.max_model_requests must be 0 (no limit) to %d", MaxModelRequestsLimit)
	}
	for id, m := range c.Models {
		if m.ContextWindow < 0 || m.MaxTokens < 0 {
			return fmt.Errorf("models.%q: sizes can't be negative", id)
		}
	}
	return nil
}

func (b *Box) check(name string) error {
	p := "box." + name + "."
	if strings.TrimSpace(b.Workspace) == "" {
		return errors.New(p + "workspace is required: the one folder the agent can write to")
	}
	// An empty memory limit means: work it out from Docker's memory when the
	// box starts (see setup.MemoryFor).
	b.Memory = strings.ToLower(b.Memory)
	if b.Memory != "" && !MemoryValue(b.Memory) {
		return fmt.Errorf("%smemory %q: use a whole number and k, m or g, such as 4g", p, b.Memory)
	}
	if b.CPUs < 0 {
		return errors.New(p + "cpus can't be negative")
	}
	if b.PIDs == 0 {
		b.PIDs = DefaultPIDs
	}
	if b.PIDs < 64 {
		return errors.New(p + "pids must be at least 64")
	}
	if b.Network == "" {
		b.Network = DefaultNetwork
	}
	if !NetworkMode(b.Network) {
		return fmt.Errorf("%snetwork %q: use airgap, off, allow or on", p, b.Network)
	}
	if b.Board != nil {
		if err := b.Board.Check(); err != nil {
			return fmt.Errorf("%sboard.%w", p, err)
		}
	}
	if b.Hermes != nil && b.Hermes.AutoStart && !slices.Contains(b.Harnesses, "hermes") {
		return errors.New(p + `hermes.auto_start needs "hermes" in harnesses`)
	}
	if b.Hermes != nil && b.Hermes.Discord && !slices.Contains(b.Harnesses, "hermes") {
		return errors.New(p + `hermes.discord needs "hermes" in harnesses`)
	}
	for _, h := range b.Allow {
		if !HostName(h) {
			return fmt.Errorf("%sallow %q: use a host name such as registry.npmjs.org or *.example.com", p, h)
		}
	}
	if len(b.Harnesses) == 0 {
		return errors.New(p + `harnesses is empty: add at least one, such as ["pi"]`)
	}
	for _, id := range b.Account {
		if !slices.Contains(b.Harnesses, id) {
			return fmt.Errorf("%saccount %q isn't in harnesses", p, id)
		}
	}
	if len(b.Account) > 0 && b.Network == "off" {
		return errors.New(p + `account needs network = "allow" (or "on"): with "off" the harness can't reach its maker's service`)
	}
	// Only the form is checked here; the catalogue decides whether a tool or
	// pack exists, when the image is planned.
	for _, t := range b.Tools {
		if !toolRE.MatchString(t) {
			return fmt.Errorf(`%stools %q: use a tool id such as "ffmpeg" or a pack such as "pack:coding"`, p, t)
		}
	}
	for _, s := range b.Snapshots.Skip {
		if s == "" || strings.ContainsAny(s, `/\`) || s == "." || s == ".." {
			return fmt.Errorf("%ssnapshots.skip %q: use a folder or file name such as node_modules or *.log, not a path", p, s)
		}
		if _, err := path.Match(s, ""); err != nil {
			return fmt.Errorf("%ssnapshots.skip %q: %v", p, s, err)
		}
	}
	b.Snapshots.MaxFile = strings.ToLower(b.Snapshots.MaxFile)
	if b.Snapshots.MaxFile != "" && !MemoryValue(b.Snapshots.MaxFile) {
		return fmt.Errorf("%ssnapshots.max_file %q: use a whole number and k, m or g, such as 100m", p, b.Snapshots.MaxFile)
	}
	if b.Snapshots.Keep < 0 {
		return errors.New(p + "snapshots.keep can't be negative")
	}
	names := map[string]bool{}
	for i, r := range b.ReadOnly {
		q := fmt.Sprintf("%sreadonly[%d].", p, i)
		if strings.TrimSpace(r.Path) == "" {
			return errors.New(q + "path is required: the folder the agent may read")
		}
		if r.Name != "" {
			if err := readonly.CheckName(r.Name); err != nil {
				return errors.New(q + err.Error())
			}
			if names[r.Name] {
				return fmt.Errorf("%sname %q is used twice; give each read-only folder its own name", q, r.Name)
			}
			names[r.Name] = true
		}
		for _, m := range r.Mask {
			if err := readonly.CheckPattern(m); err != nil {
				return fmt.Errorf("%smask %q %v", q, m, err)
			}
		}
		for _, u := range r.Unmask {
			if !readonly.IsDefault(u) {
				return fmt.Errorf("%sunmask %q isn't one of the default masks; write it exactly as listed in docs/readonly.md", q, u)
			}
		}
	}
	return nil
}

// NeedsEngine reports whether the box uses the model server on this computer.
// An airgap box uses no model, and a harness with an account uses its maker's.
func (b *Box) NeedsEngine() bool {
	return b.Network != "airgap" && slices.ContainsFunc(b.Harnesses, func(id string) bool { return !slices.Contains(b.Account, id) })
}

// checkWorkspaces refuses two boxes whose workspaces are the same folder or
// one inside the other: each box snapshots and rewinds its own workspace,
// so a shared one would let one box's rewind undo another agent's work.
func (c *Config) checkWorkspaces() error {
	home, _ := os.UserHomeDir()
	ws := func(n string) string { return filepath.Clean(paths.ExpandHome(c.Box[n].Workspace, home)) }
	for i, a := range c.names {
		for _, b := range c.names[i+1:] {
			wa, wb := ws(a), ws(b)
			if paths.Within(wa, wb) || paths.Within(wb, wa) {
				return fmt.Errorf("boxes %s and %s have overlapping workspaces (%s and %s); give each box its own folder", a, b, wa, wb)
			}
		}
	}
	return nil
}

// Names lists the boxes, sorted.
func (c *Config) Names() []string { return append([]string(nil), c.names...) }

// Get returns the box with this name, if the config has it.
func (c *Config) Get(name string) (*Box, bool) {
	b, ok := c.Box[name]
	return b, ok
}

// Default is the box a command acts on when none is named: the only one.
// With several boxes, the command must be told which.
func (c *Config) Default() (string, error) {
	if len(c.names) == 1 {
		return c.names[0], nil
	}
	return "", fmt.Errorf("ezbx.toml has %d boxes (%s); say which with --box NAME", len(c.names), strings.Join(c.names, ", "))
}

// LogOn reports whether the gateway keeps a request log.
func (c *Config) LogOn() bool { return c.Gateway.Log == nil || *c.Gateway.Log }

// CPUsFlag formats the CPU limit for docker, or "" for none.
func (b *Box) CPUsFlag() string {
	if b.CPUs == 0 {
		return ""
	}
	return strconv.FormatFloat(b.CPUs, 'f', -1, 64)
}

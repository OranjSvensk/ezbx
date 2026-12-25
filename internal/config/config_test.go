// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const good = `
version = 1

[box.main]
workspace = '~/ezbx/workspace'
memory    = "8G"
cpus      = 2.5
network   = "allow"
allow     = ["registry.npmjs.org", "*.example.com"]
harnesses = ["pi"]

[engine]
api     = "lmstudio"
url     = "http://127.0.0.1:18080"
key_env = "ENGINE_API_KEY"
host    = "localhost:18080"

[models."big-model"]
reasoning  = true
max_tokens = 8192

[gateway]
log = false
`

func TestParseGood(t *testing.T) {
	c, err := Parse(good)
	if err != nil {
		t.Fatal(err)
	}
	name, b := only(c)
	if name != "main" || b.Workspace != "~/ezbx/workspace" || b.Memory != "8g" || b.CPUsFlag() != "2.5" || b.PIDs != DefaultPIDs {
		t.Errorf("box: %s %+v", name, b)
	}
	if b.Network != "allow" || len(b.Allow) != 2 || b.Harnesses[0] != "pi" {
		t.Errorf("box: %+v", b)
	}
	if want := (Engine{API: "lmstudio", URL: "http://127.0.0.1:18080", KeyEnv: "ENGINE_API_KEY", Host: "localhost:18080"}); c.Engine != want {
		t.Errorf("engine: %+v", c.Engine)
	}
	m := c.Models["big-model"]
	if m.Reasoning == nil || !*m.Reasoning || m.MaxTokens != 8192 {
		t.Errorf("model: %+v", m)
	}
	if c.LogOn() {
		t.Error("log should be off")
	}
}

func TestMaxModelRequests(t *testing.T) {
	base := "version = 1\n[box.main]\nworkspace = '/w'\nharnesses = [\"pi\"]\n[gateway]\n"
	for _, c := range []struct {
		value string
		want  int
		ok    bool
	}{{"", 0, true}, {"max_model_requests = 0\n", 0, true}, {"max_model_requests = 1\n", 1, true}, {"max_model_requests = 64\n", 64, true},
		{"max_model_requests = 65\n", 0, false}, {"max_model_requests = -1\n", 0, false}} {
		cfg, err := Parse(base + c.value)
		if (err == nil) != c.ok {
			t.Errorf("%q: %v", c.value, err)
			continue
		}
		if err == nil && cfg.Gateway.MaxModelRequests != c.want {
			t.Errorf("%q: got %d", c.value, cfg.Gateway.MaxModelRequests)
		}
		if err != nil && !strings.Contains(err.Error(), "gateway.max_model_requests") {
			t.Errorf("%q: the error doesn't name the setting: %v", c.value, err)
		}
	}
}

func TestDefaults(t *testing.T) {
	c, err := Parse("version = 1\n[box.main]\nworkspace = '/w'\nharnesses = [\"pi\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	_, b := only(c)
	if b.Memory != "" || b.PIDs != DefaultPIDs || b.Network != "off" || b.CPUsFlag() != "" {
		t.Errorf("defaults: %+v", b)
	}
	if c.Engine != (Engine{API: "auto"}) || !c.LogOn() {
		t.Errorf("engine %+v, log %v", c.Engine, c.LogOn())
	}
	if b.Tools != nil {
		t.Errorf("no tools key means not set: %#v", b.Tools)
	}
	c, err = Parse("version = 1\n[box.main]\nworkspace = '/w'\nharnesses = [\"pi\"]\ntools = ['pack:coding', 'ffmpeg']\n")
	if _, b = only(c); err != nil || strings.Join(b.Tools, ",") != "pack:coding,ffmpeg" {
		t.Errorf("tools: %v %v", b.Tools, err)
	}
}

// The shipped example must stay loadable. (ezbx up still refuses its
// read-only folder until mounting with masks is built.)
func TestExampleFile(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "ezbx.toml.example"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(string(data))
	if err != nil {
		t.Fatalf("example: %v", err)
	}
	if _, b := only(c); len(b.ReadOnly) != 0 {
		t.Fatalf("the example's read-only folder must stay commented out: %+v", b.ReadOnly)
	}
	// The commented read-only folder is valid once its lines are uncommented.
	text := string(data)
	for _, k := range []string{"[[box.main.readonly]]", "path   =", "name   =", "mask   =", "unmask ="} {
		text = strings.Replace(text, "# "+k, k, 1)
	}
	c, err = Parse(text)
	if err != nil {
		t.Fatalf("example with its read-only folder: %v", err)
	}
	if _, b := only(c); len(b.ReadOnly) != 1 || b.ReadOnly[0].Name != "projects" || len(b.ReadOnly[0].Mask) != 2 || b.ReadOnly[0].Unmask[0] != ".npmrc" {
		t.Fatalf("example's read-only folder: %+v", b.ReadOnly)
	}
}

func TestReadOnlyEntries(t *testing.T) {
	base := "version = 1\n[box.main]\nworkspace = '/w'\nharnesses = [\"pi\"]\n"
	c, err := Parse(base + "[[box.main.readonly]]\npath = '~/a'\nname = 'docs'\nmask = ['private/']\nunmask = ['.npmrc']\n[[box.main.readonly]]\npath = '/b'\n")
	if err != nil {
		t.Fatal(err)
	}
	_, b := only(c)
	if len(b.ReadOnly) != 2 || b.ReadOnly[0].Name != "docs" || b.ReadOnly[0].Mask[0] != "private/" || b.ReadOnly[0].Unmask[0] != ".npmrc" || b.ReadOnly[1].Path != "/b" {
		t.Fatalf("%+v", b.ReadOnly)
	}
}

func TestRefused(t *testing.T) {
	base := "version = 1\n[box.main]\nworkspace = '/w'\nharnesses = [\"pi\"]\n"
	cases := map[string]struct{ text, want string }{
		"typo at top":       {"verison = 2\n" + base, "unknown setting: verison"},
		"typo in box":       {strings.Replace(base, "workspace", "netwrok = 'on'\nworkspace", 1), "unknown setting: box.main.netwrok"},
		"typo in engine":    {base + "[engine]\nurll = 'http://x'\n", "unknown setting: engine.urll"},
		"typo in model":     {base + "[models.m]\nreasonin = true\n", "unknown setting: models.m.reasonin"},
		"typo in gateway":   {base + "[gateway]\nlogs = true\n", "unknown setting: gateway.logs"},
		"wrong version":     {strings.Replace(base, "version = 1", "version = 2", 1), "version must be 1"},
		"no box":            {"version = 1\n", "no box"},
		"same workspace":    {base + "[box.other]\nworkspace = '/w'\nharnesses = ['pi']\n", "overlapping workspaces"},
		"nested workspace":  {base + "[box.other]\nworkspace = '/w/sub'\nharnesses = ['pi']\n", "overlapping workspaces"},
		"holds a workspace": {base + "[box.other]\nworkspace = '/'\nharnesses = ['pi']\n", "overlapping workspaces"},
		"bad box name":      {strings.Replace(base, "box.main", "box.Main", 1), "box name"},
		"no workspace":      {strings.Replace(base, "workspace = '/w'", "", 1), "workspace is required"},
		"bad memory":        {strings.Replace(base, "workspace", "memory = 'lots'\nworkspace", 1), "memory"},
		"bad network":       {strings.Replace(base, "workspace", "network = 'open'\nworkspace", 1), "network"},
		"bad allow host":    {strings.Replace(base, "workspace", "allow = ['192.0.2.1:80']\nworkspace", 1), "allow"},
		"allow address":     {strings.Replace(base, "workspace", "allow = ['192.0.2.1']\nworkspace", 1), "allow"},
		"no harness":        {strings.Replace(base, `harnesses = ["pi"]`, "harnesses = []", 1), "harnesses is empty"},
		"readonly no path":  {base + "[[box.main.readonly]]\nmask = ['x']\n", "readonly[0].path is required"},
		"readonly name":     {base + "[[box.main.readonly]]\npath = '/p'\nname = 'My Docs'\n", "readonly[0].name"},
		"readonly twice":    {base + "[[box.main.readonly]]\npath = '/p'\nname = 'd'\n[[box.main.readonly]]\npath = '/q'\nname = 'd'\n", "readonly[1].name \"d\" is used twice"},
		"readonly mask":     {base + "[[box.main.readonly]]\npath = '/p'\nmask = ['../up']\n", "readonly[0].mask"},
		"readonly unmask":   {base + "[[box.main.readonly]]\npath = '/p'\nunmask = ['.ENV']\n", "isn't one of the default masks"},
		"readonly typo":     {base + "[[box.main.readonly]]\npath = '/p'\nmasks = ['x']\n", "unknown setting"},
		"key not env name":  {base + "[engine]\nurl = 'http://x'\nkey_env = 'sk-abc def'\n", "NAME of an environment variable"},
		"key without url":   {base + "[engine]\nkey_env = 'K'\n", "key_env needs url too"},
		"url without http":  {base + "[engine]\nurl = '127.0.0.1:18080'\n", "must start with http"},
		"unknown in engine": {base + "[engine]\ndemo = 'http://x'\n", "unknown setting: engine.demo"},
		// ezbx 0.2 named an engine; such a config is explained, not just refused.
		"old engine.use":   {base + "[engine]\nuse = 'auto'\n", "the [engine] section changed"},
		"old engine table": {base + "[engine.demo]\nurl = 'http://x'\n", "the [engine] section changed"},
		"few pids":         {strings.Replace(base, "workspace", "pids = 10\nworkspace", 1), "pids"},
		"bad toml":         {base + "memory = \n", "line"},
		"negative context": {base + "[models.m]\ncontext = -1\n", "negative"},
		"bad tool":         {strings.Replace(base, "workspace", "tools = ['FFmpeg']\nworkspace", 1), "tools \"FFmpeg\""},
		"bad pack prefix":  {strings.Replace(base, "workspace", "tools = ['packs:coding']\nworkspace", 1), "tools \"packs:coding\""},
		"tool with path":   {strings.Replace(base, "workspace", "tools = ['../x']\nworkspace", 1), "tools \"../x\""},
		"skip a path":      {base + "[box.main.snapshots]\nskip = ['a/node_modules']\n", "not a path"},
		"skip backslash":   {base + "[box.main.snapshots]\nskip = ['a\\\\b']\n", "not a path"},
		"skip dot-dot":     {base + "[box.main.snapshots]\nskip = ['..']\n", "not a path"},
		"skip bad pattern": {base + "[box.main.snapshots]\nskip = ['[x']\n", "syntax error"},
		"bad max_file":     {base + "[box.main.snapshots]\nmax_file = 'huge'\n", "max_file"},
		"negative keep":    {base + "[box.main.snapshots]\nkeep = -1\n", "keep can't be negative"},
		"snapshot typo":    {base + "[box.main.snapshots]\nkeeep = 3\n", "unknown setting: box.main.snapshots.keeep"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(tc.text)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error containing %q", err, tc.want)
			}
		})
	}
}

func TestHostName(t *testing.T) {
	good := []string{"github.com", "registry.npmjs.org", "*.example.com", "a-b.example.co.uk", "1password.com", "x.y2k"}
	bad := []string{"", "com", "*.com", "*", "10.0.0.1", "192.0.2.1", "1.2.3", "example.com:443", "Example.com", "-x.com", "x-.com", "http://x.com", "x..com", "*.*.com", "::1", "[::1]"}
	for _, h := range good {
		if !HostName(h) {
			t.Errorf("%q should be accepted", h)
		}
	}
	for _, h := range bad {
		if HostName(h) {
			t.Errorf("%q should be refused", h)
		}
	}
}

func TestSeveralBoxes(t *testing.T) {
	c, err := Parse("version = 1\n[box.main]\nworkspace = '/w1'\nharnesses = ['pi']\n[box.agent-ada]\nworkspace = '/w2'\nnetwork = 'allow'\nharnesses = ['opencode']\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.Names(), ","); got != "agent-ada,main" {
		t.Fatalf("names: %s", got)
	}
	if b, ok := c.Get("agent-ada"); !ok || b.Network != "allow" || b.Harnesses[0] != "opencode" {
		t.Fatalf("agent-ada: %+v %v", b, ok)
	}
	if _, ok := c.Get("other"); ok {
		t.Fatal("found a box that isn't there")
	}
	if _, err := c.Default(); err == nil || !strings.Contains(err.Error(), "--box NAME") || !strings.Contains(err.Error(), "agent-ada, main") {
		t.Fatalf("default with two boxes: %v", err)
	}
	one, _ := Parse("version = 1\n[box.solo]\nworkspace = '/w'\nharnesses = ['pi']\n")
	if n, err := one.Default(); err != nil || n != "solo" {
		t.Fatalf("default with one box: %q %v", n, err)
	}
	// Workspaces that only share a prefix are separate folders.
	if _, err := Parse("version = 1\n[box.a]\nworkspace = '/w'\nharnesses = ['pi']\n[box.b]\nworkspace = '/w2'\nharnesses = ['pi']\n"); err != nil {
		t.Fatalf("/w and /w2: %v", err)
	}
}

// only is the one box of a config made for a test.
func only(c *Config) (string, *Box) {
	n, err := c.Default()
	if err != nil {
		panic(err)
	}
	return n, c.Box[n]
}

func TestNetworkModes(t *testing.T) {
	for _, m := range []string{"airgap", "off", "allow", "on"} {
		c, err := Parse("version = 1\n[box.main]\nworkspace = '/w'\nnetwork = '" + m + "'\nharnesses = ['pi']\n")
		if err != nil {
			t.Errorf("%s: %v", m, err)
			continue
		}
		if _, b := only(c); b.Network != m || !NetworkMode(m) {
			t.Errorf("%s read back as %q", m, b.Network)
		}
	}
	for _, m := range []string{"", "Airgap", "none", "local-model-only"} {
		if NetworkMode(m) {
			t.Errorf("%q is not a mode", m)
		}
	}
}

func TestDefaultModel(t *testing.T) {
	base := "version = 1\n[box.main]\nworkspace = '/w'\nharnesses = ['pi']\n[engine]\nurl = 'http://127.0.0.1:18080'\n"
	if _, err := Parse(base + "default_model = '" + strings.Repeat("m", 200) + "'\n"); err != nil {
		t.Errorf("200 characters: %v", err)
	}
	c, err := Parse(base + "default_model = 'org/big-model'\n")
	if err != nil || c.Engine.DefaultModel != "org/big-model" {
		t.Fatalf("%+v %v", c, err)
	}
	for _, bad := range []string{"'default'", "\"a\tb\"", "'" + strings.Repeat("m", 201) + "'", "'modèle'"} {
		if _, err := Parse(base + "default_model = " + bad + "\n"); err == nil || !strings.Contains(err.Error(), "engine.default_model") {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

// Every refusal of a config is an InvalidError (config_invalid in the
// runtime contract), whatever the reason.
func TestRefusalsAreInvalidErrors(t *testing.T) {
	for name, text := range map[string]string{
		"syntax":  "version = \n",
		"unknown": "version = 1\nverison = 2\n",
		"engine":  "version = 1\n[engine.use]\nx = 1\n",
		"check":   "version = 1\n[box.BAD]\nworkspace = '/w'\n",
	} {
		_, err := Parse(text)
		var ie *InvalidError
		if !errors.As(err, &ie) {
			t.Errorf("%s: %T %v", name, err, err)
		}
	}
	_, err := Load(filepath.Join(t.TempDir(), "missing.toml"))
	var ie *InvalidError
	if !errors.As(err, &ie) || !strings.Contains(err.Error(), "no config file") {
		t.Errorf("missing file: %T %v", err, err)
	}
}

// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package harness

import (
	"encoding/json"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/OranjSvensk/ezbx/v2/harnesses"
	"github.com/OranjSvensk/ezbx/v2/internal/detect"
	"github.com/OranjSvensk/ezbx/v2/internal/format"
)

func TestEmbeddedManifestsLoad(t *testing.T) {
	list, err := LoadFS(harnesses.FS)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range list {
		ids = append(ids, m.ID)
	}
	if got := strings.Join(ids, ","); got != "agy,claude,codex,hermes,omp,openclaw,opencode,pi" {
		t.Fatalf("got manifests %s", got)
	}
}

func TestClaudePrivacyDefaults(t *testing.T) {
	list, err := LoadFS(harnesses.FS)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range list {
		if m.ID != "claude" {
			continue
		}
		account, err := m.WithAccount()
		if err != nil {
			t.Fatal(err)
		}
		for mode, env := range map[string]map[string]string{"local": m.Env, "account": account.Env} {
			for _, key := range []string{"DISABLE_TELEMETRY", "DISABLE_ERROR_REPORTING", "DISABLE_AUTOUPDATER",
				"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "CLAUDE_CODE_DISABLE_OFFICIAL_MARKETPLACE_AUTOINSTALL"} {
				if env[key] != "1" {
					t.Errorf("Claude %s: missing %s", mode, key)
				}
			}
		}
		return
	}
	t.Fatal("missing Claude manifest")
}

func TestRenderAllEmbeddedHarnesses(t *testing.T) {
	list, err := LoadFS(harnesses.FS)
	if err != nil {
		t.Fatal(err)
	}
	vals := Values{
		GatewayBaseURL: "http://gateway:8000/v1",
		GatewayKey:     "ezbx-placeholder",
		Models:         Models(sampleModels(), Defaults{Reasoning: true}, nil),
		Default:        "small-model",
	}
	for _, m := range list {
		if m.Account != nil && m.Account.Required {
			continue // no local model to configure
		}
		files, err := Render(m, vals)
		if err != nil {
			t.Fatalf("%s: %v", m.ID, err)
		}
		if len(files) == 0 {
			t.Fatalf("%s rendered no config files", m.ID)
		}
		for i, f := range files {
			text := string(f.Data)
			if strings.Contains(text, "${") {
				t.Errorf("%s (%s): unfilled placeholder in:\n%s", m.ID, f.Path, text)
			}
			switch m.Config[i].Format {
			case "", "json":
				var parsed map[string]any
				if err := json.Unmarshal(f.Data, &parsed); err != nil {
					t.Errorf("%s (%s): invalid JSON: %v\n%s", m.ID, f.Path, err, text)
				}
			case "toml":
				if _, err := format.ParseTOML(f.Data); err != nil {
					t.Errorf("%s (%s): invalid TOML: %v\n%s", m.ID, f.Path, err, text)
				}
			case "yaml":
				if !strings.Contains(text, ": ") || !strings.Contains(text, "small-model") {
					t.Errorf("%s (%s): unexpected YAML:\n%s", m.ID, f.Path, text)
				}
			}
		}
	}

	// Spot-check Claude Code's gateway.url placeholder (no /v1 suffix) and Codex's TOML fields.
	claude, _ := Find(list, "claude")
	cfiles, err := Render(claude, vals)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfiles[0].Data), `"ANTHROPIC_BASE_URL": "http://gateway:8000"`) {
		t.Errorf("claude settings.json should use gateway.url without /v1:\n%s", cfiles[0].Data)
	}
	codex, _ := Find(list, "codex")
	xfiles, err := Render(codex, vals)
	if err != nil {
		t.Fatal(err)
	}
	var xcfg struct {
		Model          string `toml:"model"`
		ModelProvider  string `toml:"model_provider"`
		ModelProviders map[string]struct {
			BaseURL string `toml:"base_url"`
			WireAPI string `toml:"wire_api"`
			EnvKey  string `toml:"env_key"`
		} `toml:"model_providers"`
	}
	if _, err := format.DecodeTOML(xfiles[0].Data, &xcfg); err != nil {
		t.Fatal(err)
	}
	if xcfg.Model != "small-model" || xcfg.ModelProvider != "ezbx" || xcfg.ModelProviders["ezbx"].BaseURL != "http://gateway:8000/v1" || xcfg.ModelProviders["ezbx"].WireAPI != "responses" {
		t.Errorf("codex config.toml: %+v", xcfg)
	}
}

func TestRenderOpenCodeConfig(t *testing.T) {
	list, err := LoadFS(harnesses.FS)
	if err != nil {
		t.Fatal(err)
	}
	oc, _ := Find(list, "opencode")
	files, err := Render(oc, Values{
		GatewayBaseURL: "http://gateway:8000/v1",
		GatewayKey:     "ezbx-placeholder",
		Models:         Models(sampleModels(), Defaults{}, nil),
		Default:        "small-model",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Path != ".config/opencode/opencode.json" || files[0].Mode != 0o600 {
		t.Fatalf("files: %+v", files)
	}
	var cfg struct {
		Model     string
		Update    string
		Providers map[string]struct {
			Package  string
			Settings struct {
				BaseURL string `json:"baseURL"`
				APIKey  string `json:"apiKey"`
			}
			Models map[string]struct {
				Name         string
				Capabilities struct {
					Tools bool
					Input []string
				}
				Limit struct{ Context, Output int }
			}
		}
	}
	if err := json.Unmarshal(files[0].Data, &cfg); err != nil {
		t.Fatalf("%v\n%s", err, files[0].Data)
	}
	p := cfg.Providers["ezbx"]
	if cfg.Model != "ezbx/small-model" || cfg.Update != "disable" || p.Package != "@opencode/ai/providers/openai-compatible" ||
		p.Settings.BaseURL != "http://gateway:8000/v1" || p.Settings.APIKey != "ezbx-placeholder" || len(p.Models) != 2 {
		t.Fatalf("config: %s", files[0].Data)
	}
	if m := p.Models["big-model"]; m.Name != "big-model" || !m.Capabilities.Tools || strings.Join(m.Capabilities.Input, ",") != "text,image" || m.Limit.Context != 262144 || m.Limit.Output != 8192 {
		t.Errorf("big-model: %+v", m)
	}
	if strings.Contains(string(files[0].Data), "${") {
		t.Error("a placeholder was left unfilled")
	}
}

const goodManifest = `{
  "schema": 1, "id": "demo", "name": "Demo", "kind": "coding",
  "install": {"type": "npm", "package": "demo", "version": "1.2.3", "script": "install.sh", "lockfile": "package-lock.json"},
  "binary": "demo", "runtime": "node", "architectures": ["amd64"], "env": {"DEMO_QUIET": "1"},
  "config": [{"path": "~/.demo/config.json", "mode": "0600", "content": {"url": "${gateway.baseUrl}"}}],
  "launch": {"command": ["demo"], "cwd": "/workspace"},
  "autonomy": {"flag": null, "note": ""},
  "network": {"domains": [], "optional": {}},
  "secrets": [],
  "verified": {"version": "1.2.3", "status": "unverified", "observedOn": "", "reverify": false, "notes": ""}
}`

func loadOne(body string) error {
	_, err := LoadFS(fstest.MapFS{"demo/manifest.json": {Data: []byte(body)}})
	return err
}

func TestManifestValidation(t *testing.T) {
	if err := loadOne(goodManifest); err != nil {
		t.Fatalf("a good manifest must load: %v", err)
	}
	bad := map[string][2]string{
		"version range":         {`"version": "1.2.3"`, `"version": "^1.2.3"`},
		"version latest":        {`"version": "1.2.3"`, `"version": "latest"`},
		"npm without lockfile":  {`, "lockfile": "package-lock.json"`, ``},
		"pip without lockfile":  {`"type": "npm", "package": "demo", "version": "1.2.3", "script": "install.sh", "lockfile": "package-lock.json"`, `"type": "pip", "package": "demo", "version": "1.2.3", "script": "install.sh"`},
		"bad config format":     {`"mode": "0600"`, `"mode": "0600", "format": "xml"`},
		"unknown field":         {`"binary": "demo"`, `"binary": "demo", "binaray": "x"`},
		"secret-looking env":    {`"DEMO_QUIET": "1"`, `"DEMO_API_KEY": "1"`},
		"placeholder in env":    {`"DEMO_QUIET": "1"`, `"DEMO_URL": "${gateway.baseUrl}"`},
		"config outside home":   {`"~/.demo/config.json"`, `"/etc/demo.json"`},
		"config climbs out":     {`"~/.demo/config.json"`, `"~/../root/x.json"`},
		"config with backslash": {`"~/.demo/config.json"`, `"~/.demo\\x.json"`},
		"executable mode":       {`"mode": "0600"`, `"mode": "0700"`},
		"world-writable mode":   {`"mode": "0600"`, `"mode": "0602"`},
		"short mode":            {`"mode": "0600"`, `"mode": "600"`},
		"bad kind":              {`"kind": "coding"`, `"kind": "toy"`},
		"bad status":            {`"status": "unverified"`, `"status": "works"`},
		"id not folder":         {`"id": "demo"`, `"id": "other"`},
		"bad tool id":           {`"kind": "coding"`, `"kind": "coding", "tools": ["Rip Grep"]`},
		"proxy env":             {`"DEMO_QUIET": "1"`, `"HTTPS_PROXY": "http://elsewhere"`},
		"no-proxy env":          {`"DEMO_QUIET": "1"`, `"NO_PROXY": "*"`},
		"path env":              {`"DEMO_QUIET": "1"`, `"PATH": "/tmp"`},
		"binary with a space":   {`"binary": "demo"`, `"binary": "demo x"`},
		"binary with a slash":   {`"binary": "demo"`, `"binary": "../demo"`},
		"binary with a quote":   {`"binary": "demo"`, `"binary": "demo'"`},
		"no binary":             {`"binary": "demo"`, `"binary": ""`},
		"no architectures":      {`"architectures": ["amd64"]`, `"architectures": []`},
		"architectures missing": {`"architectures": ["amd64"], `, ``},
		"unknown architecture":  {`"architectures": ["amd64"]`, `"architectures": ["x86_64"]`},
		"architecture twice":    {`"architectures": ["amd64"]`, `"architectures": ["amd64", "amd64"]`},
	}
	for name, sub := range bad {
		body := strings.Replace(goodManifest, sub[0], sub[1], 1)
		if body == goodManifest {
			t.Fatalf("%s: substitution did nothing", name)
		}
		if err := loadOne(body); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestAccountManifest(t *testing.T) {
	load := func(account string) ([]Manifest, error) {
		raw, err := harnesses.FS.ReadFile("claude/manifest.json")
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		m["account"] = json.RawMessage(account)
		out, _ := json.Marshal(m)
		return LoadFS(fstest.MapFS{"claude/manifest.json": {Data: out}})
	}
	for _, bad := range []string{
		`{"env": {}, "domains": []}`,
		`{"env": {"HTTPS_PROXY": "http://example.com"}, "domains": ["example.com"]}`,
		`{"env": {"SOME_TOKEN": "x"}, "domains": ["example.com"]}`,
		`{"env": {}, "domains": ["example.com"], "config": [{"path": "/etc/x", "mode": "0600", "content": {}}]}`,
		`{"env": {}, "domains": ["example.com"], "config": [{"path": "~/x", "mode": "0600", "content": {"m": "${models.default.id}"}}]}`,
	} {
		if _, err := load(bad); err == nil {
			t.Errorf("accepted account %s", bad)
		}
	}
	list, err := load(`{"env": {"A": "1"}, "domains": ["example.com"]}`)
	if err != nil {
		t.Fatal(err)
	}
	m, err := list[0].WithAccount()
	if err != nil || len(m.Env) != 1 || m.Env["A"] != "1" || len(m.Config) != 0 || strings.Join(m.Network.Domains, ",") != "example.com" {
		t.Errorf("account version is %+v, %v", m, err)
	}
	if len(list[0].Config) == 0 || len(list[0].Network.Domains) != 0 {
		t.Error("WithAccount changed the original manifest")
	}
}

func TestArchitectures(t *testing.T) {
	both := strings.Replace(goodManifest, `"architectures": ["amd64"]`, `"architectures": ["amd64", "arm64"]`, 1)
	list, err := LoadFS(fstest.MapFS{"demo/manifest.json": {Data: []byte(both)}})
	if err != nil {
		t.Fatal(err)
	}
	m := list[0]
	if !m.Supports("amd64") || !m.Supports("arm64") || m.Supports("arm") || m.Supports("") {
		t.Errorf("supports: %v", m.Architectures)
	}
	one := Manifest{ID: "one", Architectures: []string{"amd64"}}
	if got := strings.Join(Unsupported([]Manifest{m, one}, "arm64"), ","); got != "one" {
		t.Errorf("unsupported on arm64: %q", got)
	}
	if got := Unsupported([]Manifest{m, one}, "amd64"); len(got) != 0 {
		t.Errorf("unsupported on amd64: %v", got)
	}
}

func sampleModels() []detect.Model {
	loaded := true
	return []detect.Model{
		{ID: "big-model", ContextWindow: 262144, Input: []string{"text", "image"}, Loaded: &loaded},
		{ID: "small-model"},
	}
}

func TestModelsFillsDefaultsAndOverrides(t *testing.T) {
	yes := true
	got := Models(sampleModels(), Defaults{MaxTokens: 4096}, map[string]Override{
		"small-model": {Name: "Small", ContextWindow: 2048, Reasoning: &yes},
	})
	big, small := got[0], got[1]
	if big.ContextWindow != 262144 || big.MaxTokens != 4096 || big.Reasoning || strings.Join(big.Input, ",") != "text,image" || big.Name != "big-model" {
		t.Errorf("big: %+v", big)
	}
	// The override's 2048 context is smaller than the default 4096 reply, so
	// the reply limit comes down to fit.
	if small.Name != "Small" || small.ContextWindow != 2048 || small.MaxTokens != 2048 || !small.Reasoning || strings.Join(small.Input, ",") != "text" {
		t.Errorf("small: %+v", small)
	}
	if def := Models([]detect.Model{{ID: "x"}}, Defaults{}, nil)[0]; def.ContextWindow != 32768 || def.MaxTokens != 8192 {
		t.Errorf("built-in defaults: %+v", def)
	}
}

func TestRenderPiConfig(t *testing.T) {
	list, err := LoadFS(harnesses.FS)
	if err != nil {
		t.Fatal(err)
	}
	pi, _ := Find(list, "pi")
	files, err := Render(pi, Values{
		GatewayBaseURL: "http://gateway:8000/v1",
		GatewayKey:     "ezbx-placeholder",
		Models:         Models(sampleModels(), Defaults{Reasoning: true}, nil),
		Default:        "big-model",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].Path != ".pi/agent/models.json" || files[1].Path != ".pi/agent/settings.json" || files[0].Mode != 0o600 {
		t.Fatalf("files: %+v", files)
	}

	var models struct {
		Providers map[string]struct {
			BaseURL string `json:"baseUrl"`
			APIKey  string `json:"apiKey"`
			Models  []struct {
				ID            string   `json:"id"`
				ContextWindow int      `json:"contextWindow"`
				MaxTokens     int      `json:"maxTokens"`
				Reasoning     bool     `json:"reasoning"`
				Input         []string `json:"input"`
				Cost          map[string]int
			} `json:"models"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(files[0].Data, &models); err != nil {
		t.Fatalf("models.json is not valid JSON: %v\n%s", err, files[0].Data)
	}
	p := models.Providers["ezbx"]
	if p.BaseURL != "http://gateway:8000/v1" || p.APIKey != "ezbx-placeholder" || len(p.Models) != 2 {
		t.Fatalf("provider: %+v", p)
	}
	// Placeholders that are a whole value keep their type.
	if m := p.Models[0]; m.ID != "big-model" || m.ContextWindow != 262144 || m.MaxTokens != 8192 || !m.Reasoning || strings.Join(m.Input, ",") != "text,image" || m.Cost["input"] != 0 {
		t.Errorf("first model: %+v", m)
	}
	if strings.Contains(string(files[0].Data), "${") || strings.Contains(string(files[1].Data), "${") {
		t.Error("a placeholder was left unfilled")
	}

	var settings map[string]any
	if err := json.Unmarshal(files[1].Data, &settings); err != nil {
		t.Fatal(err)
	}
	if settings["defaultModel"] != "big-model" || settings["defaultProvider"] != "ezbx" {
		t.Errorf("settings: %v", settings)
	}
}

func render(t *testing.T, content string) ([]File, error) {
	t.Helper()
	m := Manifest{Name: "Demo", Config: []ConfigFile{{Path: "~/.demo/c.json", Mode: "0600", Content: json.RawMessage(content)}}}
	return Render(m, Values{GatewayBaseURL: "http://gateway:8000/v1", GatewayKey: "k", Models: Models(sampleModels(), Defaults{}, nil)})
}

func TestRenderTemplateRules(t *testing.T) {
	files, err := render(t, `{"a": "${gateway.baseUrl}/chat", "n": 5, "list": {"$each": "models", "as": "${id}:${contextWindow}"}, "def": "${models.default.id}"}`)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(files[0].Data, &got)
	if got["a"] != "http://gateway:8000/v1/chat" || got["n"] != float64(5) || got["def"] != "big-model" {
		t.Errorf("rendered: %v", got)
	}
	if l, _ := got["list"].([]any); len(l) != 2 || l[0] != "big-model:262144" || l[1] != "small-model:32768" {
		t.Errorf("$each with text: %v", got["list"])
	}

	bad := map[string]string{
		"unknown placeholder":       `{"a": "${gateway.password}"}`,
		"model fact outside $each":  `{"a": "${id}"}`,
		"list inside a string":      `{"list": {"$each": "models", "as": "x ${input}"}}`,
		"unknown $ key":             `{"$if": true}`,
		"$each over something else": `{"x": {"$each": "secrets", "as": "${id}"}}`,
		"$each with extra keys":     `{"x": {"$each": "models", "as": "${id}", "sort": true}}`,
		"nested $each":              `{"x": {"$each": "models", "as": {"y": {"$each": "models", "as": "${id}"}}}}`,
		"placeholder in a key":      `{"${id}": 1}`,
		"unfinished placeholder":    `{"a": "${gateway.baseUrl"}`,
	}
	for name, content := range bad {
		if _, err := render(t, content); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestRenderKeyedEach(t *testing.T) {
	files, err := render(t, `{"models": {"$each": "models", "key": "m-${id}", "as": {"name": "${name}", "limit": {"context": "${contextWindow}"}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Models map[string]struct {
			Name  string
			Limit struct{ Context int }
		}
	}
	if err := json.Unmarshal(files[0].Data, &got); err != nil {
		t.Fatalf("%v\n%s", err, files[0].Data)
	}
	if len(got.Models) != 2 || got.Models["m-big-model"].Name != "big-model" || got.Models["m-big-model"].Limit.Context != 262144 || got.Models["m-small-model"].Limit.Context != 32768 {
		t.Errorf("keyed $each: %s", files[0].Data)
	}

	// Two models with the same name would give the same key.
	twin := Manifest{Name: "Demo", Config: []ConfigFile{{Path: "~/.demo/c.json", Mode: "0600", Content: json.RawMessage(`{"m": {"$each": "models", "key": "${name}", "as": 1}}`)}}}
	models := Models(sampleModels(), Defaults{}, map[string]Override{"small-model": {Name: "big-model"}})
	if _, err := Render(twin, Values{Models: models}); err == nil || !strings.Contains(err.Error(), "for two models") {
		t.Errorf("duplicate keys: %v", err)
	}

	bad := map[string]string{
		"key that is a number": `{"m": {"$each": "models", "key": "${contextWindow}", "as": 1}}`,
		"key that is a list":   `{"m": {"$each": "models", "key": "${input}", "as": 1}}`,
		"key that isn't text":  `{"m": {"$each": "models", "key": 5, "as": 1}}`,
		"empty key":            `{"m": {"$each": "models", "key": "", "as": 1}}`,
		"unknown key fact":     `{"m": {"$each": "models", "key": "${colour}", "as": 1}}`,
		"key with extra keys":  `{"m": {"$each": "models", "key": "${id}", "as": 1, "sort": true}}`,
	}
	want := map[string]string{
		"key that is a number": "must give text",
		"key that is a list":   "must give text",
		"key that isn't text":  "must be text",
		"empty key":            "must be text",
		"unknown key fact":     "unknown placeholder",
		"key with extra keys":  `optionally "key"`,
	}
	for name, content := range bad {
		if _, err := render(t, content); err == nil || !strings.Contains(err.Error(), want[name]) {
			t.Errorf("%s: got %v, want an error with %q", name, err, want[name])
		}
	}
}

func TestRenderNeedsModels(t *testing.T) {
	m := Manifest{Name: "Demo", Config: []ConfigFile{{Path: "~/.demo/c.json", Mode: "0600", Content: json.RawMessage(`{}`)}}}
	if _, err := Render(m, Values{}); err == nil {
		t.Error("rendering with no models should fail with a clear message")
	}
	if _, err := Render(m, Values{Models: []Model{{ID: "a"}}, Default: "b"}); err == nil {
		t.Error("a default model the engine doesn't report should be refused")
	}
	for _, format := range []string{"toml", "yaml"} {
		listTop := Manifest{Name: "Demo", Config: []ConfigFile{{Path: "~/.demo/c", Mode: "0600", Format: format, Content: json.RawMessage(`["not-an-object"]`)}}}
		if _, err := Render(listTop, Values{Models: []Model{{ID: "a"}}}); err == nil || !strings.Contains(err.Error(), "must be an object at the top") {
			t.Errorf("%s top-level list: %v", format, err)
		}
	}
}

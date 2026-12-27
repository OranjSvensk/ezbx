// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package adapter

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/OranjSvensk/ezbx/v2/providers"
)

// The adapters that ship inside ezbx must all load and pass validation.
func TestEmbeddedAdaptersLoad(t *testing.T) {
	adapters, err := LoadFS(providers.FS)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, a := range adapters {
		ids = append(ids, a.ID)
		if want := a.ID == "anthropic"; a.IsAnthropicAuth() != want {
			t.Errorf("%s: IsAnthropicAuth() = %v, want %v", a.ID, a.IsAnthropicAuth(), want)
		}
	}
	if got := strings.Join(ids, ","); got != "anthropic,lmstudio,openai" {
		t.Fatalf("unexpected adapters: %s", got)
	}
}

const good = `{
  "schema": 1, "id": "demo", "name": "Demo",
  "detect": {"hintPorts": [1], "probes": [{"path": "/v1/models", "expect": {"hasFields": ["data[].id"]}}]},
  "openai": {"basePath": "/v1", "modelsPath": "/v1/models", "chatPath": "/v1/chat/completions"},
  "models": {"id": "data[].id", "contextWindow": null, "input": null, "loaded": null},
  "auth": {"mode": "none", "keyEnv": null, "note": ""},
  "capabilities": [], "verified": {"status": "docs-only", "on": null, "notes": ""}
}`

func load(t *testing.T, folder, body string) error {
	t.Helper()
	_, err := LoadFS(fstest.MapFS{folder + "/adapter.json": {Data: []byte(body)}})
	return err
}

func TestValidation(t *testing.T) {
	if err := load(t, "demo", good); err != nil {
		t.Fatalf("a good adapter must load: %v", err)
	}

	bad := map[string]string{
		"id does not match folder": strings.Replace(good, `"id": "demo"`, `"id": "other"`, 1),
		"unknown field (typo)":     strings.Replace(good, `"schema": 1,`, `"schema": 1, "hintports": [1],`, 1),
		"old status command":       strings.Replace(good, `"probes":`, `"cli": null, "probes":`, 1),
		"old control commands":     strings.Replace(good, `"capabilities": [],`, `"capabilities": [], "control": {},`, 1),
		"wrong schema":             strings.Replace(good, `"schema": 1`, `"schema": 2`, 1),
		"probe path without slash": strings.Replace(good, `"path": "/v1/models"`, `"path": "v1/models"`, 1),
		"no required probe":        strings.Replace(good, `"expect"`, `"optional": true, "expect"`, 1),
		"missing models.id":        strings.Replace(good, `"id": "data[].id"`, `"id": ""`, 1),
		"models.id not in a list":  strings.Replace(good, `"id": "data[].id"`, `"id": "id"`, 1),
		"loaded form unreadable":   strings.Replace(good, `"loaded": null`, `"loaded": "/api/ps models[].name extra"`, 1),
		"loaded field elsewhere":   strings.Replace(good, `"loaded": null`, `"loaded": "other[].state == loaded"`, 1),
		"loaded without value":     strings.Replace(good, `"loaded": null`, `"loaded": "data[].state == "`, 1),
		"loaded plain word":        strings.Replace(good, `"loaded": null`, `"loaded": "yes"`, 1),
		"context outside the list": strings.Replace(good, `"contextWindow": null`, `"contextWindow": "meta.n_ctx"`, 1),
		"probe expects nothing":    strings.Replace(good, `"expect": {"hasFields": ["data[].id"]}`, `"expect": {}`, 1),
		"hasLists with brackets":   strings.Replace(good, `"expect": {"hasFields": ["data[].id"]}`, `"expect": {"hasLists": ["data[]"]}`, 1),
		"list not a route":         strings.Replace(good, `"id": "data[].id"`, `"list": "api/v1/models", "id": "data[].id"`, 1),
		"list with a query":        strings.Replace(good, `"id": "data[].id"`, `"list": "/api/models?all=1", "id": "data[].id"`, 1),
		"skip without ==":          strings.Replace(good, `"loaded": null`, `"loaded": null, "skip": "data[].type"`, 1),
		"skip outside the list":    strings.Replace(good, `"loaded": null`, `"loaded": null, "skip": "other[].type == embedding"`, 1),
		"skip without a field":     strings.Replace(good, `"loaded": null`, `"loaded": null, "skip": "data[]. == embedding"`, 1),
		"skip without a value":     strings.Replace(good, `"loaded": null`, `"loaded": null, "skip": "data[].type == "`, 1),
		"unknown auth mode":        strings.Replace(good, `"mode": "none"`, `"mode": "magic"`, 1),
	}
	for name, body := range bad {
		if err := load(t, "demo", body); err == nil {
			t.Errorf("%s: expected an error, got none", name)
		}
	}
	if err := load(t, "demo", strings.Replace(good, `"mode": "none"`, `"mode": "optional-anthropic"`, 1)); err != nil {
		t.Errorf("optional-anthropic auth mode must load: %v", err)
	}
}

func TestLoadedForms(t *testing.T) {
	for _, form := range []string{`"data[].status.value == loaded"`, `"/api/ps models[].name"`} {
		if err := load(t, "demo", strings.Replace(good, `"loaded": null`, `"loaded": `+form, 1)); err != nil {
			t.Errorf("loaded %s should be accepted: %v", form, err)
		}
	}
	if err := load(t, "demo", strings.Replace(good, `"expect": {"hasFields": ["data[].id"]}`, `"expect": {"hasLists": ["data"]}`, 1)); err != nil {
		t.Errorf("hasLists should be accepted: %v", err)
	}
}

// An engine's own model list and a skip rule load, and the list is read
// instead of the OpenAI one.
func TestListAndSkip(t *testing.T) {
	body := strings.Replace(good, `"id": "data[].id", "contextWindow": null, "input": null, "loaded": null`,
		`"list": "/api/v1/models", "id": "models[].key", "contextWindow": "models[].max_context_length", "input": null, "loaded": null, "skip": "models[].type == embedding"`, 1)
	adapters, err := LoadFS(fstest.MapFS{"demo/adapter.json": {Data: []byte(body)}})
	if err != nil {
		t.Fatal(err)
	}
	if got := adapters[0].ListPath(); got != "/api/v1/models" {
		t.Errorf("ListPath = %s", got)
	}
	plain, err := LoadFS(fstest.MapFS{"demo/adapter.json": {Data: []byte(good)}})
	if err != nil {
		t.Fatal(err)
	}
	if got := plain[0].ListPath(); got != "/v1/models" {
		t.Errorf("without a list, ListPath = %s, want the OpenAI model list", got)
	}
}

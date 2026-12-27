// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/OranjSvensk/ezbx/v2/internal/harness"
)

type registryStub func(*http.Request) (*http.Response, error)

func (f registryStub) Do(r *http.Request) (*http.Response, error) { return f(r) }

func registryReply(body string, code int) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}
}

func TestRegistryVersionStableNumeric(t *testing.T) {
	for _, test := range []struct {
		a, b string
		want int
		ok   bool
	}{
		{"2026.12.01", "2026.9.30", 1, true},
		{"2026.12.1.0", "2026.12.01", 0, true},
		{"0.19.0", "1.0", -1, true},
		{"1.0.0-rc.1", "0.19.0", 0, false},
		{"1.0.0.post1", "0.19.0", 0, false},
		{"1.18446744073709551616", "0.19.0", 0, false},
	} {
		if got, ok := compareRegistryVersions(test.a, test.b); got != test.want || ok != test.ok {
			t.Errorf("compare(%q,%q) = %d, %v", test.a, test.b, got, ok)
		}
	}
}

func TestHarnessUpdateRegistryExactNamesAndReport(t *testing.T) {
	// The refresh workflow runs these tests after staging new pins. Compare
	// against fixture versions generated from the catalog under test.
	known, err := verifiedHarnesses()
	if err != nil {
		t.Fatal(err)
	}
	codex, codexOK := harness.Find(known, "codex")
	hermes, hermesOK := harness.Find(known, "hermes")
	if !codexOK || !hermesOK {
		t.Fatal("expected Codex and Hermes in the verified catalog")
	}
	parts := strings.SplitN(codex.Install.Version, ".", 3)
	if len(parts) != 3 {
		t.Fatal("expected a three-part Codex pin")
	}
	patch, err := strconv.ParseUint(parts[2], 10, 64)
	if err != nil || patch == ^uint64(0) {
		t.Fatal("expected an incrementable Codex patch version")
	}
	latestCodex := fmt.Sprintf("%s.%s.%d", parts[0], parts[1], patch+1)

	client := registryStub(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.Scheme != "https" {
			t.Errorf("unexpected registry request: %v", r)
		}
		switch r.URL.String() {
		case "https://registry.npmjs.org/-/package/@openai%2Fcodex/dist-tags":
			return registryReply(fmt.Sprintf(`{"next":"999.0.0","latest":%q}`, latestCodex), 200), nil
		case "https://api.github.com/repos/NousResearch/hermes-agent/releases/latest":
			return registryReply(fmt.Sprintf(`{"tag_name":%q}`, hermes.Install.Tag), 200), nil
		default:
			t.Errorf("unexpected registry url: %s", r.URL)
			return registryReply("{}", 404), nil
		}
	})
	var out, stderr bytes.Buffer
	if code := runHarnessUpdates([]string{"hermes", "--json", "codex", "hermes"}, &out, &stderr, client); code != 0 {
		t.Fatalf("updates exited %d: %s", code, stderr.String())
	}
	var rows []harnessUpdate
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID != "codex" || rows[0].Status != "update_available" ||
		rows[0].Pinned != codex.Install.Version || rows[0].Latest != latestCodex ||
		rows[1].ID != "hermes" || rows[1].Status != "up_to_date" || rows[1].Latest != hermes.Install.Version ||
		!strings.Contains(rows[1].Detail, "GitHub") {
		t.Fatalf("unexpected rows: %+v", rows)
	}
}

func TestHarnessUpdateDoesNotSuggestPrereleaseDowngradeOrYanked(t *testing.T) {
	for _, test := range []struct {
		method, body, status string
	}{
		{"npm", `{"latest":"2.0.0-alpha.1","next":"2.0.0"}`, "unavailable"},
		{"npm", `{"latest":"0.18.0"}`, "pinned_ahead"},
		{"npm", strings.Repeat("x", registryLimit+1), "unavailable"},
		{"pip", `{"info":{"name":"sample","version":"2.0.0"},"urls":[{"yanked":true}]}`, "unavailable"},
		{"pip", `{"info":{"name":"other","version":"2.0.0"},"urls":[{"yanked":false}]}`, "unavailable"},
	} {
		client := registryStub(func(*http.Request) (*http.Response, error) { return registryReply(test.body, 200), nil })
		m := harness.Manifest{ID: "sample", Install: harness.Install{Type: test.method, Package: "sample", Version: "0.19.0"}}
		r := checkHarnessUpdate(context.Background(), client, m)
		if r.Status != test.status {
			t.Fatalf("expected %s, got %+v", test.status, r)
		}
	}
}

func TestHarnessUpdatesRejectsUnknownBeforeNetwork(t *testing.T) {
	var out, stderr bytes.Buffer
	client := registryStub(func(*http.Request) (*http.Response, error) {
		t.Error("invalid command sent a registry request")
		return registryReply("{}", 200), nil
	})
	if code := runHarnessUpdates([]string{"hermes", "unknown"}, &out, &stderr, client); code != 2 {
		t.Fatalf("unknown harness exited %d (stderr %s)", code, stderr.String())
	}
}

func TestHarnessUpdatesEmitsJSONOnRegistryFailure(t *testing.T) {
	var out, stderr bytes.Buffer
	client := registryStub(func(*http.Request) (*http.Response, error) { return registryReply("", 503), nil })
	if code := runHarnessUpdates([]string{"--json", "hermes"}, &out, &stderr, client); code != 1 {
		t.Fatalf("registry failure exited %d", code)
	}
	var rows []harnessUpdate
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil || len(rows) != 1 || rows[0].Status != "unavailable" {
		t.Fatalf("registry failure output %s (%v)", out.String(), err)
	}
}

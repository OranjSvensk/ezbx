// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OranjSvensk/ezbx/v2/internal/box"
	"github.com/OranjSvensk/ezbx/v2/internal/harness"
)

func TestCleanupBinding(t *testing.T) {
	a := removalID("demo", []string{"volume a", "image b"})
	if a != removalID("demo", []string{"image b", "volume a"}) || a == removalID("other", []string{"volume a", "image b"}) || a == removalID("demo", []string{"volume a"}) {
		t.Fatal("wrong plan binding")
	}
}

func TestDestroyScope(t *testing.T) {
	if got := destroyScope(false, false, false, true, false); got != "home-only" {
		t.Fatalf("home-only: %s", got)
	}
	if got := destroyScope(false, false, false, false, true); got != "builds-only" {
		t.Fatalf("builds-only: %s", got)
	}
	if got := destroyScope(true, false, true, false, false); got != "remove-config-keep-images" {
		t.Fatalf("remove-config-keep-images: %s", got)
	}
	if got := destroyScope(false, true, false, false, false); got != "full-with-images" {
		t.Fatalf("full-with-images: %s", got)
	}
	if got := destroyScope(false, false, true, false, false); got != "full-keep-images" {
		t.Fatalf("full-keep-images: %s", got)
	}
}

func TestCleanupFlags(t *testing.T) {
	for _, s := range []string{"--containers-only --images", "--containers-only --remove-config", "--plan --yes", "--home-only --remove-config", "--home-only --builds-only", "--builds-only --images", "--keep-images --images", "--plan-id stale"} {
		var b bytes.Buffer
		if runDestroy(strings.Fields(s), &b, &b) == 0 || !strings.Contains(b.String(), "incompatible") {
			t.Errorf("%s: %s", s, b.String())
		}
	}
}

func TestOfflineInventory(t *testing.T) {
	var out, err bytes.Buffer
	if runHarnessUpdates([]string{"claude", "codex", "agy", "--offline", "--json"}, &out, &err, nil) != 0 || strings.Count(out.String(), "bundled") != 3 {
		t.Fatal(out.String(), err.String())
	}
}

func TestAgyGoogleManifestUpdate(t *testing.T) {
	client := registryStub(func(r *http.Request) (*http.Response, error) {
		if !strings.Contains(r.URL.String(), "antigravity-cli-auto-updater") {
			t.Fatalf("unexpected url: %s", r.URL)
		}
		return registryReply(`{"version":"1.9.0"}`, 200), nil
	})
	m := harness.Manifest{ID: "agy", Install: harness.Install{Type: "binary", Package: "antigravity-cli", Version: "1.6.4"}}
	row := checkHarnessUpdate(context.Background(), client, m)
	if row.Registry != "google" || row.Latest != "1.9.0" || row.Status != "update_available" {
		t.Fatalf("unexpected agy update row: %+v", row)
	}
}

func TestExistsForBoxChecksOwnershipLabels(t *testing.T) {
	docker := func(_ context.Context, _ []byte, args ...string) ([]byte, error) {
		if args[0] == "volume" && args[1] == "ls" {
			return []byte("ezbx-good-home|true|good\nezbx-other-home|true|someone-else\nezbx-unmanaged-home|false|good\n"), nil
		}
		return []byte(""), nil
	}
	r := &box.Runner{Docker: docker}
	ok, err := r.ExistsForBox(context.Background(), "volume", "ezbx-good-home", "good")
	if err != nil || !ok {
		t.Fatalf("expected owned volume to match: ok=%v err=%v", ok, err)
	}
	if _, err := r.ExistsForBox(context.Background(), "volume", "ezbx-other-home", "good"); err == nil || !strings.Contains(err.Error(), "belongs to box") {
		t.Fatalf("expected wrong-box volume refusal, got %v", err)
	}
	if _, err := r.ExistsForBox(context.Background(), "volume", "ezbx-unmanaged-home", "good"); err == nil || !strings.Contains(err.Error(), "didn't create") {
		t.Fatalf("expected unmanaged volume refusal, got %v", err)
	}
	ok, err = r.ExistsForBox(context.Background(), "volume", "ezbx-missing-home", "good")
	if err != nil || ok {
		t.Fatalf("expected missing volume (false, nil), got %v %v", ok, err)
	}
}

func TestHarnessUpdateJSONUsage(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := runHarness([]string{"update", "--json"}, &out, &errBuf)
	if code != 2 {
		t.Fatalf("expected exit 2, got %d: %s %s", code, out.String(), errBuf.String())
	}
	var env envelope
	if err := json.Unmarshal(out.Bytes(), &env); err != nil || env.OK || env.Error == nil || env.Error.Code != "invalid_args" {
		t.Fatalf("unexpected envelope: %s (%v)", out.String(), err)
	}
}

func TestDownRefusesDifferentBox(t *testing.T) {
	r := &box.Runner{Docker: func(_ context.Context, _ []byte, args ...string) ([]byte, error) {
		if args[0] == "version" {
			return []byte("29.9.3"), nil
		}
		if args[1] == "rm" {
			t.Fatal("removed foreign resource")
		}
		return []byte("ezbx-t-box|true|other"), nil
	}}
	if err := r.Down(context.Background(), "t", t.TempDir()); err == nil {
		t.Fatal("wrong owner accepted")
	}
}

func TestStateBindingDetectsChangedBackups(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "backup")
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	binding := func() string {
		t.Helper()
		got, err := stateBinding(dir)
		if err != nil || got == "" {
			t.Fatalf("state binding: %q, %v", got, err)
		}
		return got
	}
	write(file, "old")
	old := binding()
	write(file, "new")
	current := binding()
	if old == current {
		t.Fatal("same-size change reused the old cleanup plan")
	}
	write(box.KeyFileIn(dir), "transient")
	if current != binding() {
		t.Fatal("runtime teardown would invalidate the durable state check")
	}
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	if current == binding() {
		t.Fatal("missed a new empty directory")
	}
	if _, err := stateBinding(file); err == nil {
		t.Fatal("accepted a file as the box state directory")
	}
}

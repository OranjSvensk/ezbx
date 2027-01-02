// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OranjSvensk/ezbx/v2/internal/config"
	"github.com/OranjSvensk/ezbx/v2/internal/paths"
	"github.com/OranjSvensk/ezbx/v2/internal/pins"
)

const testAgySHA512 = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func setupTwoBoxHome(t *testing.T) (home string, dirs paths.Dirs, cfg *config.Config) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("EZBX_HOME", home)
	t.Setenv("EZBX_CONFIG", "")
	cfgFile := filepath.Join(home, "ezbx.toml")
	content := "version = 1\n[box.a]\nworkspace = '/a'\nharnesses = ['agy']\naccount = ['agy']\nnetwork = 'allow'\n[box.b]\nworkspace = '/b'\nharnesses = ['agy']\naccount = ['agy']\nnetwork = 'allow'\n"
	if err := os.WriteFile(cfgFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	var err error
	dirs, err = paths.Default()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	return home, dirs, cfg
}

func TestHarnessUpdateLatestAndBundledFlags(t *testing.T) {
	_, dirs, cfg := setupTwoBoxHome(t)
	boxA, _ := cfg.Get("a")
	_, bundledSpec, err := imageSpecsForBoxState(boxA, dirs.Box("a"))
	if err != nil {
		t.Fatal(err)
	}

	// Mutually exclusive flags must fail with exit 2.
	var out, errBuf bytes.Buffer
	if code := runHarness([]string{"update", "--box", "a", "--latest", "--bundled"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 for --latest --bundled, got %d (%s)", code, errBuf.String())
	}

	oldResolver := newPinResolver
	oldBuild := buildForHarnessUpdate
	t.Cleanup(func() {
		newPinResolver = oldResolver
		buildForHarnessUpdate = oldBuild
	})

	newPinResolver = func() *pins.Resolver {
		return &pins.Resolver{
			Client: registryStub(func(*http.Request) (*http.Response, error) {
				return registryReply(`{"version":"99.0.0","url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/99.0.0-1/linux-x64/cli_linux_x64.tar.gz","sha512":"`+testAgySHA512+`"}`, 200), nil
			}),
		}
	}
	buildForHarnessUpdate = func(_ []string, stdout, _ io.Writer) int { return 0 }

	out.Reset()
	errBuf.Reset()
	if code := runHarness([]string{"update", "--box", "a", "--latest", "--json"}, &out, &errBuf); code != 0 {
		t.Fatalf("--latest failed (%d): %s", code, errBuf.String())
	}
	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Prepared   bool              `json:"prepared"`
			Mode       string            `json:"mode"`
			Pins       map[string]string `json:"pins"`
			PinSources map[string]string `json:"pinSources"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("bad JSON %q: %v", out.String(), err)
	}
	if !env.OK || !env.Data.Prepared || env.Data.Mode != "latest" ||
		env.Data.Pins["agy"] != "99.0.0" || env.Data.PinSources["agy"] != pins.SourceLocalLatest {
		t.Fatalf("unexpected envelope: %+v", env)
	}

	// Expected box image hash changes for box a, while box b keeps bundled hash.
	_, updatedSpec, err := imageSpecsForBoxState(boxA, dirs.Box("a"))
	if err != nil {
		t.Fatal(err)
	}
	if updatedSpec.Inputs == bundledSpec.Inputs {
		t.Fatal("expected updated box a image hash to differ from bundled")
	}
	want, why := expectedImages(target{cfg: cfg, dirs: dirs, name: "a"})
	if why != "" || want["box"].Inputs != updatedSpec.Inputs {
		t.Fatalf("expectedImages mismatch: %+v why=%q", want, why)
	}
	ownA, othersA := imageOwnersWithDirs(cfg, dirs, "a")
	if !ownA[updatedSpec.Tag()] || othersA[updatedSpec.Tag()] != "" {
		t.Fatalf("expected box a updated image to be owned only by box a: own=%v others=%v", ownA, othersA)
	}
	if othersA[bundledSpec.Tag()] != "b" || ownA[bundledSpec.Tag()] {
		t.Fatalf("expected bundled box image tag to belong only to box b while box a is overridden: own=%v others=%v", ownA, othersA)
	}

	// Rollback: if a subsequent --latest build fails, previous 99.0.0 pin stays intact.
	newPinResolver = func() *pins.Resolver {
		return &pins.Resolver{
			Client: registryStub(func(*http.Request) (*http.Response, error) {
				return registryReply(`{"version":"100.0.0","url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/100.0.0-1/linux-x64/cli_linux_x64.tar.gz","sha512":"`+testAgySHA512+`"}`, 200), nil
			}),
		}
	}
	buildForHarnessUpdate = func(_ []string, _, _ io.Writer) int { return 1 }
	out.Reset()
	errBuf.Reset()
	if code := runHarness([]string{"update", "--box", "a", "--latest", "--json"}, &out, &errBuf); code == 0 {
		t.Fatal("expected failed build to return non-zero")
	}
	afterFail, err := pins.Load(dirs.Box("a"))
	if err != nil || afterFail.Harnesses["agy"].Version != "99.0.0" {
		t.Fatalf("expected rollback to 99.0.0, got %+v err=%v", afterFail, err)
	}

	// --bundled clears overrides and restores bundled box image hash.
	buildForHarnessUpdate = func(_ []string, _, _ io.Writer) int { return 0 }
	out.Reset()
	errBuf.Reset()
	if code := runHarness([]string{"update", "--box", "a", "--bundled", "--json"}, &out, &errBuf); code != 0 {
		t.Fatalf("--bundled failed (%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), `"mode":"bundled"`) {
		t.Fatalf("expected mode bundled in JSON: %s", out.String())
	}
	_, revertedSpec, err := imageSpecsForBoxState(boxA, dirs.Box("a"))
	if err != nil || revertedSpec.Inputs != bundledSpec.Inputs {
		t.Fatalf("expected --bundled to restore bundled image hash (err=%v)", err)
	}
}

func TestHarnessUpdateFeedFlag(t *testing.T) {
	_, dirs, cfg := setupTwoBoxHome(t)
	boxA, _ := cfg.Get("a")
	_, bundledSpec, err := imageSpecsForBoxState(boxA, dirs.Box("a"))
	if err != nil {
		t.Fatal(err)
	}

	// Mutually exclusive flag combinations fail with exit 2.
	for _, args := range [][]string{
		{"update", "--box", "a", "--feed", "--latest"},
		{"update", "--box", "a", "--feed", "--bundled"},
	} {
		var out, errBuf bytes.Buffer
		if code := runHarness(args, &out, &errBuf); code != 2 {
			t.Fatalf("%v: expected exit 2, got %d (%s)", args, code, errBuf.String())
		}
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	rel := []byte(`{"version":"99.0.0","url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/99.0.0-1/linux-x64/cli_linux_x64.tar.gz","sha512":"` + testAgySHA512 + `"}` + "\n")
	sum := sha256.Sum256(rel)
	rawBundle, err := json.Marshal(pins.FeedBundle{
		Schema:      pins.FeedSchema,
		PublishedAt: "2027-01-05T12:00:00Z",
		Harnesses: map[string]pins.FeedEntry{
			"agy": {
				Version: "99.0.0",
				Files:   map[string]string{"release.json": base64.StdEncoding.EncodeToString(rel)},
				SHA256:  map[string]string{"release.json": hex.EncodeToString(sum[:])},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sigText := pins.SignFeedBytes(priv, rawBundle)

	oldFetcher := newFeedFetcher
	oldBuild := buildForHarnessUpdate
	t.Cleanup(func() {
		newFeedFetcher = oldFetcher
		buildForHarnessUpdate = oldBuild
	})
	newFeedFetcher = func(cacheDir string) *pins.FeedFetcher {
		return &pins.FeedFetcher{
			FeedURL:   "https://github.com/OranjSvensk/ezbx/releases/download/harness-pins/harness-pins.json",
			PublicKey: pubB64,
			CacheDir:  cacheDir,
			Client: registryStub(func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.String(), ".sig") {
					return registryReply(sigText, 200), nil
				}
				return registryReply(string(rawBundle), 200), nil
			}),
		}
	}
	buildForHarnessUpdate = func(_ []string, _, _ io.Writer) int { return 0 }

	var out, errBuf bytes.Buffer
	if code := runHarness([]string{"update", "--box", "a", "--feed", "--json"}, &out, &errBuf); code != 0 {
		t.Fatalf("--feed failed (%d): %s", code, errBuf.String())
	}
	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Mode            string            `json:"mode"`
			FeedPublishedAt string            `json:"feedPublishedAt"`
			Pins            map[string]string `json:"pins"`
			PinSources      map[string]string `json:"pinSources"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("bad JSON %q: %v", out.String(), err)
	}
	if !env.OK || env.Data.Mode != "feed" || env.Data.FeedPublishedAt != "2027-01-05T12:00:00Z" ||
		env.Data.Pins["agy"] != "99.0.0" || env.Data.PinSources["agy"] != pins.SourceVerifiedFeed {
		t.Fatalf("unexpected --feed envelope: %+v", env)
	}
	_, fedSpec, err := imageSpecsForBoxState(boxA, dirs.Box("a"))
	if err != nil || fedSpec.Inputs == bundledSpec.Inputs {
		t.Fatalf("expected --feed to change box a image hash (err=%v)", err)
	}

	// Build failure rolls back to previous state.
	rawNewer, _ := json.Marshal(pins.FeedBundle{
		Schema:      pins.FeedSchema,
		PublishedAt: "2027-01-06T12:00:00Z",
		Harnesses: map[string]pins.FeedEntry{
			"agy": {
				Version: "100.0.0",
				Files:   map[string]string{"release.json": base64.StdEncoding.EncodeToString([]byte(`{"version":"100.0.0","url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/100.0.0-1/linux-x64/cli_linux_x64.tar.gz","sha512":"` + testAgySHA512 + `"}` + "\n"))},
				SHA256: map[string]string{"release.json": func() string {
					s := sha256.Sum256([]byte(`{"version":"100.0.0","url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/100.0.0-1/linux-x64/cli_linux_x64.tar.gz","sha512":"` + testAgySHA512 + `"}` + "\n"))
					return hex.EncodeToString(s[:])
				}()},
			},
		},
	})
	sigNewer := pins.SignFeedBytes(priv, rawNewer)
	newFeedFetcher = func(cacheDir string) *pins.FeedFetcher {
		return &pins.FeedFetcher{
			FeedURL:   "https://github.com/OranjSvensk/ezbx/releases/download/harness-pins/harness-pins.json",
			PublicKey: pubB64,
			CacheDir:  cacheDir,
			Client: registryStub(func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.String(), ".sig") {
					return registryReply(sigNewer, 200), nil
				}
				return registryReply(string(rawNewer), 200), nil
			}),
		}
	}
	buildForHarnessUpdate = func(_ []string, _, _ io.Writer) int { return 1 }
	out.Reset()
	errBuf.Reset()
	if code := runHarness([]string{"update", "--box", "a", "--feed", "--json"}, &out, &errBuf); code == 0 {
		t.Fatal("expected failed --feed build to return non-zero")
	}
	afterFail, err := pins.Load(dirs.Box("a"))
	if err != nil || afterFail.Harnesses["agy"].Version != "99.0.0" {
		t.Fatalf("expected rollback to 99.0.0, got %+v err=%v", afterFail, err)
	}
}

func TestMandatorySecurityBlocksUpAndBundledDowngrade(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("EZBX_HOME", home)
	t.Setenv("EZBX_CONFIG", "")
	cfgFile := filepath.Join(home, "ezbx.toml")
	content := "version = 1\n[box.a]\nworkspace = '" + filepath.ToSlash(ws) + "'\nharnesses = ['agy']\naccount = ['agy']\nnetwork = 'allow'\n"
	if err := os.WriteFile(cfgFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	dirs, err := paths.Default()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgFile)
	if err != nil {
		t.Fatal(err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(pins.FeedPubKeyEnv, base64.StdEncoding.EncodeToString(pub))

	rel := []byte(`{"version":"99.0.0","url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/99.0.0-1/linux-x64/cli_linux_x64.tar.gz","sha512":"` + testAgySHA512 + `"}` + "\n")
	sum := sha256.Sum256(rel)
	rawBundle, err := json.Marshal(pins.FeedBundle{
		Schema:      pins.FeedSchema,
		PublishedAt: "2027-01-05T12:00:00Z",
		Harnesses: map[string]pins.FeedEntry{
			"agy": {
				Version: "99.0.0",
				Files:   map[string]string{"release.json": base64.StdEncoding.EncodeToString(rel)},
				SHA256:  map[string]string{"release.json": hex.EncodeToString(sum[:])},
				Security: &pins.SecurityAdvisory{
					Mandatory:  true,
					MinVersion: "99.0.0",
					Severity:   "critical",
					AdvisoryID: "CVE-2027-0001",
					Summary:    "Critical fix",
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sigText := pins.SignFeedBytes(priv, rawBundle)
	cacheDir := filepath.Join(dirs.Config, "pins")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "feed.json"), rawBundle, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "feed.json.sig"), []byte(sigText), 0o600); err != nil {
		t.Fatal(err)
	}

	// makePlan (used by ezbx up) blocks starting the vulnerable box.
	var out, errBuf bytes.Buffer
	if _, err := makePlan(context.Background(), cfg, "a", dirs, &out); err == nil || !strings.Contains(err.Error(), "mandatory security") || !strings.Contains(err.Error(), "CVE-2027-0001") {
		t.Fatalf("expected makePlan to block vulnerable box, got %v", err)
	}

	// --bundled refuses to downgrade below the mandatory security floor.
	out.Reset()
	errBuf.Reset()
	if code := runHarness([]string{"update", "--box", "a", "--bundled", "--json"}, &out, &errBuf); code == 0 || !strings.Contains(out.String(), "CVE-2027-0001") {
		t.Fatalf("expected --bundled to be blocked by mandatory security floor: code=%d out=%s err=%s", code, out.String(), errBuf.String())
	}

	// Once box a has version 99.0.0 pinned, makePlan passes the security check.
	if err := pins.Save(dirs.Box("a"), pins.State{
		Schema:    pins.Schema,
		Harnesses: map[string]pins.Entry{"agy": {Version: "99.0.0", Source: pins.SourceVerifiedFeed, Files: []string{"release.json"}}},
	}, map[string][]byte{"agy/release.json": rel}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if _, err := makePlan(context.Background(), cfg, "a", dirs, &out); err != nil {
		t.Fatalf("expected makePlan to pass after mandatory security update, got %v", err)
	}
}

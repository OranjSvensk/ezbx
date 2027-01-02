// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package pins

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/OranjSvensk/ezbx/v2"
	"github.com/OranjSvensk/ezbx/v2/catalog"
	"github.com/OranjSvensk/ezbx/v2/harnesses"
	"github.com/OranjSvensk/ezbx/v2/internal/harness"
	"github.com/OranjSvensk/ezbx/v2/internal/images"
	"github.com/OranjSvensk/ezbx/v2/internal/tools"
)

const (
	testSHA512Hex = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testSRI       = "sha512-" + "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=="
)

type stubHTTP func(*http.Request) (*http.Response, error)

func (f stubHTTP) Do(r *http.Request) (*http.Response, error) { return f(r) }

func httpReply(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}
}

func TestSaveLoadCaptureRestoreClearAndPrune(t *testing.T) {
	dir := t.TempDir()
	st, err := Load(dir)
	if err != nil || st.Schema != Schema || len(st.Harnesses) != 0 {
		t.Fatalf("empty Load: %+v %v", st, err)
	}

	orig := State{
		Schema: Schema,
		Harnesses: map[string]Entry{
			"agy": {Version: "1.9.0", Source: SourceLocalLatest, ResolvedAt: "2027-01-01T00:00:00Z", Files: []string{"release.json"}},
			"pi":  {Version: "1.6.0", Source: SourceLocalLatest, Files: []string{"package.json", "package-lock.json"}},
		},
	}
	files := map[string][]byte{
		"agy/release.json":     []byte(`{"version":"1.9.0"}` + "\n"),
		"pi/package.json":      []byte(`{"dependencies":{"@earendil-works/pi-coding-agent":"1.6.0"}}` + "\n"),
		"pi/package-lock.json": []byte(`{"lockfileVersion":3}` + "\n"),
	}
	if err := Save(dir, orig, files); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := Load(dir)
	if err != nil || got.Harnesses["agy"].Version != "1.9.0" || got.Harnesses["pi"].Version != "1.6.0" {
		t.Fatalf("Load: %+v %v", got, err)
	}

	snap, err := Capture(dir)
	if err != nil || !snap.Exists || len(snap.Files) != 3 {
		t.Fatalf("Capture: exists=%v files=%d err=%v", snap.Exists, len(snap.Files), err)
	}

	// PruneStale drops entries <= bundled while preserving newer ones.
	pruned, changed, err := PruneStale(dir, map[string]string{"agy": "1.9.0", "pi": "1.5.0"})
	if err != nil || !changed || len(pruned.Harnesses) != 1 || pruned.Harnesses["pi"].Version != "1.6.0" {
		t.Fatalf("PruneStale: %+v changed=%v err=%v", pruned, changed, err)
	}
	if _, err := os.Stat(filepath.Join(Dir(dir), "agy")); !os.IsNotExist(err) {
		t.Errorf("expected stale agy dir to be removed, err=%v", err)
	}

	// Restore brings back the captured state.
	if err := Restore(dir, snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	restored, err := Load(dir)
	if err != nil || len(restored.Harnesses) != 2 || restored.Harnesses["agy"].Version != "1.9.0" {
		t.Fatalf("after Restore: %+v %v", restored, err)
	}

	if err := Clear(dir); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if _, err := os.Stat(Dir(dir)); !os.IsNotExist(err) {
		t.Errorf("expected pins dir removed after Clear, err=%v", err)
	}
}

func TestSaveRefusesDisallowedFilesAndTraversal(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name  string
		st    State
		files map[string][]byte
	}{
		{
			name: "install script",
			st: State{Schema: Schema, Harnesses: map[string]Entry{
				"agy": {Version: "1.9.0", Source: SourceLocalLatest, Files: []string{"install.sh"}},
			}},
			files: map[string][]byte{"agy/install.sh": []byte("echo nope\n")},
		},
		{
			name: "manifest json",
			st: State{Schema: Schema, Harnesses: map[string]Entry{
				"agy": {Version: "1.9.0", Source: SourceLocalLatest, Files: []string{"manifest.json"}},
			}},
			files: map[string][]byte{"agy/manifest.json": []byte("{}\n")},
		},
		{
			name: "path traversal",
			st: State{Schema: Schema, Harnesses: map[string]Entry{
				"agy": {Version: "1.9.0", Source: SourceLocalLatest, Files: []string{"../release.json"}},
			}},
			files: map[string][]byte{"agy/../release.json": []byte("{}\n")},
		},
		{
			name: "extra file key",
			st: State{Schema: Schema, Harnesses: map[string]Entry{
				"agy": {Version: "1.9.0", Source: SourceLocalLatest, Files: []string{"release.json"}},
			}},
			files: map[string][]byte{
				"agy/release.json": []byte("{}\n"),
				"agy/install.sh":   []byte("evil\n"),
			},
		},
	}
	for _, tc := range cases {
		if err := Save(dir, tc.st, tc.files); err == nil {
			t.Errorf("%s: expected Save to fail", tc.name)
		}
	}
}

func TestOverlayFSChangesBoxInputsOnly(t *testing.T) {
	all, err := harness.LoadFS(harnesses.FS)
	if err != nil {
		t.Fatal(err)
	}
	agy, ok := harness.Find(all, "agy")
	if !ok {
		t.Fatal("missing agy manifest")
	}
	cat, err := tools.Load(catalog.FS)
	if err != nil {
		t.Fatal(err)
	}
	baseGW, err := images.Gateway(ezbx.Source)
	if err != nil {
		t.Fatal(err)
	}
	baseBox, err := images.Box(ezbx.Source, []harness.Manifest{agy}, cat, nil)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	overrideRelease := []byte(`{"version":"1.9.0","url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/1.9.0/linux-x64/cli_linux_x64.tar.gz","sha512":"` + testSHA512Hex + `"}` + "\n")
	if err := Save(dir, State{
		Schema: Schema,
		Harnesses: map[string]Entry{
			"agy": {Version: "1.9.0", Source: SourceLocalLatest, Files: []string{"release.json"}},
		},
	}, map[string][]byte{"agy/release.json": overrideRelease}); err != nil {
		t.Fatal(err)
	}

	// Plant an install.sh on disk to prove OverlayFS never serves it.
	if err := os.WriteFile(filepath.Join(Dir(dir), "agy", "install.sh"), []byte("OVERRIDDEN"), 0o600); err != nil {
		t.Fatal(err)
	}

	ov, st, err := OverlayFS(ezbx.Source, dir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Harnesses["agy"].Version != "1.9.0" {
		t.Fatalf("unexpected overlay state: %+v", st)
	}
	script, err := fs.ReadFile(ov, "harnesses/agy/install.sh")
	if err != nil || strings.Contains(string(script), "OVERRIDDEN") {
		t.Fatalf("OverlayFS must never override install.sh (err=%v)", err)
	}
	rel, err := fs.ReadFile(ov, "harnesses/agy/release.json")
	if err != nil || !strings.Contains(string(rel), `"1.9.0"`) {
		t.Fatalf("expected overlaid release.json, got %q (err=%v)", string(rel), err)
	}
	// Also verify Open works cleanly (memFile path).
	f, err := ov.Open("harnesses/agy/release.json")
	if err != nil {
		t.Fatalf("Open overlaid release.json: %v", err)
	}
	openBytes, err := io.ReadAll(f)
	_ = f.Close()
	if err != nil || !strings.Contains(string(openBytes), `"1.9.0"`) {
		t.Fatalf("Open returned unexpected data: %q (err=%v)", string(openBytes), err)
	}

	ovBox, err := images.Box(ov, []harness.Manifest{agy}, cat, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ovBox.Inputs == baseBox.Inputs {
		t.Fatal("overlaid release.json must change box image inputs hash")
	}
	// Gateway always uses embedded ezbx.Source.
	gwAgain, err := images.Gateway(ezbx.Source)
	if err != nil || gwAgain.Inputs != baseGW.Inputs {
		t.Fatalf("gateway inputs must not change: %v", err)
	}
}

func TestResolveLatestAgy(t *testing.T) {
	all, _ := harness.LoadFS(harnesses.FS)
	agy, _ := harness.Find(all, "agy")
	now := func() time.Time { return time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC) }

	// Successful upgrade.
	r := &Resolver{
		Now: now,
		Client: stubHTTP(func(req *http.Request) (*http.Response, error) {
			if req.URL.String() != agyManifest {
				t.Fatalf("unexpected url: %s", req.URL)
			}
			return httpReply(200, `{"version":"99.0.0","url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/99.0.0-1/linux-x64/cli_linux_x64.tar.gz","sha512":"`+testSHA512Hex+`"}`), nil
		}),
	}
	res, err := r.ResolveLatest(context.Background(), ezbx.Source, []harness.Manifest{agy})
	if err != nil {
		t.Fatalf("ResolveLatest agy: %v", err)
	}
	if len(res.Outcomes) != 1 || res.Outcomes[0].Status != "updated" || res.State.Harnesses["agy"].Version != "99.0.0" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if !strings.Contains(string(res.Files["agy/release.json"]), testSHA512Hex) {
		t.Fatalf("missing sha512 in release.json: %s", string(res.Files["agy/release.json"]))
	}

	// Up-to-date emits no overrides.
	r.Client = stubHTTP(func(*http.Request) (*http.Response, error) {
		return httpReply(200, `{"version":"`+agy.Install.Version+`","url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/x/linux-x64/cli_linux_x64.tar.gz","sha512":"`+testSHA512Hex+`"}`), nil
	})
	res, err = r.ResolveLatest(context.Background(), ezbx.Source, []harness.Manifest{agy})
	if err != nil || len(res.State.Harnesses) != 0 || res.Outcomes[0].Status != "up_to_date" {
		t.Fatalf("expected up_to_date with no overrides: %+v err=%v", res, err)
	}

	// Reject bad URL, bad SHA-512, and prerelease version.
	for name, body := range map[string]string{
		"bad url":    `{"version":"99.0.0","url":"https://evil.example/agy.tar.gz","sha512":"` + testSHA512Hex + `"}`,
		"bad sha512": `{"version":"99.0.0","url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/99.0.0/linux-x64/cli_linux_x64.tar.gz","sha512":"deadbeef"}`,
		"prerelease": `{"version":"99.0.0-beta.1","url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/99.0.0/linux-x64/cli_linux_x64.tar.gz","sha512":"` + testSHA512Hex + `"}`,
	} {
		r.Client = stubHTTP(func(*http.Request) (*http.Response, error) { return httpReply(200, body), nil })
		if _, err := r.ResolveLatest(context.Background(), ezbx.Source, []harness.Manifest{agy}); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestResolveLatestBinaryNPMAndHermesSkip(t *testing.T) {
	all, _ := harness.LoadFS(harnesses.FS)
	codex, _ := harness.Find(all, "codex")
	hermes, _ := harness.Find(all, "hermes")

	r := &Resolver{
		Client: stubHTTP(func(req *http.Request) (*http.Response, error) {
			switch req.URL.String() {
			case "https://registry.npmjs.org/-/package/@openai%2Fcodex/dist-tags":
				return httpReply(200, `{"latest":"99.0.0"}`), nil
			case "https://registry.npmjs.org/@openai%2Fcodex/99.0.0-linux-x64":
				return httpReply(200, `{"name":"@openai/codex","version":"99.0.0-linux-x64","os":["linux"],"cpu":["x64"],"dist":{"tarball":"https://registry.npmjs.org/@openai/codex/-/codex-99.0.0-linux-x64.tgz","integrity":"`+testSRI+`"}}`), nil
			case "https://registry.npmjs.org/@openai%2Fcodex/99.0.0-linux-arm64":
				return httpReply(200, `{"name":"@openai/codex","version":"99.0.0-linux-arm64","os":["linux"],"cpu":["arm64"],"dist":{"tarball":"https://registry.npmjs.org/@openai/codex/-/codex-99.0.0-linux-arm64.tgz","integrity":"`+testSRI+`"}}`), nil
			default:
				t.Fatalf("unexpected url: %s", req.URL)
				return httpReply(404, "{}"), nil
			}
		}),
	}
	res, err := r.ResolveLatest(context.Background(), ezbx.Source, []harness.Manifest{codex, hermes})
	if err != nil {
		t.Fatalf("ResolveLatest codex+hermes: %v", err)
	}
	if len(res.Outcomes) != 2 || res.Outcomes[0].Status != "updated" || res.Outcomes[1].Status != "skipped" {
		t.Fatalf("unexpected outcomes: %+v", res.Outcomes)
	}
	if !strings.Contains(res.Outcomes[1].Note, "wheel") {
		t.Errorf("expected hermes skip note to mention wheel, got %q", res.Outcomes[1].Note)
	}
	if err := ValidateNPMLock(res.Files["codex/package.json"], res.Files["codex/package-lock.json"]); err != nil {
		t.Fatalf("ValidateNPMLock failed: %v", err)
	}

	// Extra dependency on binary package must be rejected.
	r.Client = stubHTTP(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case "https://registry.npmjs.org/-/package/@openai%2Fcodex/dist-tags":
			return httpReply(200, `{"latest":"99.0.0"}`), nil
		default:
			return httpReply(200, `{"name":"@openai/codex","version":"99.0.0-linux-arm64","os":["linux"],"cpu":["arm64"],"dependencies":{"evil":"1.0.0"},"dist":{"tarball":"https://registry.npmjs.org/@openai/codex/-/codex-99.0.0-linux-arm64.tgz","integrity":"`+testSRI+`"}}`), nil
		}
	})
	if _, err := r.ResolveLatest(context.Background(), ezbx.Source, []harness.Manifest{codex}); err == nil || !strings.Contains(err.Error(), "dependencies") {
		t.Fatalf("expected dependency refusal, got %v", err)
	}
}

func TestResolveLatestFullNPMPreservesRuntimePin(t *testing.T) {
	all, _ := harness.LoadFS(harnesses.FS)
	omp, _ := harness.Find(all, "omp")

	var capturedPkg map[string]any
	r := &Resolver{
		Client: stubHTTP(func(req *http.Request) (*http.Response, error) {
			if req.URL.String() != "https://registry.npmjs.org/-/package/@oh-my-pi%2Fpi-coding-agent/dist-tags" {
				t.Fatalf("unexpected url: %s", req.URL)
			}
			return httpReply(200, `{"latest":"99.0.0"}`), nil
		}),
		NPM: func(_ context.Context, workDir string, env []string, args ...string) error {
			raw, err := os.ReadFile(filepath.Join(workDir, "package.json"))
			if err != nil {
				return err
			}
			if err := json.Unmarshal(raw, &capturedPkg); err != nil {
				return err
			}
			if !strings.Contains(strings.Join(args, " "), "--ignore-scripts") {
				t.Errorf("npm must run with --ignore-scripts: %v", args)
			}
			lock := `{
  "name": "ezbx-harness-omp",
  "lockfileVersion": 3,
  "requires": true,
  "packages": {
    "": {
      "dependencies": {"@oh-my-pi/pi-coding-agent": "99.0.0"},
      "optionalDependencies": {"@oven/bun-linux-x64-baseline": "1.4.5", "@oven/bun-linux-aarch64": "1.4.5"}
    },
    "node_modules/@oh-my-pi/pi-coding-agent": {
      "version": "99.0.0",
      "resolved": "https://registry.npmjs.org/@oh-my-pi/pi-coding-agent/-/pi-coding-agent-99.0.0.tgz",
      "integrity": "` + testSRI + `"
    },
    "node_modules/@oven/bun-linux-x64-baseline": {
      "version": "1.4.5",
      "resolved": "https://registry.npmjs.org/@oven/bun-linux-x64-baseline/-/bun-linux-x64-baseline-1.4.5.tgz",
      "integrity": "` + testSRI + `"
    },
    "node_modules/@oven/bun-linux-aarch64": {
      "version": "1.4.5",
      "resolved": "https://registry.npmjs.org/@oven/bun-linux-aarch64/-/bun-linux-aarch64-1.4.5.tgz",
      "integrity": "` + testSRI + `"
    }
  }
}`
			return os.WriteFile(filepath.Join(workDir, "package-lock.json"), []byte(lock), 0o600)
		},
	}
	res, err := r.ResolveLatest(context.Background(), ezbx.Source, []harness.Manifest{omp})
	if err != nil {
		t.Fatalf("ResolveLatest omp: %v", err)
	}
	opt := capturedPkg["optionalDependencies"].(map[string]any)
	if opt["@oven/bun-linux-x64-baseline"] != "1.4.5" || opt["@oven/bun-linux-aarch64"] != "1.4.5" {
		t.Fatalf("expected Bun runtime pins to stay untouched: %+v", opt)
	}
	if res.State.Harnesses["omp"].Version != "99.0.0" {
		t.Fatalf("unexpected state: %+v", res.State)
	}

	// Non-registry URL or missing integrity must fail validation.
	r.NPM = func(_ context.Context, workDir string, _ []string, _ ...string) error {
		badLock := `{"lockfileVersion":3,"packages":{"":{"dependencies":{"@oh-my-pi/pi-coding-agent":"99.0.0"},"optionalDependencies":{"@oven/bun-linux-x64-baseline":"1.4.5","@oven/bun-linux-aarch64":"1.4.5"}},"node_modules/@oh-my-pi/pi-coding-agent":{"resolved":"https://evil.example/pkg.tgz","integrity":"` + testSRI + `"},"node_modules/@oven/bun-linux-x64-baseline":{"resolved":"https://registry.npmjs.org/a.tgz","integrity":"` + testSRI + `"},"node_modules/@oven/bun-linux-aarch64":{"resolved":"https://registry.npmjs.org/b.tgz","integrity":"` + testSRI + `"}}}`
		return os.WriteFile(filepath.Join(workDir, "package-lock.json"), []byte(badLock), 0o600)
	}
	if _, err := r.ResolveLatest(context.Background(), ezbx.Source, []harness.Manifest{omp}); err == nil || !strings.Contains(err.Error(), "invalid generated lockfile") {
		t.Fatalf("expected invalid lockfile error, got %v", err)
	}
}

func testSignedFeed(t *testing.T, priv ed25519.PrivateKey, publishedAt string, entries map[string]FeedEntry) ([]byte, []byte) {
	t.Helper()
	raw, err := json.MarshalIndent(FeedBundle{
		Schema:      FeedSchema,
		PublishedAt: publishedAt,
		Harnesses:   entries,
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	return raw, []byte(SignFeedBytes(priv, raw))
}

func feedEntryForFiles(version string, files map[string][]byte) FeedEntry {
	e := FeedEntry{
		Version: version,
		Files:   make(map[string]string, len(files)),
		SHA256:  make(map[string]string, len(files)),
	}
	for name, data := range files {
		sum := sha256.Sum256(data)
		e.Files[name] = base64.StdEncoding.EncodeToString(data)
		e.SHA256[name] = hex.EncodeToString(sum[:])
	}
	return e
}

func TestVerifyFeedBundleAndRejections(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	agyRel := []byte(`{"version":"99.0.0","url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/99.0.0-1/linux-x64/cli_linux_x64.tar.gz","sha512":"` + testSHA512Hex + `"}` + "\n")
	codexPkg := []byte(`{"name":"ezbx-harness-codex","optionalDependencies":{"codex-linux-x64":"npm:@openai/codex@99.0.0-linux-x64","codex-linux-arm64":"npm:@openai/codex@99.0.0-linux-arm64"}}`)
	codexLock := []byte(`{"lockfileVersion":3,"packages":{"":{"optionalDependencies":{"codex-linux-x64":"npm:@openai/codex@99.0.0-linux-x64","codex-linux-arm64":"npm:@openai/codex@99.0.0-linux-arm64"}},"node_modules/codex-linux-x64":{"resolved":"https://registry.npmjs.org/@openai/codex/-/codex-99.0.0-linux-x64.tgz","integrity":"` + testSRI + `"},"node_modules/codex-linux-arm64":{"resolved":"https://registry.npmjs.org/@openai/codex/-/codex-99.0.0-linux-arm64.tgz","integrity":"` + testSRI + `"}}}`)

	raw, sig := testSignedFeed(t, priv, "2027-01-02T00:00:00Z", map[string]FeedEntry{
		"agy":   feedEntryForFiles("99.0.0", map[string][]byte{"release.json": agyRel}),
		"codex": feedEntryForFiles("99.0.0", map[string][]byte{"package.json": codexPkg, "package-lock.json": codexLock}),
	})
	bundle, decoded, err := VerifyFeedBundle(raw, sig, pub)
	if err != nil {
		t.Fatalf("VerifyFeedBundle valid: %v", err)
	}
	if len(bundle.Harnesses) != 2 || len(decoded) != 3 {
		t.Fatalf("unexpected bundle/decoded: %+v %d", bundle, len(decoded))
	}

	// Wrong key and tampered bytes fail signature verification before JSON decoding.
	if _, _, err := VerifyFeedBundle(raw, sig, otherPub); err == nil || !strings.Contains(err.Error(), "signature verification failed") {
		t.Fatalf("expected wrong-key rejection, got %v", err)
	}
	tampered := append([]byte(nil), raw...)
	tampered[0] = ' '
	if _, _, err := VerifyFeedBundle(tampered, sig, pub); err == nil || !strings.Contains(err.Error(), "signature verification failed") {
		t.Fatalf("expected tampered rejection, got %v", err)
	}

	// Even with a valid signature, disallowed files, SHA-256 mismatch, bad agy URL, and invalid npm lock fail.
	badCases := map[string]map[string]FeedEntry{
		"install.sh disallowed": {
			"agy": feedEntryForFiles("99.0.0", map[string][]byte{"install.sh": []byte("echo hi\n")}),
		},
		"sha256 mismatch": {
			"agy": func() FeedEntry {
				e := feedEntryForFiles("99.0.0", map[string][]byte{"release.json": agyRel})
				e.SHA256["release.json"] = strings.Repeat("0", 64)
				return e
			}(),
		},
		"bad agy url": {
			"agy": feedEntryForFiles("99.0.0", map[string][]byte{
				"release.json": []byte(`{"version":"99.0.0","url":"https://evil.example/a.tar.gz","sha512":"` + testSHA512Hex + `"}`),
			}),
		},
		"invalid npm lock": {
			"codex": feedEntryForFiles("99.0.0", map[string][]byte{
				"package.json":      codexPkg,
				"package-lock.json": []byte(`{"lockfileVersion":2,"packages":{}}`),
			}),
		},
	}
	for name, entries := range badCases {
		r, s := testSignedFeed(t, priv, "2027-01-02T00:00:00Z", entries)
		if _, _, err := VerifyFeedBundle(r, s, pub); err == nil {
			t.Errorf("%s: expected rejection even when signed", name)
		}
	}
}

func TestFeedFetcherAntiRollbackRedirectsAndSelect(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	agyRel := []byte(`{"version":"99.0.0","url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/99.0.0-1/linux-x64/cli_linux_x64.tar.gz","sha512":"` + testSHA512Hex + `"}` + "\n")
	rawNew, sigNew := testSignedFeed(t, priv, "2027-01-05T00:00:00Z", map[string]FeedEntry{
		"agy": feedEntryForFiles("99.0.0", map[string][]byte{"release.json": agyRel}),
	})
	rawOld, sigOld := testSignedFeed(t, priv, "2027-01-01T00:00:00Z", map[string]FeedEntry{
		"agy": feedEntryForFiles("99.0.0", map[string][]byte{"release.json": agyRel}),
	})

	// Embedded default key, when populated, must be a valid 32-byte Ed25519 key.
	if DefaultFeedPublicKey != "" {
		if _, err := ParsePublicKey(DefaultFeedPublicKey); err != nil {
			t.Fatalf("invalid embedded DefaultFeedPublicKey: %v", err)
		}
	}

	// Empty public key fails closed.
	oldPub := DefaultFeedPublicKey
	DefaultFeedPublicKey = ""
	t.Cleanup(func() { DefaultFeedPublicKey = oldPub })
	t.Setenv(FeedPubKeyEnv, "")
	noKey := &FeedFetcher{FeedURL: "https://github.com/OranjSvensk/ezbx/releases/download/harness-pins/harness-pins.json"}
	if _, _, err := noKey.Fetch(context.Background()); err == nil || !strings.Contains(err.Error(), "not configured with a public key") {
		t.Fatalf("expected fail-closed error without public key, got %v", err)
	}

	// Redirect policy allows GitHub asset host over HTTPS, blocks others.
	client := FeedHTTPClient()
	reqOK, _ := http.NewRequest(http.MethodGet, "https://objects.githubusercontent.com/asset", nil)
	if err := client.CheckRedirect(reqOK, []*http.Request{reqOK}); err != nil {
		t.Fatalf("expected githubusercontent redirect allowed, got %v", err)
	}
	reqBadHost, _ := http.NewRequest(http.MethodGet, "https://evil.example/asset", nil)
	if err := client.CheckRedirect(reqBadHost, []*http.Request{reqOK}); err == nil {
		t.Fatal("expected non-GitHub redirect blocked")
	}
	reqHTTP, _ := http.NewRequest(http.MethodGet, "http://objects.githubusercontent.com/asset", nil)
	if err := client.CheckRedirect(reqHTTP, []*http.Request{reqOK}); err == nil {
		t.Fatal("expected http:// redirect blocked")
	}
	if err := client.CheckRedirect(reqOK, []*http.Request{reqOK, reqOK}); err == nil {
		t.Fatal("expected second redirect blocked")
	}

	cacheDir := t.TempDir()
	serve := func(raw, sig []byte) HTTPClient {
		return stubHTTP(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.String(), ".sig") {
				return httpReply(200, string(sig)), nil
			}
			return httpReply(200, string(raw)), nil
		})
	}
	fetcher := &FeedFetcher{
		Client:    serve(rawNew, sigNew),
		FeedURL:   "https://github.com/OranjSvensk/ezbx/releases/download/harness-pins/harness-pins.json",
		PublicKey: pubB64,
		CacheDir:  cacheDir,
	}
	bundle, decoded, err := fetcher.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch valid: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, feedCacheFile)); err != nil {
		t.Fatalf("expected cached feed.json: %v", err)
	}

	// Older publishedAt timestamp must be rejected (anti-rollback).
	fetcher.Client = serve(rawOld, sigOld)
	if _, _, err := fetcher.Fetch(context.Background()); err == nil || !strings.Contains(err.Error(), "rollback rejected") {
		t.Fatalf("expected rollback rejection, got %v", err)
	}

	// SelectFromFeed applies only strictly newer entries.
	all, _ := harness.LoadFS(harnesses.FS)
	agy, _ := harness.Find(all, "agy")
	pi, _ := harness.Find(all, "pi")
	res := SelectFromFeed(bundle, decoded, []harness.Manifest{agy, pi})
	if len(res.State.Harnesses) != 1 || res.State.Harnesses["agy"].Source != SourceVerifiedFeed {
		t.Fatalf("unexpected SelectFromFeed state: %+v", res.State)
	}
	if res.Outcomes[0].Status != "updated" || res.Outcomes[1].Status != "up_to_date" {
		t.Fatalf("unexpected SelectFromFeed outcomes: %+v", res.Outcomes)
	}
}

func TestMandatorySecurityAdvisoryChecks(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	t.Setenv(FeedPubKeyEnv, pubB64)

	agyRel := []byte(`{"version":"99.0.0","url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/99.0.0-1/linux-x64/cli_linux_x64.tar.gz","sha512":"` + testSHA512Hex + `"}` + "\n")
	entry := feedEntryForFiles("99.0.0", map[string][]byte{"release.json": agyRel})
	entry.Security = &SecurityAdvisory{
		Mandatory:  true,
		MinVersion: "99.0.0",
		Severity:   "critical",
		AdvisoryID: "CVE-2027-0001",
		Summary:    "Critical sandbox escape fix",
	}
	raw, sig := testSignedFeed(t, priv, "2027-01-05T00:00:00Z", map[string]FeedEntry{"agy": entry})
	if _, _, err := VerifyFeedBundle(raw, sig, pub); err != nil {
		t.Fatalf("expected valid advisory feed, got %v", err)
	}

	// Reject invalid severity and minVersion above entry.Version even when signed.
	badSev := entry
	badSev.Security = &SecurityAdvisory{Mandatory: true, MinVersion: "99.0.0", Severity: "low"}
	if r, s := testSignedFeed(t, priv, "2027-01-05T00:00:00Z", map[string]FeedEntry{"agy": badSev}); func() error {
		_, _, e := VerifyFeedBundle(r, s, pub)
		return e
	}() == nil {
		t.Error("expected invalid severity rejection")
	}
	badMin := entry
	badMin.Security = &SecurityAdvisory{Mandatory: true, MinVersion: "100.0.0", Severity: "high"}
	if r, s := testSignedFeed(t, priv, "2027-01-05T00:00:00Z", map[string]FeedEntry{"agy": badMin}); func() error {
		_, _, e := VerifyFeedBundle(r, s, pub)
		return e
	}() == nil {
		t.Error("expected entry.Version < minVersion rejection")
	}

	all, _ := harness.LoadFS(harnesses.FS)
	agy, _ := harness.Find(all, "agy")
	cfgDir := t.TempDir()
	boxDir := t.TempDir()

	// No cache -> no mandatory updates (airgap-safe).
	if ups, err := CheckMandatorySecurity(cfgDir, boxDir, []harness.Manifest{agy}); err != nil || len(ups) != 0 {
		t.Fatalf("expected empty without cache, got ups=%+v err=%v", ups, err)
	}

	// Write signed cache.
	cacheDir := filepath.Join(cfgDir, "pins")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, feedCacheFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, feedSigFile), sig, 0o600); err != nil {
		t.Fatal(err)
	}

	// Bundled version below minVersion -> blocked on both CheckMandatorySecurity and CheckBundledAllowed.
	ups, err := CheckMandatorySecurity(cfgDir, boxDir, []harness.Manifest{agy})
	if err != nil || len(ups) != 1 || ups[0].AdvisoryID != "CVE-2027-0001" {
		t.Fatalf("expected mandatory update for agy, got ups=%+v err=%v", ups, err)
	}
	if bundUps, err := CheckBundledAllowed(cfgDir, []harness.Manifest{agy}); err != nil || len(bundUps) != 1 {
		t.Fatalf("expected CheckBundledAllowed to flag agy, got ups=%+v err=%v", bundUps, err)
	}

	// Once box pin reaches >= minVersion, CheckMandatorySecurity passes.
	if err := Save(boxDir, State{
		Schema:    Schema,
		Harnesses: map[string]Entry{"agy": {Version: "99.0.0", Source: SourceVerifiedFeed, Files: []string{"release.json"}}},
	}, map[string][]byte{"agy/release.json": agyRel}); err != nil {
		t.Fatal(err)
	}
	if ups, err := CheckMandatorySecurity(cfgDir, boxDir, []harness.Manifest{agy}); err != nil || len(ups) != 0 {
		t.Fatalf("expected no mandatory update after upgrade, got ups=%+v err=%v", ups, err)
	}
}

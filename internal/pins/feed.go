// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package pins

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/OranjSvensk/ezbx/v2/internal/harness"
)

const (
	// FeedSchema is the version of harness-pins.json.
	FeedSchema = 1
	// FeedSignatureDomain separates harness pin bundle signatures from other
	// Ed25519 signatures.
	FeedSignatureDomain = "ezbx-harness-pins-v1\n"
	// FeedMaxBytes bounds the downloaded harness-pins.json payload.
	FeedMaxBytes = 8 << 20
	// FeedSigMaxBytes bounds the downloaded detached signature file.
	FeedSigMaxBytes = 4096

	// DefaultFeedURL points to the audited, signed harness pins release asset.
	DefaultFeedURL = "https://github.com/OranjSvensk/ezbx/releases/download/harness-pins/harness-pins.json"

	// FeedURLEnv optionally overrides DefaultFeedURL.
	FeedURLEnv = "EZBX_PINS_FEED_URL"
	// FeedPubKeyEnv optionally overrides DefaultFeedPublicKey.
	FeedPubKeyEnv = "EZBX_PINS_PUBKEY"

	feedCacheFile = "feed.json"
	feedSigFile   = "feed.json.sig"
	feedMetaFile  = "feed-meta.json"
)

// DefaultFeedPublicKey holds the embedded 32-byte Ed25519 public key in
// standard base64. Populate it after running `go run ./tools/pinsign keygen`.
var DefaultFeedPublicKey = "P7IXSFzMQTql3eOdXVlvxb8DBITaVb1RtvHRtQzlsvo="

var (
	allowedRedirectHosts = map[string]bool{
		"github.com":                           true,
		"objects.githubusercontent.com":        true,
		"release-assets.githubusercontent.com": true,
	}
	validSeverities = map[string]bool{
		"critical": true,
		"high":     true,
		"moderate": true,
	}
	advisoryIDRE = regexp.MustCompile(`^(CVE-\d{4}-\d{4,7}|GHSA-[0-9a-z]{4}-[0-9a-z]{4}-[0-9a-z]{4}|[A-Z0-9-]{4,40})$`)
)

// FeedBundle is the signed, audited collection of harness pin data files.
type FeedBundle struct {
	Schema      int                  `json:"schema"`
	PublishedAt string               `json:"publishedAt"`
	Harnesses   map[string]FeedEntry `json:"harnesses"`
}

// FeedEntry holds one harness's pinned version, base64-encoded data files, and
// optional security advisory metadata.
type FeedEntry struct {
	Version  string            `json:"version"`
	Files    map[string]string `json:"files"`              // filename -> base64 bytes
	SHA256   map[string]string `json:"sha256"`             // filename -> lowercase 64-char hex digest
	Security *SecurityAdvisory `json:"security,omitempty"` // optional mandatory security floor
}

// SecurityAdvisory describes a security vulnerability fixed by a feed entry.
type SecurityAdvisory struct {
	Mandatory  bool   `json:"mandatory"`
	MinVersion string `json:"minVersion"`
	Severity   string `json:"severity"`             // critical | high | moderate
	AdvisoryID string `json:"advisoryId,omitempty"` // CVE-... or GHSA-...
	Summary    string `json:"summary,omitempty"`
}

// MandatoryUpdate reports a local harness version below a signed mandatory
// security floor.
type MandatoryUpdate struct {
	HarnessID     string
	ActiveVersion string
	MinVersion    string
	Severity      string
	AdvisoryID    string
	Summary       string
}

// ValidateSecurityAdvisory checks severity, version bounds, and advisory ID format.
func ValidateSecurityAdvisory(entryVersion string, adv *SecurityAdvisory) error {
	if adv == nil {
		return nil
	}
	if !validSeverities[adv.Severity] {
		return fmt.Errorf("invalid advisory severity %q (want critical, high, or moderate)", adv.Severity)
	}
	if !registryVersion.MatchString(adv.MinVersion) {
		return fmt.Errorf("invalid advisory minVersion %q", adv.MinVersion)
	}
	cmp, ok := CompareVersions(entryVersion, adv.MinVersion)
	if !ok || cmp < 0 {
		return fmt.Errorf("entry version %q is below advisory minVersion %q", entryVersion, adv.MinVersion)
	}
	if adv.AdvisoryID != "" && !advisoryIDRE.MatchString(adv.AdvisoryID) {
		return fmt.Errorf("invalid advisoryId %q", adv.AdvisoryID)
	}
	return nil
}

type feedMeta struct {
	Schema      int    `json:"schema"`
	PublishedAt string `json:"publishedAt"`
}

// SignFeedBytes signs raw harness-pins.json bytes with domain separation and
// returns the detached signature encoded as standard base64 with a trailing newline.
func SignFeedBytes(priv ed25519.PrivateKey, raw []byte) string {
	msg := make([]byte, 0, len(FeedSignatureDomain)+len(raw))
	msg = append(msg, FeedSignatureDomain...)
	msg = append(msg, raw...)
	sig := ed25519.Sign(priv, msg)
	return base64.StdEncoding.EncodeToString(sig) + "\n"
}

// ParsePublicKey decodes a 32-byte Ed25519 public key from standard base64.
func ParsePublicKey(b64 string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, fmt.Errorf("invalid Ed25519 public key base64: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("invalid Ed25519 public key length: got %d bytes, want %d", len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// ValidateAgyRelease checks that raw is a valid release.json matching version,
// with a Google Antigravity GCS tarball URL and a 128-character lowercase hex SHA-512.
func ValidateAgyRelease(version string, raw []byte) error {
	var rel struct {
		Version string `json:"version"`
		URL     string `json:"url"`
		SHA512  string `json:"sha512"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rel); err != nil {
		return fmt.Errorf("invalid agy release.json: %w", err)
	}
	if rel.Version != version {
		return fmt.Errorf("agy release.json version %q does not match %q", rel.Version, version)
	}
	if !agyURLRE.MatchString(rel.URL) {
		return fmt.Errorf("agy release.json has disallowed download URL %q", rel.URL)
	}
	if !sha512HexRE.MatchString(rel.SHA512) {
		return errors.New("agy release.json has invalid sha512 checksum")
	}
	return nil
}

// VerifyFeedBundle verifies the detached Ed25519 signature over raw BEFORE
// decoding JSON, then validates schema, allowlisted filenames, SHA-256 digests,
// and harness-specific file formats.
func VerifyFeedBundle(raw, sigRaw []byte, pub ed25519.PublicKey) (FeedBundle, map[string][]byte, error) {
	if len(pub) != ed25519.PublicKeySize {
		return FeedBundle{}, nil, fmt.Errorf("invalid Ed25519 public key length: got %d", len(pub))
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigRaw)))
	if err != nil {
		return FeedBundle{}, nil, fmt.Errorf("invalid feed signature base64: %w", err)
	}
	if len(sig) != ed25519.SignatureSize {
		return FeedBundle{}, nil, fmt.Errorf("invalid feed signature length: got %d bytes, want %d", len(sig), ed25519.SignatureSize)
	}
	msg := make([]byte, 0, len(FeedSignatureDomain)+len(raw))
	msg = append(msg, FeedSignatureDomain...)
	msg = append(msg, raw...)
	if !ed25519.Verify(pub, msg, sig) {
		return FeedBundle{}, nil, errors.New("feed signature verification failed")
	}

	var bundle FeedBundle
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&bundle); err != nil {
		return FeedBundle{}, nil, fmt.Errorf("invalid feed JSON: %w", err)
	}
	if bundle.Schema != FeedSchema {
		return FeedBundle{}, nil, fmt.Errorf("unsupported feed schema %d", bundle.Schema)
	}
	if _, err := time.Parse(time.RFC3339, bundle.PublishedAt); err != nil {
		return FeedBundle{}, nil, fmt.Errorf("invalid feed publishedAt timestamp %q: %w", bundle.PublishedAt, err)
	}

	decoded := make(map[string][]byte)
	for id, entry := range bundle.Harnesses {
		if !harnessIDRE.MatchString(id) {
			return FeedBundle{}, nil, fmt.Errorf("invalid harness id %q in feed", id)
		}
		if !registryVersion.MatchString(entry.Version) {
			return FeedBundle{}, nil, fmt.Errorf("harness %s: invalid version %q in feed", id, entry.Version)
		}
		if len(entry.Files) == 0 {
			return FeedBundle{}, nil, fmt.Errorf("harness %s: feed entry has no files", id)
		}
		if len(entry.Files) != len(entry.SHA256) {
			return FeedBundle{}, nil, fmt.Errorf("harness %s: feed files and sha256 maps differ", id)
		}
		perHarness := make(map[string][]byte, len(entry.Files))
		for name, b64Data := range entry.Files {
			if !AllowedFile(name) {
				return FeedBundle{}, nil, fmt.Errorf("harness %s: disallowed feed file %q", id, name)
			}
			wantSum, ok := entry.SHA256[name]
			if !ok {
				return FeedBundle{}, nil, fmt.Errorf("harness %s: missing sha256 for %q", id, name)
			}
			data, err := base64.StdEncoding.DecodeString(b64Data)
			if err != nil {
				return FeedBundle{}, nil, fmt.Errorf("harness %s: invalid base64 for %q: %w", id, name, err)
			}
			sum := sha256.Sum256(data)
			if hex.EncodeToString(sum[:]) != wantSum {
				return FeedBundle{}, nil, fmt.Errorf("harness %s: sha256 mismatch for %q", id, name)
			}
			perHarness[name] = data
			decoded[id+"/"+name] = data
		}
		if rel, ok := perHarness["release.json"]; ok {
			if err := ValidateAgyRelease(entry.Version, rel); err != nil {
				return FeedBundle{}, nil, fmt.Errorf("harness %s: %w", id, err)
			}
		}
		_, hasPkg := perHarness["package.json"]
		_, hasLock := perHarness["package-lock.json"]
		if hasPkg != hasLock {
			return FeedBundle{}, nil, fmt.Errorf("harness %s: feed must include both package.json and package-lock.json", id)
		}
		if hasPkg {
			if err := ValidateNPMLock(perHarness["package.json"], perHarness["package-lock.json"]); err != nil {
				return FeedBundle{}, nil, fmt.Errorf("harness %s: invalid npm lockfile in feed: %w", id, err)
			}
		}
		if err := ValidateSecurityAdvisory(entry.Version, entry.Security); err != nil {
			return FeedBundle{}, nil, fmt.Errorf("harness %s: %w", id, err)
		}
	}
	return bundle, decoded, nil
}

// FeedHTTPClient returns an HTTP client for fetching the verified pins feed.
// It allows at most one HTTPS redirect to GitHub's release asset hosts.
func FeedHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 2 {
				return errors.New("feed refused: too many redirects")
			}
			if req.URL.Scheme != "https" || !allowedRedirectHosts[strings.ToLower(req.URL.Hostname())] {
				return fmt.Errorf("feed redirect blocked: %s", req.URL.Redacted())
			}
			return nil
		},
	}
}

// FeedFetcher fetches, verifies, anti-rollback checks, and caches the signed
// harness pins feed.
type FeedFetcher struct {
	Client    HTTPClient
	FeedURL   string
	PublicKey string
	CacheDir  string
}

func (f *FeedFetcher) httpClient() HTTPClient {
	if f.Client != nil {
		return f.Client
	}
	return FeedHTTPClient()
}

func (f *FeedFetcher) resolvedURL() (string, error) {
	raw := strings.TrimSpace(f.FeedURL)
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv(FeedURLEnv))
	}
	if raw == "" {
		raw = DefaultFeedURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", fmt.Errorf("feed URL must use https://, got %q", raw)
	}
	return raw, nil
}

func (f *FeedFetcher) resolvedPubKey() (ed25519.PublicKey, error) {
	b64 := strings.TrimSpace(f.PublicKey)
	if b64 == "" {
		b64 = strings.TrimSpace(os.Getenv(FeedPubKeyEnv))
	}
	if b64 == "" {
		b64 = strings.TrimSpace(DefaultFeedPublicKey)
	}
	if b64 == "" {
		return nil, errors.New("verified pins feed is not configured with a public key yet (set EZBX_PINS_PUBKEY or embed DefaultFeedPublicKey); use --latest or --bundled instead")
	}
	return ParsePublicKey(b64)
}

func (f *FeedFetcher) getBytes(ctx context.Context, target string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ezbx-pins-feed")
	resp, err := f.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s returned HTTP %d", target, resp.StatusCode)
	}
	return readLimited(resp.Body, limit)
}

// Fetch downloads harness-pins.json and its detached .sig, verifies the
// Ed25519 signature and file hashes, checks anti-rollback against CacheDir, and
// caches the verified bundle.
func (f *FeedFetcher) Fetch(ctx context.Context) (FeedBundle, map[string][]byte, error) {
	feedURL, err := f.resolvedURL()
	if err != nil {
		return FeedBundle{}, nil, err
	}
	pub, err := f.resolvedPubKey()
	if err != nil {
		return FeedBundle{}, nil, err
	}
	raw, err := f.getBytes(ctx, feedURL, FeedMaxBytes)
	if err != nil {
		return FeedBundle{}, nil, fmt.Errorf("download pins feed: %w", err)
	}
	sigRaw, err := f.getBytes(ctx, feedURL+".sig", FeedSigMaxBytes)
	if err != nil {
		return FeedBundle{}, nil, fmt.Errorf("download pins feed signature: %w", err)
	}
	bundle, decoded, err := VerifyFeedBundle(raw, sigRaw, pub)
	if err != nil {
		return FeedBundle{}, nil, err
	}
	if f.CacheDir != "" {
		newTime, _ := time.Parse(time.RFC3339, bundle.PublishedAt)
		if oldMetaRaw, err := os.ReadFile(filepath.Join(f.CacheDir, feedMetaFile)); err == nil {
			var oldMeta feedMeta
			if json.Unmarshal(oldMetaRaw, &oldMeta) == nil {
				if oldTime, err := time.Parse(time.RFC3339, oldMeta.PublishedAt); err == nil && newTime.Before(oldTime) {
					return FeedBundle{}, nil, fmt.Errorf("feed rollback rejected: server publishedAt %s is older than cached %s", bundle.PublishedAt, oldMeta.PublishedAt)
				}
			}
		}
		if err := os.MkdirAll(f.CacheDir, 0o700); err != nil {
			return FeedBundle{}, nil, fmt.Errorf("create pins cache dir: %w", err)
		}
		if err := writeAtomic(filepath.Join(f.CacheDir, feedCacheFile), raw, 0o600); err != nil {
			return FeedBundle{}, nil, err
		}
		if err := writeAtomic(filepath.Join(f.CacheDir, feedSigFile), sigRaw, 0o600); err != nil {
			return FeedBundle{}, nil, err
		}
		metaBytes, err := json.MarshalIndent(feedMeta{Schema: FeedSchema, PublishedAt: bundle.PublishedAt}, "", "  ")
		if err != nil {
			return FeedBundle{}, nil, err
		}
		metaBytes = append(metaBytes, '\n')
		if err := writeAtomic(filepath.Join(f.CacheDir, feedMetaFile), metaBytes, 0o600); err != nil {
			return FeedBundle{}, nil, err
		}
	}
	return bundle, decoded, nil
}

// SelectFromFeed builds a ResolveResult applying only feed entries strictly
// newer than each selected harness's bundled version.
func SelectFromFeed(bundle FeedBundle, decoded map[string][]byte, selected []harness.Manifest) ResolveResult {
	res := ResolveResult{
		State:    State{Schema: Schema, Harnesses: map[string]Entry{}},
		Files:    map[string][]byte{},
		Outcomes: make([]Outcome, 0, len(selected)),
	}
	for _, m := range selected {
		fe, ok := bundle.Harnesses[m.ID]
		if !ok {
			res.Outcomes = append(res.Outcomes, Outcome{
				ID:       m.ID,
				Bundled:  m.Install.Version,
				Resolved: m.Install.Version,
				Source:   SourceBundled,
				Status:   "up_to_date",
				Note:     "not in feed; keeping bundled pin " + m.Install.Version,
			})
			continue
		}
		cmp, ok := CompareVersions(fe.Version, m.Install.Version)
		if !ok || cmp <= 0 {
			res.Outcomes = append(res.Outcomes, Outcome{
				ID:       m.ID,
				Bundled:  m.Install.Version,
				Resolved: m.Install.Version,
				Source:   SourceBundled,
				Status:   "up_to_date",
			})
			continue
		}
		names := make([]string, 0, len(fe.Files))
		for name := range fe.Files {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			key := m.ID + "/" + name
			res.Files[key] = decoded[key]
		}
		res.State.Harnesses[m.ID] = Entry{
			Version:    fe.Version,
			Source:     SourceVerifiedFeed,
			ResolvedAt: bundle.PublishedAt,
			Files:      names,
		}
		res.Outcomes = append(res.Outcomes, Outcome{
			ID:       m.ID,
			Bundled:  m.Install.Version,
			Resolved: fe.Version,
			Source:   SourceVerifiedFeed,
			Status:   "updated",
		})
	}
	return res
}

// LoadCachedFeed reads and re-verifies the locally cached signed feed without
// contacting the network. Returns (zero, false, nil) when no cache exists.
func LoadCachedFeed(cacheDir, pubKeyOverride string) (FeedBundle, bool, error) {
	if cacheDir == "" {
		return FeedBundle{}, false, nil
	}
	raw, err := os.ReadFile(filepath.Join(cacheDir, feedCacheFile))
	if errors.Is(err, os.ErrNotExist) {
		return FeedBundle{}, false, nil
	}
	if err != nil {
		return FeedBundle{}, false, fmt.Errorf("read cached feed: %w", err)
	}
	sigRaw, err := os.ReadFile(filepath.Join(cacheDir, feedSigFile))
	if err != nil {
		return FeedBundle{}, false, fmt.Errorf("read cached feed signature: %w", err)
	}
	b64 := strings.TrimSpace(pubKeyOverride)
	if b64 == "" {
		b64 = strings.TrimSpace(os.Getenv(FeedPubKeyEnv))
	}
	if b64 == "" {
		b64 = strings.TrimSpace(DefaultFeedPublicKey)
	}
	if b64 == "" {
		return FeedBundle{}, false, errors.New("verified pins feed public key is not configured")
	}
	pub, err := ParsePublicKey(b64)
	if err != nil {
		return FeedBundle{}, false, err
	}
	bundle, _, err := VerifyFeedBundle(raw, sigRaw, pub)
	if err != nil {
		return FeedBundle{}, false, err
	}
	return bundle, true, nil
}

// CheckMandatorySecurity checks a box's effective harness versions against any
// mandatory security advisories in the locally cached signed feed.
func CheckMandatorySecurity(configDir, boxStateDir string, selected []harness.Manifest) ([]MandatoryUpdate, error) {
	bundle, ok, err := LoadCachedFeed(filepath.Join(configDir, "pins"), "")
	if err != nil || !ok {
		return nil, err
	}
	st, err := Load(boxStateDir)
	if err != nil {
		return nil, err
	}
	return mandatoryBelow(bundle, st, selected), nil
}

// CheckBundledAllowed checks bundled harness versions against mandatory
// security advisories so --bundled cannot downgrade below a known fix.
func CheckBundledAllowed(configDir string, selected []harness.Manifest) ([]MandatoryUpdate, error) {
	bundle, ok, err := LoadCachedFeed(filepath.Join(configDir, "pins"), "")
	if err != nil || !ok {
		return nil, err
	}
	return mandatoryBelow(bundle, State{Schema: Schema}, selected), nil
}

func mandatoryBelow(bundle FeedBundle, st State, selected []harness.Manifest) []MandatoryUpdate {
	var out []MandatoryUpdate
	for _, m := range selected {
		fe, ok := bundle.Harnesses[m.ID]
		if !ok || fe.Security == nil || !fe.Security.Mandatory {
			continue
		}
		active, _ := EffectiveVersion(st, m)
		if cmp, ok := CompareVersions(active, fe.Security.MinVersion); ok && cmp < 0 {
			out = append(out, MandatoryUpdate{
				HarnessID:     m.ID,
				ActiveVersion: active,
				MinVersion:    fe.Security.MinVersion,
				Severity:      fe.Security.Severity,
				AdvisoryID:    fe.Security.AdvisoryID,
				Summary:       fe.Security.Summary,
			})
		}
	}
	return out
}

// FormatMandatoryError builds an actionable error for blocked vulnerable boxes.
func FormatMandatoryError(boxName string, updates []MandatoryUpdate) error {
	var b strings.Builder
	fmt.Fprintf(&b, "box %q has mandatory security update(s) required before starting:\n", boxName)
	for _, u := range updates {
		adv := ""
		if u.AdvisoryID != "" {
			adv = " " + u.AdvisoryID
		}
		fmt.Fprintf(&b, "  - %s: %s -> >= %s (%s%s)", u.HarnessID, u.ActiveVersion, u.MinVersion, u.Severity, adv)
		if u.Summary != "" {
			fmt.Fprintf(&b, ": %s", u.Summary)
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "Run: ezbx harness update --box %s --feed", boxName)
	return errors.New(b.String())
}

// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

// Command pinsign generates keys, builds, signs, and verifies audited
// harness-pins.json bundles for `ezbx harness update --feed`.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/OranjSvensk/ezbx/v2/internal/harness"
	"github.com/OranjSvensk/ezbx/v2/internal/pins"
)

const signingKeyEnv = "HARNESS_PINS_SIGNING_KEY"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "keygen":
		err = cmdKeygen(os.Args[2:])
	case "bundle":
		err = cmdBundle(os.Args[2:])
	case "sign":
		err = cmdSign(os.Args[2:])
	case "verify":
		err = cmdVerify(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "pinsign: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `Usage:
  pinsign keygen
  pinsign bundle --root DIR --out FILE [--allow-staged] [--advisories FILE]
  pinsign sign --in FILE --out SIGFILE
  pinsign verify --in FILE --sig SIGFILE [--pubkey B64]`)
}

func cmdKeygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("keygen takes no arguments")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	fmt.Println("Public key (embed in internal/pins/feed.go as DefaultFeedPublicKey):")
	fmt.Println(base64.StdEncoding.EncodeToString(pub))
	fmt.Println()
	fmt.Println("Private seed (store ONLY in GitHub Environment secret HARNESS_PINS_SIGNING_KEY):")
	fmt.Println(base64.StdEncoding.EncodeToString(priv.Seed()))
	return nil
}

func cmdBundle(args []string) error {
	fs := flag.NewFlagSet("bundle", flag.ContinueOnError)
	root := fs.String("root", ".", "repository root containing harnesses/")
	out := fs.String("out", "", "output harness-pins.json path")
	allowStaged := fs.Bool("allow-staged", false, "include staged harnesses whose verified.reverify is true")
	advisoriesFile := fs.String("advisories", "", "optional JSON map of harness id -> SecurityAdvisory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*out) == "" {
		return errors.New("--out is required")
	}
	var advisories map[string]pins.SecurityAdvisory
	if strings.TrimSpace(*advisoriesFile) != "" {
		rawAdv, err := os.ReadFile(*advisoriesFile)
		if err != nil {
			return fmt.Errorf("read advisories: %w", err)
		}
		dec := json.NewDecoder(bytes.NewReader(rawAdv))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&advisories); err != nil {
			return fmt.Errorf("invalid advisories JSON: %w", err)
		}
	}
	harnessRoot := filepath.Join(*root, "harnesses")
	all, err := harness.LoadFS(os.DirFS(harnessRoot))
	if err != nil {
		return fmt.Errorf("load harnesses: %w", err)
	}
	bundle := pins.FeedBundle{
		Schema:      pins.FeedSchema,
		PublishedAt: time.Now().UTC().Format(time.RFC3339),
		Harnesses:   map[string]pins.FeedEntry{},
	}
	for _, m := range all {
		if m.Verified.Status != "verified" {
			continue
		}
		if !*allowStaged && (m.Verified.Reverify || m.Verified.Version != m.Install.Version) {
			return fmt.Errorf("harness %s is not verified for exact version %s (pass --allow-staged for reviewed candidates)", m.ID, m.Install.Version)
		}
		var names []string
		switch m.Install.Type {
		case "binary":
			if m.Install.Lockfile != "" {
				names = append(names, m.Install.Lockfile)
			}
		case "npm":
			names = append(names, "package.json", "package-lock.json")
		case "pip":
			if m.Install.Lockfile != "" {
				names = append(names, m.Install.Lockfile)
			}
			discord := filepath.Join(harnessRoot, m.ID, "requirements-discord.lock")
			if _, err := os.Stat(discord); err == nil {
				names = append(names, "requirements-discord.lock")
			}
		default:
			continue
		}
		if len(names) == 0 {
			continue
		}
		entry := pins.FeedEntry{
			Version: m.Install.Version,
			Files:   map[string]string{},
			SHA256:  map[string]string{},
		}
		rawByName := map[string][]byte{}
		for _, name := range names {
			if !pins.AllowedFile(name) {
				return fmt.Errorf("harness %s: disallowed data file %q", m.ID, name)
			}
			data, err := os.ReadFile(filepath.Join(harnessRoot, m.ID, name))
			if err != nil {
				return fmt.Errorf("harness %s: read %s: %w", m.ID, name, err)
			}
			sum := sha256.Sum256(data)
			entry.Files[name] = base64.StdEncoding.EncodeToString(data)
			entry.SHA256[name] = hex.EncodeToString(sum[:])
			rawByName[name] = data
		}
		if rel, ok := rawByName["release.json"]; ok {
			if err := pins.ValidateAgyRelease(m.Install.Version, rel); err != nil {
				return fmt.Errorf("harness %s: %w", m.ID, err)
			}
		}
		if m.Install.Type == "npm" {
			if err := pins.ValidateNPMLock(rawByName["package.json"], rawByName["package-lock.json"]); err != nil {
				return fmt.Errorf("harness %s: %w", m.ID, err)
			}
		}
		if adv, ok := advisories[m.ID]; ok {
			advCopy := adv
			if err := pins.ValidateSecurityAdvisory(m.Install.Version, &advCopy); err != nil {
				return fmt.Errorf("harness %s: %w", m.ID, err)
			}
			entry.Security = &advCopy
		}
		bundle.Harnesses[m.ID] = entry
	}
	encoded, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(*out, encoded, 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s (%d harnesses)\n", *out, len(bundle.Harnesses))
	return nil
}

func cmdSign(args []string) error {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	in := fs.String("in", "", "input harness-pins.json path")
	out := fs.String("out", "", "output detached signature path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*in) == "" || strings.TrimSpace(*out) == "" {
		return errors.New("--in and --out are required")
	}
	seedB64 := strings.TrimSpace(os.Getenv(signingKeyEnv))
	if seedB64 == "" {
		return fmt.Errorf("%s environment variable is required", signingKeyEnv)
	}
	seed, err := base64.StdEncoding.DecodeString(seedB64)
	if err != nil {
		return fmt.Errorf("invalid %s base64: %w", signingKeyEnv, err)
	}
	if len(seed) != ed25519.SeedSize {
		return fmt.Errorf("invalid %s length: got %d bytes, want %d", signingKeyEnv, len(seed), ed25519.SeedSize)
	}
	raw, err := os.ReadFile(*in)
	if err != nil {
		return err
	}
	priv := ed25519.NewKeyFromSeed(seed)
	sig := pins.SignFeedBytes(priv, raw)
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(*out, []byte(sig), 0o644); err != nil {
		return err
	}
	fmt.Printf("signed %s -> %s\n", *in, *out)
	return nil
}

func cmdVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	in := fs.String("in", "", "input harness-pins.json path")
	sigFile := fs.String("sig", "", "detached signature path")
	pubFlag := fs.String("pubkey", "", "Ed25519 public key in base64")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*in) == "" || strings.TrimSpace(*sigFile) == "" {
		return errors.New("--in and --sig are required")
	}
	pubB64 := strings.TrimSpace(*pubFlag)
	if pubB64 == "" {
		pubB64 = strings.TrimSpace(os.Getenv(pins.FeedPubKeyEnv))
	}
	if pubB64 == "" {
		pubB64 = strings.TrimSpace(pins.DefaultFeedPublicKey)
	}
	if pubB64 == "" {
		return fmt.Errorf("no public key provided (use --pubkey, %s, or embed DefaultFeedPublicKey)", pins.FeedPubKeyEnv)
	}
	pub, err := pins.ParsePublicKey(pubB64)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(*in)
	if err != nil {
		return err
	}
	sigRaw, err := os.ReadFile(*sigFile)
	if err != nil {
		return err
	}
	bundle, _, err := pins.VerifyFeedBundle(raw, sigRaw, pub)
	if err != nil {
		return err
	}
	fmt.Printf("verified %d harnesses published at %s\n", len(bundle.Harnesses), bundle.PublishedAt)
	return nil
}

// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var credBoxNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func boardCredTarget(boxName string) (string, error) {
	name := strings.TrimSpace(boxName)
	if !credBoxNameRE.MatchString(name) {
		return "", fmt.Errorf("invalid box name %q", boxName)
	}
	return "ezbx:board:" + name, nil
}

func boardKeyCredStatus(boxName string) CLIResult {
	target, err := boardCredTarget(boxName)
	if err != nil {
		return CLIResult{OK: false, Error: err.Error()}
	}
	if !credSupported() {
		return CLIResult{
			OK:   true,
			Data: map[string]any{"supported": false, "stored": false, "target": target},
		}
	}
	stored, err := credExists(target)
	if err != nil {
		return CLIResult{OK: false, Error: err.Error()}
	}
	return CLIResult{
		OK:   true,
		Data: map[string]any{"supported": true, "stored": stored, "target": target},
	}
}

func boardKeyCredSave(boxName, secret string) CLIResult {
	target, err := boardCredTarget(boxName)
	if err != nil {
		return CLIResult{OK: false, Error: err.Error()}
	}
	trimmed := strings.TrimSpace(secret)
	if trimmed == "" {
		return CLIResult{OK: false, Error: "board key cannot be empty"}
	}
	if strings.ContainsAny(trimmed, "\x00\r\n") {
		return CLIResult{OK: false, Error: "board key must be a single line with no control characters"}
	}
	if err := credWrite(target, trimmed); err != nil {
		return CLIResult{OK: false, Error: err.Error()}
	}
	return CLIResult{
		OK:     true,
		Output: "Saved board key to OS credential store.",
		Data:   map[string]any{"stored": true, "target": target},
	}
}

func boardKeyCredDelete(boxName string) CLIResult {
	target, err := boardCredTarget(boxName)
	if err != nil {
		return CLIResult{OK: false, Error: err.Error()}
	}
	if err := credDelete(target); err != nil {
		return CLIResult{OK: false, Error: err.Error()}
	}
	return CLIResult{
		OK:     true,
		Output: "Removed board key from OS credential store.",
		Data:   map[string]any{"stored": false, "target": target},
	}
}

// boardKeyCredSyncFile writes the stored credential straight to a private 0600
// key file so ezbx's board.key_file can mount it read-only in the gateway
// without exposing the secret to JavaScript or logs.
func boardKeyCredSyncFile(boxName, destPath string) CLIResult {
	target, err := boardCredTarget(boxName)
	if err != nil {
		return CLIResult{OK: false, Error: err.Error()}
	}
	dest := strings.TrimSpace(destPath)
	if dest == "" {
		return CLIResult{OK: false, Error: "destination key file path is required"}
	}
	secret, err := credRead(target)
	if err != nil {
		return CLIResult{OK: false, Error: err.Error()}
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return CLIResult{OK: false, Error: err.Error()}
	}
	tmp := dest + ".tmp"
	if err := os.WriteFile(tmp, []byte(secret), 0o600); err != nil {
		return CLIResult{OK: false, Error: err.Error()}
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return CLIResult{OK: false, Error: err.Error()}
	}
	return CLIResult{
		OK:     true,
		Output: "Synced board key to private key file.",
		Data:   map[string]any{"path": dest},
	}
}

var errCredUnsupported = errors.New("Windows Credential Manager is only available on Windows")

// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package box

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/OranjSvensk/ezbx/v2/internal/config"
	"github.com/OranjSvensk/ezbx/v2/internal/paths"
)

const BoardKeyMount = "/run/ezbx/board-key"

func (p Plan) BoardKeyFile() string { return filepath.Join(p.StateDir, "board-key") }

func removeBoardKey(stateDir string) error {
	err := os.Remove(filepath.Join(stateDir, "board-key"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing the board key: %w", err)
	}
	return nil
}

var bearerRE = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

func CleanBoardKey(raw string) (string, error) {
	key, err := CleanKey(raw)
	if err != nil {
		return "", err
	}
	if !bearerRE.MatchString(key) {
		return "", errors.New("the board key must be a valid bearer token")
	}
	return key, nil
}

// ReadBoardKeyFile reads and validates a host board token file without ever
// quoting its contents in errors.
func ReadBoardKeyFile(file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", fmt.Errorf("cannot read the board key file %s: %w", file, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxKeyLen+3))
	if err != nil {
		return "", fmt.Errorf("cannot read the board key file %s: %w", file, err)
	}
	key, err := CleanBoardKey(string(data))
	if err != nil {
		return "", fmt.Errorf("the board key file %s: %w", file, err)
	}
	return key, nil
}

// ResolveBoardKeyFile expands ~, requires an absolute path, and refuses a
// key file inside the workspace or any read-only folder mounted into the box.
func ResolveBoardKeyFile(raw, home, ws string, readOnly []string) (string, error) {
	p := paths.ExpandHome(strings.TrimSpace(raw), home)
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("board.key_file %q must be a full path, or start with ~", raw)
	}
	p = filepath.Clean(p)
	if ws != "" && paths.Within(p, filepath.Clean(ws)) {
		return "", fmt.Errorf("board.key_file %s is inside the workspace %s; keep the board token outside folders the box can read", p, ws)
	}
	for _, ro := range readOnly {
		if ro != "" && paths.Within(p, filepath.Clean(ro)) {
			return "", fmt.Errorf("board.key_file %s is inside the read-only folder %s; keep the board token outside folders the box can read", p, ro)
		}
	}
	return p, nil
}

// BoardKeyStatus checks whether the configured board token is usable without
// ever returning its value. status is "set", "empty", "missing", or "invalid".
func BoardKeyStatus(b *config.Board, home string, getenv func(string) string) (source, status string) {
	if b == nil {
		return "", ""
	}
	source = b.KeySource()
	if getenv == nil {
		getenv = os.Getenv
	}
	switch source {
	case "key_env":
		raw := getenv(b.KeyEnv)
		if raw == "" {
			return source, "empty"
		}
		if _, err := CleanBoardKey(raw); err != nil {
			return source, "invalid"
		}
		return source, "set"
	case "key_file":
		file := filepath.Clean(paths.ExpandHome(strings.TrimSpace(b.KeyFile), home))
		data, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			return source, "missing"
		}
		if err != nil {
			return source, "invalid"
		}
		if strings.TrimSpace(string(data)) == "" {
			return source, "empty"
		}
		if _, err := CleanBoardKey(string(data)); err != nil {
			return source, "invalid"
		}
		return source, "set"
	default:
		return "", "missing"
	}
}

func (r *Runner) boardKey(p Plan) (string, error) {
	if p.Board == nil {
		return "", nil
	}
	if p.Board.KeyFile != "" {
		home, _ := os.UserHomeDir()
		file := filepath.Clean(paths.ExpandHome(strings.TrimSpace(p.Board.KeyFile), home))
		return ReadBoardKeyFile(file)
	}
	getenv := r.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	key, err := CleanBoardKey(getenv(p.Board.KeyEnv))
	if err != nil {
		return "", fmt.Errorf("the board token in %s: %w", p.Board.KeyEnv, err)
	}
	return key, nil
}

func publishBoardKey(temp, file string) error {
	// Reserve the key atomically so a second start cannot overwrite a key
	// staged by the first one, even before Docker reserves the name.
	if err := os.Link(temp, file); err != nil {
		return err
	}
	if err := os.Remove(temp); err != nil {
		return errors.Join(err, os.Remove(file))
	}
	return nil
}

func protectBoardKey(file string) error {
	if runtime.GOOS != "windows" {
		return nil // the file already has mode 0600
	}
	account, err := user.Current()
	if err != nil {
		return fmt.Errorf("finding the Windows account for the board key: %w", err)
	}
	// The temporary file is still empty. Give only this SID access before
	// writing the credential; Docker Desktop opens the bind as this account.
	if err := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "icacls.exe"),
		file, "/inheritance:r", "/grant:r", "*"+account.Uid+":(F)").Run(); err != nil {
		return fmt.Errorf("setting the private Windows ACL on the board key: %w", err)
	}
	return nil
}

func (r *Runner) boardSubnet(ctx context.Context, name string) (string, error) {
	out, err := r.run(ctx, "network", "inspect", "--format", "{{range .IPAM.Config}}{{println .Subnet}}{{end}}", name)
	if err != nil {
		return "", fmt.Errorf("finding the inside subnet for the board listener: %w", err)
	}
	subnet, err := netip.ParsePrefix(strings.TrimSpace(string(out)))
	if err != nil || !subnet.Addr().Is4() || subnet.Bits() == 0 {
		return "", errors.New("the board listener needs exactly one IPv4 inside subnet")
	}
	return subnet.String(), nil
}

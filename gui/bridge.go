// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// BridgeConfig stores a user-configured host MCP board bridge command so the
// GUI can manage it in the background instead of an open terminal window.
// Secrets are never stored in this file.
type BridgeConfig struct {
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	WorkDir string   `json:"workDir,omitempty"`
	PortURL string   `json:"portUrl,omitempty"`
}

// BridgeStatus describes the managed bridge process and host port check.
type BridgeStatus struct {
	Configured bool   `json:"configured"`
	Managed    bool   `json:"managed"` // started by this GUI session
	Listening  bool   `json:"listening"`
	Address    string `json:"address,omitempty"`
	PID        int    `json:"pid,omitempty"`
	LastError  string `json:"lastError,omitempty"`
	Log        string `json:"log,omitempty"`
}

type bridgeManager struct {
	mu      sync.Mutex
	configs map[string]BridgeConfig
	procs   map[string]*exec.Cmd
	cancels map[string]context.CancelFunc
	logs    map[string][]string
	lastErr map[string]string
	file    string
}

var bridgeTokenRE = regexp.MustCompile(`(?i)(DISCORD_BOT_TOKEN|GH_TOKEN|GITHUB_TOKEN|BOARD_WORKER_TOKEN|API_KEY|TOKEN|SECRET|PASSWORD)([=:]\s*["']?)[^\s"']+`)

func redactBridgeLine(s string) string {
	return bridgeTokenRE.ReplaceAllString(s, "${1}${2}[REDACTED]")
}

func sidecarConfigFile() string {
	if h := os.Getenv("EZBX_HOME"); h != "" {
		return filepath.Join(h, "gui-sidecars.json")
	}
	switch runtime.GOOS {
	case "windows":
		if base := os.Getenv("LOCALAPPDATA"); base != "" {
			return filepath.Join(base, "ezbx", "gui-sidecars.json")
		}
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, "Library", "Application Support", "ezbx", "gui-sidecars.json")
		}
	default:
		if cfg := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(cfg) {
			return filepath.Join(cfg, "ezbx", "gui-sidecars.json")
		}
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, ".config", "ezbx", "gui-sidecars.json")
		}
	}
	return "gui-sidecars.json"
}

func newBridgeManager(file string) *bridgeManager {
	m := &bridgeManager{
		configs: map[string]BridgeConfig{},
		procs:   map[string]*exec.Cmd{},
		cancels: map[string]context.CancelFunc{},
		logs:    map[string][]string{},
		lastErr: map[string]string{},
		file:    file,
	}
	if data, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(data, &m.configs)
	}
	return m
}

func (m *bridgeManager) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(m.file), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m.configs, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.file + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.file)
}

func (m *bridgeManager) SetConfig(boxName string, cfg BridgeConfig) error {
	if strings.TrimSpace(boxName) == "" {
		return errors.New("box name is required")
	}
	cfg.Command = strings.TrimSpace(cfg.Command)
	if cfg.Command == "" {
		return errors.New("bridge command is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.configs[boxName] = cfg
	return m.saveLocked()
}

func (m *bridgeManager) GetConfig(boxName string) (BridgeConfig, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, ok := m.configs[boxName]
	return cfg, ok
}

func hostPortFromURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	host := u.Hostname()
	switch strings.ToLower(host) {
	case "localhost", "::1", "host.docker.internal":
		host = "127.0.0.1"
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(host, port)
}

func probeTCP(addr string) bool {
	if addr == "" {
		return false
	}
	conn, err := net.DialTimeout("tcp", addr, 1500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (m *bridgeManager) Status(boxName, fallbackURL string) BridgeStatus {
	m.mu.Lock()
	cfg, ok := m.configs[boxName]
	cmd := m.procs[boxName]
	lastErr := m.lastErr[boxName]
	lines := append([]string(nil), m.logs[boxName]...)
	m.mu.Unlock()

	rawURL := cfg.PortURL
	if rawURL == "" {
		rawURL = fallbackURL
	}
	addr := hostPortFromURL(rawURL)
	st := BridgeStatus{
		Configured: ok,
		Address:    addr,
		Listening:  probeTCP(addr),
		LastError:  lastErr,
		Log:        strings.Join(lines, "\n"),
	}
	if cmd != nil && cmd.Process != nil {
		st.Managed = true
		st.PID = cmd.Process.Pid
	}
	return st
}

func (m *bridgeManager) appendLog(boxName, line string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lines := append(m.logs[boxName], redactBridgeLine(line))
	if len(lines) > 200 {
		lines = lines[len(lines)-200:]
	}
	m.logs[boxName] = lines
}

func (m *bridgeManager) Start(boxName string) error {
	m.mu.Lock()
	cfg, ok := m.configs[boxName]
	if !ok {
		m.mu.Unlock()
		return errors.New("configure the host bridge command first")
	}
	if m.procs[boxName] != nil {
		m.mu.Unlock()
		return errors.New("bridge is already running")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, cfg.Command, cfg.Args...)
	if cfg.WorkDir != "" {
		cmd.Dir = cfg.WorkDir
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		m.mu.Unlock()
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		m.mu.Unlock()
		return err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		m.lastErr[boxName] = err.Error()
		m.mu.Unlock()
		return fmt.Errorf("starting bridge: %w", err)
	}
	m.procs[boxName] = cmd
	m.cancels[boxName] = cancel
	m.lastErr[boxName] = ""
	m.mu.Unlock()

	pipe := func(r *bufio.Scanner) {
		for r.Scan() {
			m.appendLog(boxName, r.Text())
		}
	}
	go pipe(bufio.NewScanner(stdout))
	go pipe(bufio.NewScanner(stderr))
	go func() {
		waitErr := cmd.Wait()
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.procs[boxName] == cmd {
			delete(m.procs, boxName)
			delete(m.cancels, boxName)
		}
		if waitErr != nil && !errors.Is(ctx.Err(), context.Canceled) {
			m.lastErr[boxName] = waitErr.Error()
		}
	}()
	return nil
}

func (m *bridgeManager) Stop(boxName string) {
	m.mu.Lock()
	cancel := m.cancels[boxName]
	delete(m.cancels, boxName)
	delete(m.procs, boxName)
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (m *bridgeManager) StopAll() {
	m.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(m.cancels))
	for name, cancel := range m.cancels {
		cancels = append(cancels, cancel)
		delete(m.cancels, name)
		delete(m.procs, name)
	}
	m.mu.Unlock()
	for _, c := range cancels {
		c()
	}
}

func fixGitCRLF(repoDir string) CLIResult {
	repoDir = strings.TrimSpace(repoDir)
	if repoDir == "" {
		return CLIResult{OK: false, Error: "repository folder is required"}
	}
	if _, err := os.Stat(filepath.Join(repoDir, ".git")); err != nil {
		return CLIResult{OK: false, Error: "no .git folder found in " + repoDir}
	}
	cmd := exec.Command("git", "-C", repoDir, "config", "--local", "core.autocrlf", "false")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return CLIResult{OK: false, Error: firstNonEmpty(strings.TrimSpace(string(out)), err.Error())}
	}
	return CLIResult{OK: true, Output: "Set repo-local core.autocrlf = false in " + repoDir}
}

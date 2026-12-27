// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/OranjSvensk/ezbx/v2/catalog"
	"github.com/OranjSvensk/ezbx/v2/internal/box"
	"github.com/OranjSvensk/ezbx/v2/internal/config"
	"github.com/OranjSvensk/ezbx/v2/internal/paths"
	"github.com/OranjSvensk/ezbx/v2/internal/tools"
)

type configSummary struct {
	ConfigFile string               `json:"configFile"`
	StateDir   string               `json:"stateDir"`
	Engine     engineSummary        `json:"engine"`
	Models     map[string]modelView `json:"models"`
	Gateway    gatewaySummary       `json:"gateway"`
	Boxes      []boxSummary         `json:"boxes"`
}

type engineSummary struct {
	URL          string `json:"url,omitempty"`
	API          string `json:"api"`
	KeyEnv       string `json:"keyEnv,omitempty"`
	KeyStatus    string `json:"keyStatus"` // none, set, empty, or invalid
	Host         string `json:"host,omitempty"`
	DefaultModel string `json:"defaultModel,omitempty"`
}

type modelView struct {
	Name          string `json:"name,omitempty"`
	ContextWindow int    `json:"context,omitempty"`
	MaxTokens     int    `json:"maxTokens,omitempty"`
	Reasoning     *bool  `json:"reasoning,omitempty"`
}

type gatewaySummary struct {
	Log              bool `json:"log"`
	MaxModelRequests int  `json:"maxModelRequests"`
}

type boardSummary struct {
	URL       string `json:"url"`
	Endpoint  string `json:"endpoint,omitempty"`
	KeySource string `json:"keySource"`
	KeyEnv    string `json:"keyEnv,omitempty"`
	KeyFile   string `json:"keyFile,omitempty"`
	KeyStatus string `json:"keyStatus"` // set, empty, missing, or invalid
}

type readOnlySummary struct {
	Path   string   `json:"path"`
	Name   string   `json:"name,omitempty"`
	Mask   []string `json:"mask,omitempty"`
	Unmask []string `json:"unmask,omitempty"`
}

type snapshotsSummary struct {
	Skip    []string `json:"skip,omitempty"`
	MaxFile string   `json:"maxFile,omitempty"`
	Keep    int      `json:"keep,omitempty"`
}

type boxSummary struct {
	Name            string            `json:"name"`
	Workspace       string            `json:"workspace"`
	Memory          string            `json:"memory,omitempty"`
	CPUs            float64           `json:"cpus,omitempty"`
	PIDs            int               `json:"pids"`
	Network         string            `json:"network"`
	Allow           []string          `json:"allow"`
	Harnesses       []string          `json:"harnesses"`
	Account         []string          `json:"account,omitempty"`
	Tools           []string          `json:"tools"`
	ToolsSet        bool              `json:"toolsSet"`
	ReadOnly        []readOnlySummary `json:"readonly"`
	Snapshots       snapshotsSummary  `json:"snapshots"`
	Board           *boardSummary     `json:"board,omitempty"`
	HermesAutoStart bool              `json:"hermesAutoStart,omitempty"`
	HermesDiscord   bool              `json:"hermesDiscord,omitempty"`
}

func engineKeyStatus(keyEnv string, getenv func(string) string) string {
	if keyEnv == "" {
		return "none"
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	raw := getenv(keyEnv)
	if raw == "" {
		return "empty"
	}
	if _, err := box.CleanKey(raw); err != nil {
		return "invalid"
	}
	return "set"
}

func summarizeConfig(cfg *config.Config, cfgFile string, dirs paths.Dirs, home string, getenv func(string) string) configSummary {
	out := configSummary{
		ConfigFile: cfgFile,
		StateDir:   dirs.State,
		Engine: engineSummary{
			URL:          cfg.Engine.URL,
			API:          cfg.Engine.API,
			KeyEnv:       cfg.Engine.KeyEnv,
			KeyStatus:    engineKeyStatus(cfg.Engine.KeyEnv, getenv),
			Host:         cfg.Engine.Host,
			DefaultModel: cfg.Engine.DefaultModel,
		},
		Models: map[string]modelView{},
		Gateway: gatewaySummary{
			Log:              cfg.LogOn(),
			MaxModelRequests: cfg.Gateway.MaxModelRequests,
		},
		Boxes: make([]boxSummary, 0, len(cfg.Names())),
	}
	for id, m := range cfg.Models {
		out.Models[id] = modelView{
			Name:          m.Name,
			ContextWindow: m.ContextWindow,
			MaxTokens:     m.MaxTokens,
			Reasoning:     m.Reasoning,
		}
	}
	for _, name := range cfg.Names() {
		b, _ := cfg.Get(name)
		ws := paths.ExpandHome(b.Workspace, home)
		ro := make([]readOnlySummary, 0, len(b.ReadOnly))
		for _, r := range b.ReadOnly {
			ro = append(ro, readOnlySummary{
				Path:   paths.ExpandHome(r.Path, home),
				Name:   r.Name,
				Mask:   r.Mask,
				Unmask: r.Unmask,
			})
		}
		var bs *boardSummary
		if b.Board != nil {
			src, st := box.BoardKeyStatus(b.Board, home, getenv)
			endpoint := ""
			if u, err := config.BoardURL(b.Board.URL); err == nil {
				endpoint = config.BoardEndpoint(u.Path)
			}
			bs = &boardSummary{
				URL:       b.Board.URL,
				Endpoint:  endpoint,
				KeySource: src,
				KeyEnv:    b.Board.KeyEnv,
				KeyFile:   b.Board.KeyFile,
				KeyStatus: st,
			}
		}
		out.Boxes = append(out.Boxes, boxSummary{
			Name:      name,
			Workspace: ws,
			Memory:    b.Memory,
			CPUs:      b.CPUs,
			PIDs:      b.PIDs,
			Network:   b.Network,
			Allow:     nonNil(b.Allow),
			Harnesses: nonNil(b.Harnesses),
			Account:   b.Account,
			Tools:     nonNil(b.Tools),
			ToolsSet:  b.Tools != nil,
			ReadOnly:  ro,
			Snapshots: snapshotsSummary{
				Skip:    b.Snapshots.Skip,
				MaxFile: b.Snapshots.MaxFile,
				Keep:    b.Snapshots.Keep,
			},
			Board:           bs,
			HermesAutoStart: b.Hermes != nil && b.Hermes.AutoStart,
			HermesDiscord:   b.Hermes != nil && b.Hermes.Discord,
		})
	}
	return out
}

func runConfigShow(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("config show", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgFlag := fs.String("config", "", "config file")
	asJSON := fs.Bool("json", false, "print one JSON result (never includes secret values)")
	words, rest, err := parseInterleaved(fs, args)
	if err != nil {
		return 2
	}
	fail := func(err error) int {
		if *asJSON {
			return writeResult(stdout, "", nil, err)
		}
		return report(stderr, err)
	}
	if len(words) > 0 || len(rest) > 0 {
		return fail(usageError("Usage: ezbx config show [--config FILE] [--json]"))
	}
	dirs, err := paths.Default()
	if err != nil {
		return fail(err)
	}
	cfgFile := dirs.ConfigFile(*cfgFlag, os.Getenv)
	cfg, err := config.Load(cfgFile)
	if err != nil {
		return fail(err)
	}
	home, _ := os.UserHomeDir()
	summary := summarizeConfig(cfg, cfgFile, dirs, home, os.Getenv)
	if *asJSON {
		return writeResult(stdout, "", summary, nil)
	}
	fmt.Fprintf(stdout, "Config: %s\n", summary.ConfigFile)
	fmt.Fprintf(stdout, "Engine: %s (api=%s, key=%s)\n", orDash(summary.Engine.URL), summary.Engine.API, summary.Engine.KeyStatus)
	fmt.Fprintf(stdout, "Boxes (%d):\n", len(summary.Boxes))
	for _, b := range summary.Boxes {
		board := ""
		if b.Board != nil {
			board = fmt.Sprintf(", board=%s (%s:%s)", b.Board.URL, b.Board.KeySource, b.Board.KeyStatus)
		}
		fmt.Fprintf(stdout, "  %-14s network=%-6s harnesses=%s workspace=%s%s\n", b.Name, b.Network, strings.Join(b.Harnesses, ","), b.Workspace, board)
	}
	return 0
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func runToolsList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("tools list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print the tool catalogue as JSON")
	words, rest, err := parseInterleaved(fs, args)
	if err != nil {
		return 2
	}
	if len(words) > 0 || len(rest) > 0 {
		fmt.Fprintln(stderr, "Usage: ezbx tools list [--json]")
		return 2
	}
	cat, err := tools.Load(catalog.FS)
	if err != nil {
		return report(stderr, fmt.Errorf("internal error loading the tool catalogue: %w", err))
	}
	if *asJSON {
		packs := make([]tools.Pack, 0, len(cat.Packs))
		for _, id := range cat.PackIDs() {
			packs = append(packs, cat.Packs[id])
		}
		items := make([]tools.Tool, 0, len(cat.Tools))
		for _, id := range cat.ToolIDs() {
			items = append(items, cat.Tools[id])
		}
		out, _ := json.MarshalIndent(map[string]any{"packs": packs, "tools": items}, "", "  ")
		fmt.Fprintln(stdout, string(out))
		return 0
	}
	fmt.Fprintln(stdout, "Tool packs:")
	for _, id := range cat.PackIDs() {
		p := cat.Packs[id]
		fmt.Fprintf(stdout, "  %-14s %s (%s)\n", tools.PackPrefix+id, p.Description, strings.Join(p.Tools, ", "))
	}
	fmt.Fprintln(stdout, "Single tools:")
	for _, id := range cat.ToolIDs() {
		tl := cat.Tools[id]
		fmt.Fprintf(stdout, "  %-14s %s\n", id, tl.Description)
	}
	return 0
}

type proxySummary struct {
	Allowed int64 `json:"allowed"`
	Blocked int64 `json:"blocked"`
	Failed  int64 `json:"failed"`
	Open    int64 `json:"open"`
}

type netStatus struct {
	NetworkMode     string        `json:"networkMode"`
	ConfigMode      string        `json:"configNetworkMode,omitempty"`
	Allow           []string      `json:"allow"`
	Proxy           *proxySummary `json:"proxy,omitempty"`
	RecentlyBlocked []box.Blocked `json:"recentlyBlocked"`
	LogAvailable    bool          `json:"logAvailable"`
}

func showNetJSON(ctx context.Context, r *box.Runner, t target) (netStatus, error) {
	s, err := r.GatewayStatus(ctx, t.name)
	if err != nil {
		return netStatus{}, err
	}
	var ps *proxySummary
	if s.Proxy != nil {
		ps = &proxySummary{Allowed: s.Proxy.Allowed, Blocked: s.Proxy.Blocked, Failed: s.Proxy.Failed, Open: s.Proxy.Open}
	}
	res := netStatus{
		NetworkMode:     s.Network.Mode,
		ConfigMode:      configMode(t),
		Allow:           nonNil(s.Network.Allow),
		Proxy:           ps,
		RecentlyBlocked: []box.Blocked{},
	}
	data, err := box.TailLog(box.LogFileFor(t.dirs.Box(t.name)), 1<<20)
	if err != nil {
		return res, nil
	}
	res.LogAvailable = true
	allowed := map[string]bool{}
	for _, h := range res.Allow {
		allowed[h] = true
	}
	for _, b := range box.RecentBlocked(data) {
		if allowed[b.Host] || len(res.RecentlyBlocked) >= 10 {
			continue
		}
		res.RecentlyBlocked = append(res.RecentlyBlocked, b)
	}
	return res, nil
}

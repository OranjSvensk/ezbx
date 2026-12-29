// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/OranjSvensk/ezbx/v2/catalog"
	"github.com/OranjSvensk/ezbx/v2/internal/box"
	"github.com/OranjSvensk/ezbx/v2/internal/config"
	"github.com/OranjSvensk/ezbx/v2/internal/paths"
	"github.com/OranjSvensk/ezbx/v2/internal/setup"
	"github.com/OranjSvensk/ezbx/v2/internal/tools"
)

func visitedFlags(fs *flag.FlagSet) map[string]bool {
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	return set
}

// runBoxUpdate edits only the explicitly passed settings of one box without
// touching [engine], [models], [gateway], or any other box in ezbx.toml.
func runBoxUpdate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("box update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgFlag := fs.String("config", "", "config file")
	boxFlag := fs.String("box", "", "box name (required when ezbx.toml has several)")
	planOnly := fs.Bool("plan", false, "show the changes without writing ezbx.toml")
	asJSON := fs.Bool("json", false, "print one JSON result")

	network := fs.String("network", "", "airgap, off, allow or on")
	var allow, addAllow, removeAllow, readonly, harnesses, toolItems listFlag
	clearAllow := fs.Bool("clear-allow", false, "clear the box's allowlist")
	clearReadOnly := fs.Bool("clear-readonly", false, "remove all read-only folders from this box")
	clearBoard := fs.Bool("clear-board", false, "remove the box's MCP board route")
	toolsSet := false
	fs.Var(&allow, "allow", "hosts for allow mode (repeatable or comma-separated)")
	fs.Var(&addAllow, "add-allow", "add hosts to the box's allowlist (repeatable or comma-separated)")
	fs.Var(&removeAllow, "remove-allow", "remove hosts from the box's allowlist (repeatable or comma-separated)")
	fs.Var(&readonly, "readonly", "read-only host folders (repeatable)")
	fs.Var(&harnesses, "harness", "harnesses, such as pi,hermes (repeatable or comma-separated)")
	fs.Func("tools", "tool packs and tools, such as pack:coding,ffmpeg, or none", func(s string) error {
		toolsSet = true
		if !strings.EqualFold(strings.TrimSpace(s), "none") {
			return toolItems.Set(s)
		}
		return nil
	})
	memory := fs.String("memory", "", "memory limit, such as 8g")
	cpus := fs.Float64("cpus", 0, "CPU limit (0 removes the limit)")
	pids := fs.Int("pids", 0, "process limit (at least 64)")
	boardURL := fs.String("board-url", "", "fixed host MCP endpoint for this box")
	boardKeyEnv := fs.String("board-key-env", "", "environment variable name holding the board token")
	boardKeyFile := fs.String("board-key-file", "", "private host file holding the board token")
	hermesAutoStart := fs.Bool("hermes-autostart", false, "start hermes gateway run automatically when the box starts")
	noHermesAutoStart := fs.Bool("no-hermes-autostart", false, "turn off automatic Hermes gateway startup")
	hermesDiscord := fs.Bool("hermes-discord", false, "install the pinned opt-in discord.py extra in the Hermes box image")
	noHermesDiscord := fs.Bool("no-hermes-discord", false, "do not install the opt-in discord.py extra in the Hermes box image")

	words, rest, err := parseInterleaved(fs, args)
	if err != nil {
		return 2
	}
	fail := func(boxName string, err error) int {
		if *asJSON {
			return writeResult(stdout, boxName, nil, err)
		}
		return report(stderr, err)
	}
	if len(words) > 0 || len(rest) > 0 {
		return fail(*boxFlag, usageError("Usage: ezbx box update [--box NAME] [--config FILE] [--network MODE] [--allow HOST | --add-allow HOST | --remove-allow HOST | --clear-allow]... [--harness LIST] [--tools LIST] [--memory 8g] [--cpus N] [--pids N] [--readonly FOLDER | --clear-readonly]... [--board-url URL (--board-key-env NAME | --board-key-file FILE) | --clear-board] [--plan] [--json]"))
	}
	dirs, err := paths.Default()
	if err != nil {
		return fail(*boxFlag, err)
	}
	cfgFile := dirs.ConfigFile(*cfgFlag, os.Getenv)
	cfg, err := config.Load(cfgFile)
	if err != nil {
		return fail(*boxFlag, err)
	}
	name := *boxFlag
	if name == "" {
		if name, err = cfg.Default(); err != nil {
			return fail("", usageError(err.Error()))
		}
	}
	if _, ok := cfg.Get(name); !ok {
		return fail(name, errNoBox(name, cfg.Names()))
	}
	set := visitedFlags(fs)
	old, _ := setup.FromConfigBox(cfg, name)
	a, _ := setup.FromConfigBox(cfg, name)
	home, _ := os.UserHomeDir()

	if set["network"] {
		if !config.NetworkMode(*network) {
			return fail(name, usageError(fmt.Sprintf("network %q: use airgap, off, allow or on", *network)))
		}
		a.Network = *network
		if a.Network != "allow" && !set["allow"] {
			a.Allow = nil
		}
	}
	if *clearAllow && (set["allow"] || set["add-allow"] || set["remove-allow"]) {
		return fail(name, usageError("--clear-allow cannot be combined with --allow, --add-allow or --remove-allow"))
	}
	if set["allow"] && (set["add-allow"] || set["remove-allow"]) {
		return fail(name, usageError("--allow cannot be combined with --add-allow or --remove-allow"))
	}
	if *clearAllow {
		a.Allow = nil
	} else if set["allow"] {
		if a.Network != "allow" {
			return fail(name, usageError("--allow needs network = allow"))
		}
		a.Allow = make([]string, 0, len(allow))
		for _, h := range allow {
			h = strings.ToLower(h)
			if !config.HostName(h) {
				return fail(name, usageError(fmt.Sprintf("allow %q: use a host name such as registry.npmjs.org or *.example.com", h)))
			}
			a.Allow = append(a.Allow, h)
		}
	} else if set["add-allow"] || set["remove-allow"] {
		if set["add-allow"] && a.Network != "allow" {
			return fail(name, usageError("--add-allow needs network = allow"))
		}
		drop := map[string]bool{}
		for _, h := range removeAllow {
			drop[strings.ToLower(h)] = true
		}
		next := make([]string, 0, len(a.Allow)+len(addAllow))
		for _, h := range a.Allow {
			lh := strings.ToLower(h)
			if !drop[lh] && !slices.Contains(next, lh) {
				next = append(next, lh)
			}
		}
		for _, h := range addAllow {
			lh := strings.ToLower(h)
			if !config.HostName(lh) {
				return fail(name, usageError(fmt.Sprintf("add-allow %q: use a host name such as registry.npmjs.org or *.example.com", h)))
			}
			if !slices.Contains(next, lh) {
				next = append(next, lh)
			}
		}
		a.Allow = next
	}
	if set["harness"] {
		known, err := verifiedHarnesses()
		if err != nil {
			return fail(name, err)
		}
		if len(harnesses) == 0 {
			return fail(name, usageError("a box needs at least one harness"))
		}
		for _, id := range harnesses {
			found := false
			for _, m := range known {
				if m.ID == id {
					found = true
					break
				}
			}
			if !found {
				return fail(name, usageError(fmt.Sprintf("unknown harness %q", id)))
			}
		}
		a.Harnesses = []string(harnesses)
	}
	if toolsSet {
		cat, err := tools.Load(catalog.FS)
		if err != nil {
			return fail(name, fmt.Errorf("internal error loading the tool catalogue: %w", err))
		}
		chosen := []string(toolItems)
		if chosen == nil {
			chosen = []string{}
		}
		if _, err := cat.Resolve(chosen, nil); err != nil {
			return fail(name, usageError(err.Error()))
		}
		a.Tools = chosen
	}
	if set["memory"] {
		m := strings.ToLower(*memory)
		if !config.MemoryValue(m) {
			return fail(name, usageError(fmt.Sprintf("memory %q: use a whole number and k, m or g, such as 8g", *memory)))
		}
		a.Memory = m
	}
	if set["cpus"] {
		if *cpus < 0 {
			return fail(name, usageError("cpus can't be negative"))
		}
		a.CPUs = *cpus
	}
	if set["pids"] {
		if *pids < 64 {
			return fail(name, usageError("pids must be at least 64"))
		}
		a.PIDs = *pids
	}
	if *clearReadOnly && set["readonly"] {
		return fail(name, usageError("--clear-readonly and --readonly cannot be used together"))
	}
	if *clearReadOnly {
		a.ReadOnly = nil
	} else if set["readonly"] {
		ws := filepath.Clean(paths.ExpandHome(a.Workspace, home))
		entries := make([]box.ReadOnlyEntry, 0, len(readonly))
		for _, p := range readonly {
			entry := box.ReadOnlyEntry{Path: p}
			cand := filepath.Clean(paths.ExpandHome(p, home))
			for _, prev := range a.ReadOnly {
				prevPath := filepath.Clean(paths.ExpandHome(prev.Path, home))
				if paths.Within(cand, prevPath) && paths.Within(prevPath, cand) {
					entry.Name = prev.Name
					entry.Mask = slices.Clone(prev.Mask)
					entry.Unmask = slices.Clone(prev.Unmask)
					break
				}
			}
			entries = append(entries, entry)
		}
		resolved, err := box.ResolveReadOnly(entries, ws, home, []string{dirs.Config, dirs.State}, systemDirs())
		if err != nil {
			return fail(name, usageError(err.Error()))
		}
		a.ReadOnly = make([]config.ReadOnly, 0, len(resolved))
		for _, r := range resolved {
			a.ReadOnly = append(a.ReadOnly, config.ReadOnly{Path: r.Path, Name: r.Name, Mask: r.Mask, Unmask: r.Unmask})
		}
	}
	boardFlagSet := set["board-url"] || set["board-key-env"] || set["board-key-file"]
	if *clearBoard && boardFlagSet {
		return fail(name, usageError("--clear-board cannot be combined with --board-* flags"))
	}
	if *clearBoard {
		a.Board = nil
	} else if boardFlagSet {
		nb := &config.Board{}
		if a.Board != nil {
			*nb = *a.Board
		}
		if set["board-url"] {
			nb.URL = *boardURL
		}
		if set["board-key-env"] {
			nb.KeyEnv = *boardKeyEnv
			if !set["board-key-file"] {
				nb.KeyFile = ""
			}
		}
		if set["board-key-file"] {
			nb.KeyFile = *boardKeyFile
			if !set["board-key-env"] {
				nb.KeyEnv = ""
			}
		}
		if err := nb.Check(); err != nil {
			return fail(name, usageError("board: "+err.Error()))
		}
		if nb.KeyFile != "" {
			ws := filepath.Clean(paths.ExpandHome(a.Workspace, home))
			resolved, err := box.ResolveBoardKeyFile(nb.KeyFile, home, ws, readOnlyPaths(a.ReadOnly))
			if err != nil {
				return fail(name, usageError("board: "+err.Error()))
			}
			nb.KeyFile = resolved
		}
		a.Board = nb
	}
	if *hermesAutoStart && *noHermesAutoStart {
		return fail(name, usageError("--hermes-autostart and --no-hermes-autostart cannot be used together"))
	}
	if *hermesDiscord && *noHermesDiscord {
		return fail(name, usageError("--hermes-discord and --no-hermes-discord cannot be used together"))
	}
	if *hermesAutoStart || *noHermesAutoStart || *hermesDiscord || *noHermesDiscord {
		var h config.Hermes
		if a.Hermes != nil {
			h = *a.Hermes
		}
		if *hermesAutoStart {
			h.AutoStart = true
		} else if *noHermesAutoStart {
			h.AutoStart = false
		}
		if *hermesDiscord {
			h.Discord = true
		} else if *noHermesDiscord {
			h.Discord = false
		}
		if h.AutoStart || h.Discord {
			a.Hermes = &h
		} else {
			a.Hermes = nil
		}
	}

	changes := diffAnswers(old, a)
	text := setup.ConfigText(a, time.Now())
	if _, err := config.Parse(text); err != nil {
		return fail(name, usageError(err.Error()))
	}
	changed := len(changes) > 0
	if !*planOnly && changed {
		if err := writeConfig(cfgFile, text); err != nil {
			return fail(name, err)
		}
	}
	if *asJSON {
		data := map[string]any{
			"configFile": cfgFile,
			"changed":    changed,
			"applied":    !*planOnly && changed,
			"changes":    nonNil(changes),
		}
		if *planOnly {
			data["preview"] = text
		} else {
			updated, _ := config.Parse(text)
			summary := summarizeConfig(updated, cfgFile, dirs, home, os.Getenv)
			for _, bs := range summary.Boxes {
				if bs.Name == name {
					data["box"] = bs
					break
				}
			}
		}
		return writeResult(stdout, name, data, nil)
	}
	if !changed {
		fmt.Fprintf(stdout, "No changes to box %q.\n", name)
		return 0
	}
	if *planOnly {
		fmt.Fprintf(stdout, "Planned changes for box %q in %s (not written):\n", name, cfgFile)
	} else {
		fmt.Fprintf(stdout, "Updated box %q in %s (the old file is kept as .previous):\n", name, cfgFile)
	}
	for _, c := range changes {
		fmt.Fprintln(stdout, "  "+c)
	}
	return 0
}

// runEngineSet updates only [engine] in ezbx.toml without touching any box,
// model override, or gateway setting. Changing --url clears key_env, host,
// and default_model unless explicitly provided in the same command.
func runEngineSet(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("engine set", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgFlag := fs.String("config", "", "config file")
	planOnly := fs.Bool("plan", false, "show the changes without writing ezbx.toml")
	asJSON := fs.Bool("json", false, "print one JSON result")

	urlFlag := fs.String("url", "", "model server address, such as http://127.0.0.1:1234")
	apiFlag := fs.String("api", "", "API kind: auto, openai, lmstudio or anthropic")
	keyEnvFlag := fs.String("key-env", "", "environment variable name holding the server key")
	hostFlag := fs.String("host", "", "Host header to send to the server")
	defaultModelFlag := fs.String("default-model", "", "model used when a request asks for \"default\"")
	clearKeyEnv := fs.Bool("clear-key-env", false, "remove key_env")
	clearHost := fs.Bool("clear-host", false, "remove host")
	clearDefaultModel := fs.Bool("clear-default-model", false, "remove default_model")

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
		return fail(usageError("Usage: ezbx engine set [--config FILE] [--url ADDRESS] [--api auto|openai|lmstudio|anthropic] [--key-env NAME | --clear-key-env] [--host HOST | --clear-host] [--default-model MODEL | --clear-default-model] [--plan] [--json]"))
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
	set := visitedFlags(fs)
	old := setup.FromConfig(cfg)
	a := setup.FromConfig(cfg)
	if set["url"] {
		if *urlFlag != "" && !strings.HasPrefix(*urlFlag, "http://") && !strings.HasPrefix(*urlFlag, "https://") {
			return fail(usageError("--url must start with http:// or https://"))
		}
		if strings.TrimRight(*urlFlag, "/") != strings.TrimRight(a.Engine.URL, "/") {
			// A new server address drops settings that belonged to the old one.
			a.Engine = config.Engine{API: a.Engine.API, URL: *urlFlag}
		} else {
			a.Engine.URL = *urlFlag
		}
	}
	if set["api"] {
		if _, err := apiKinds(*apiFlag); err != nil {
			return fail(usageError(err.Error()))
		}
		a.Engine.API = *apiFlag
	}
	if *clearKeyEnv && set["key-env"] {
		return fail(usageError("--clear-key-env and --key-env cannot be used together"))
	}
	if *clearKeyEnv {
		a.Engine.KeyEnv = ""
	} else if set["key-env"] {
		a.Engine.KeyEnv = *keyEnvFlag
	}
	if *clearHost && set["host"] {
		return fail(usageError("--clear-host and --host cannot be used together"))
	}
	if *clearHost {
		a.Engine.Host = ""
	} else if set["host"] {
		a.Engine.Host = *hostFlag
	}
	if *clearDefaultModel && set["default-model"] {
		return fail(usageError("--clear-default-model and --default-model cannot be used together"))
	}
	if *clearDefaultModel {
		a.Engine.DefaultModel = ""
	} else if set["default-model"] {
		a.Engine.DefaultModel = *defaultModelFlag
	}

	changes := diffAnswers(old, a)
	text := setup.ConfigText(a, time.Now())
	if _, err := config.Parse(text); err != nil {
		return fail(usageError(err.Error()))
	}
	changed := len(changes) > 0
	if !*planOnly && changed {
		if err := writeConfig(cfgFile, text); err != nil {
			return fail(err)
		}
	}
	if *asJSON {
		data := map[string]any{
			"configFile": cfgFile,
			"changed":    changed,
			"applied":    !*planOnly && changed,
			"changes":    nonNil(changes),
		}
		if *planOnly {
			data["preview"] = text
		} else {
			home, _ := os.UserHomeDir()
			updated, _ := config.Parse(text)
			data["engine"] = summarizeConfig(updated, cfgFile, dirs, home, os.Getenv).Engine
		}
		return writeResult(stdout, "", data, nil)
	}
	if !changed {
		fmt.Fprintln(stdout, "No changes to [engine].")
		return 0
	}
	if *planOnly {
		fmt.Fprintf(stdout, "Planned changes for [engine] in %s (not written):\n", cfgFile)
	} else {
		fmt.Fprintf(stdout, "Updated [engine] in %s (the old file is kept as .previous):\n", cfgFile)
	}
	for _, c := range changes {
		fmt.Fprintln(stdout, "  "+c)
	}
	return 0
}

// diffAnswers extends setup.Changes with the fields box update edits (cpus,
// pids, board) so --plan previews accurately reflect every change.
func diffAnswers(old, next setup.Answers) []string {
	out := setup.Changes(old, next)
	if old.CPUs != next.CPUs {
		out = append(out, fmt.Sprintf("%-10s %g -> %g", "cpus", old.CPUs, next.CPUs))
	}
	if old.PIDs != next.PIDs {
		out = append(out, fmt.Sprintf("%-10s %d -> %d", "pids", old.PIDs, next.PIDs))
	}
	boardText := func(b *config.Board) string {
		if b == nil {
			return "(not set)"
		}
		if b.KeyFile != "" {
			return b.URL + " (key_file=" + b.KeyFile + ")"
		}
		return b.URL + " (key_env=" + b.KeyEnv + ")"
	}
	if boardText(old.Board) != boardText(next.Board) {
		out = append(out, fmt.Sprintf("%-10s %s -> %s", "board", boardText(old.Board), boardText(next.Board)))
	}
	auto := func(h *config.Hermes) string {
		if h != nil && h.AutoStart {
			return "true"
		}
		return "false"
	}
	if auto(old.Hermes) != auto(next.Hermes) {
		out = append(out, fmt.Sprintf("%-10s %s -> %s", "hermes.auto_start", auto(old.Hermes), auto(next.Hermes)))
	}
	disc := func(h *config.Hermes) string {
		if h != nil && h.Discord {
			return "true"
		}
		return "false"
	}
	if disc(old.Hermes) != disc(next.Hermes) {
		out = append(out, fmt.Sprintf("%-10s %s -> %s", "hermes.discord", disc(old.Hermes), disc(next.Hermes)))
	}
	return out
}

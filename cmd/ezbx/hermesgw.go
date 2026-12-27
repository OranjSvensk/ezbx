// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/OranjSvensk/ezbx/v2/internal/box"
	"github.com/OranjSvensk/ezbx/v2/internal/doctor"
)

const hermesUsage = `Usage:
  ezbx hermes status [--box NAME] [--config FILE] [--json]
  ezbx hermes start [--box NAME] [--config FILE] [--clear-stale] [--json]
  ezbx hermes stop [--box NAME] [--config FILE] [--json]
  ezbx hermes restart [--box NAME] [--config FILE] [--clear-stale] [--json]
  ezbx hermes logs [--box NAME] [--config FILE] [--lines N] [--json]`

func runHermes(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, hermesUsage)
		return 2
	}
	verb := args[0]
	fs := flag.NewFlagSet("hermes "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgFlag := fs.String("config", "", "config file")
	boxFlag := fs.String("box", "", "box name")
	asJSON := fs.Bool("json", false, "print one JSON result")
	clearStale := fs.Bool("clear-stale", false, "clear stale gateway.pid/gateway.lock before starting")
	lines := fs.Int("lines", 50, "number of log lines to return")
	words, rest, err := parseInterleaved(fs, args[1:])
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
		return fail(*boxFlag, usageError(hermesUsage))
	}
	switch verb {
	case "status", "start", "stop", "restart", "logs":
	default:
		return fail(*boxFlag, usageError(hermesUsage))
	}
	if *lines < 1 || *lines > 500 {
		return fail(*boxFlag, usageError("--lines must be between 1 and 500"))
	}
	t, err := resolveBox(*cfgFlag, *boxFlag)
	if err != nil {
		return fail(*boxFlag, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	up, err := boxRunning(ctx, t.name)
	if err != nil {
		return fail(t.name, err)
	}
	if !up {
		return fail(t.name, box.ErrNotUp{Box: t.name, What: "the box container isn't running"})
	}
	boxContainer := box.NamesFor(t.name).Box

	switch verb {
	case "status":
		p, err := probeHermes(ctx, boxContainer)
		if err != nil {
			return fail(t.name, err)
		}
		if *asJSON {
			return writeResult(stdout, t.name, p, nil)
		}
		printHermesStatus(stdout, t.name, p)
		return 0
	case "logs":
		logText, err := readHermesLogs(ctx, boxContainer, *lines)
		if err != nil {
			return fail(t.name, err)
		}
		if *asJSON {
			return writeResult(stdout, t.name, map[string]any{"lines": *lines, "log": logText}, nil)
		}
		fmt.Fprint(stdout, logText)
		return 0
	case "stop":
		if err := stopHermesGateway(ctx, boxContainer); err != nil {
			return fail(t.name, err)
		}
		if *asJSON {
			p, _ := probeHermes(ctx, boxContainer)
			return writeResult(stdout, t.name, p, nil)
		}
		fmt.Fprintf(stdout, "Stopped Hermes gateway in box %q.\n", t.name)
		return 0
	case "start", "restart":
		if verb == "restart" {
			_ = stopHermesGateway(ctx, boxContainer)
		}
		p, err := probeHermes(ctx, boxContainer)
		if err != nil {
			return fail(t.name, err)
		}
		if p.ProcessRunning && verb == "start" {
			return fail(t.name, errors.New("Hermes gateway is already running; use ezbx hermes restart"))
		}
		if !p.DiscordImport {
			return fail(t.name, errors.New("discord.py is not importable in the Hermes Python runtime (install the pinned Hermes Discord extra, or run python3 -m pip install --user discord.py as agent inside the box)"))
		}
		if p.DiscordToken != "set" {
			return fail(t.name, fmt.Errorf("DISCORD_BOT_TOKEN is %s in ~/.hermes/.env inside the box", p.DiscordToken))
		}
		if p.State == "stale" && !*clearStale {
			return fail(t.name, errors.New("found stale gateway.pid or gateway.lock with no running process; pass --clear-stale to remove it and start"))
		}
		if err := startHermesGateway(ctx, boxContainer, *clearStale || verb == "restart"); err != nil {
			return fail(t.name, err)
		}
		p, _ = probeHermes(ctx, boxContainer)
		if *asJSON {
			return writeResult(stdout, t.name, p, nil)
		}
		fmt.Fprintf(stdout, "Started Hermes gateway in box %q (state: %s).\n", t.name, p.State)
		return 0
	}
	return 2
}

func probeHermes(ctx context.Context, container string) (doctor.HermesProbe, error) {
	out, err := dockerIn(ctx, nil, "exec", container, "sh", "-c", doctor.HermesProbeScript)
	if err != nil {
		return doctor.HermesProbe{}, fmt.Errorf("inspecting Hermes in %s: %w", container, err)
	}
	var p doctor.HermesProbe
	if err := json.Unmarshal(out, &p); err != nil {
		return doctor.HermesProbe{}, fmt.Errorf("unexpected Hermes status output: %w", err)
	}
	return p, nil
}

func readHermesLogs(ctx context.Context, container string, lines int) (string, error) {
	script := `for f in "$HOME/.hermes/gateway.log" "$HOME/.hermes/logs/gateway.log"; do [ -f "$f" ] && tail -n ` + strconv.Itoa(lines) + ` "$f" && exit 0; done; exit 0`
	out, err := dockerIn(ctx, nil, "exec", container, "sh", "-c", script)
	if err != nil {
		return "", fmt.Errorf("reading Hermes logs: %w", err)
	}
	return doctor.RedactLog(string(out)), nil
}

func stopHermesGateway(ctx context.Context, container string) error {
	script := `pidfile="$HOME/.hermes/gateway.pid"
if [ -f "$pidfile" ]; then
  pid=$(cat "$pidfile" 2>/dev/null || true)
  if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
    kill "$pid" 2>/dev/null || true
    i=0
    while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 10 ]; do sleep 0.2; i=$((i+1)); done
  fi
fi
rm -f "$HOME/.hermes/gateway.pid" "$HOME/.hermes/gateway.lock"
`
	_, err := dockerIn(ctx, nil, "exec", container, "sh", "-c", script)
	return err
}

func maybeAutoStartHermes(ctx context.Context, boxName, container string, stdout, stderr io.Writer) {
	p, err := probeHermes(ctx, container)
	if err != nil {
		fmt.Fprintf(stderr, "warning: couldn't check Hermes auto-start for box %q: %v\n", boxName, err)
		return
	}
	switch {
	case p.ProcessRunning:
		return
	case !p.DiscordImport:
		fmt.Fprintf(stderr, "warning: Hermes auto-start skipped in box %q: discord.py is not importable yet (install it, then run ezbx hermes start --box %s)\n", boxName, boxName)
		return
	case p.DiscordToken != "set":
		fmt.Fprintf(stderr, "warning: Hermes auto-start skipped in box %q: DISCORD_BOT_TOKEN is %s in ~/.hermes/.env\n", boxName, p.DiscordToken)
		return
	case p.State == "stale":
		fmt.Fprintf(stderr, "warning: Hermes auto-start skipped in box %q: stale gateway.pid/gateway.lock found (run ezbx hermes restart --clear-stale --box %s)\n", boxName, boxName)
		return
	}
	if err := startHermesGateway(ctx, container, false); err != nil {
		fmt.Fprintf(stderr, "warning: Hermes auto-start failed in box %q: %v\n", boxName, err)
		return
	}
	fmt.Fprintf(stdout, "started Hermes gateway in box %q\n", boxName)
}

func startHermesGateway(ctx context.Context, container string, clearStale bool) error {
	prefix := `mkdir -p "$HOME/.hermes" && `
	if clearStale {
		prefix += `rm -f "$HOME/.hermes/gateway.pid" "$HOME/.hermes/gateway.lock" && `
	}
	script := prefix + `nohup hermes gateway run >> "$HOME/.hermes/gateway.log" 2>&1 < /dev/null & echo $! > "$HOME/.hermes/gateway.pid"`
	_, err := dockerIn(ctx, nil, "exec", "-d", container, "sh", "-c", script)
	return err
}

func printHermesStatus(w io.Writer, boxName string, p doctor.HermesProbe) {
	fmt.Fprintf(w, "Hermes in box %q: %s\n", boxName, p.State)
	fmt.Fprintf(w, "  DISCORD_BOT_TOKEN:     %s\n", p.DiscordToken)
	fmt.Fprintf(w, "  DISCORD_ALLOWED_USERS: %s\n", p.AllowedUsers)
	fmt.Fprintf(w, "  discord.py importable: %t\n", p.DiscordImport)
	if p.SQLiteVersion != "" {
		fmt.Fprintf(w, "  SQLite version:        %s\n", p.SQLiteVersion)
	}
	if p.PID > 0 {
		fmt.Fprintf(w, "  gateway.pid:           %d (alive: %t)\n", p.PID, p.PIDAlive)
	}
	if p.Detail != "" {
		fmt.Fprintf(w, "  note:                  %s\n", p.Detail)
	}
}

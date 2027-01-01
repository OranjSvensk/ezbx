// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

// ezbx harness list|add|remove: which harnesses a box has, changed in
// ezbx.toml. The box image holds only its own harnesses, so a change takes
// effect after ezbx build, ezbx down and ezbx up.

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/OranjSvensk/ezbx/v2/harnesses"
	"github.com/OranjSvensk/ezbx/v2/internal/box"
	"github.com/OranjSvensk/ezbx/v2/internal/harness"
	"github.com/OranjSvensk/ezbx/v2/internal/setup"
)

const harnessUsage = `Usage:
  ezbx harness list [--box NAME] [--json]   the verified harnesses, and which the box has
  ezbx harness update --box NAME [--config FILE] [--rebuild] [--json]  build with bundled pins, without restarting
  ezbx harness updates [ID...] [--offline] [--json]                    compare verified pins with stable releases
  ezbx harness add ID... [--box NAME]        add harnesses to the box in ezbx.toml
  ezbx harness remove ID... [--box NAME]     take harnesses out (at least one stays)
Then: ezbx build --box NAME, ezbx down and ezbx up.`

// verifiedHarnesses are the harnesses a box may have, coding ones first.
func verifiedHarnesses() ([]harness.Manifest, error) {
	all, err := harness.LoadFS(harnesses.FS)
	if err != nil {
		return nil, fmt.Errorf("internal error loading harnesses: %w", err)
	}
	return onlyVerified(all), nil
}

// onlyVerified keeps the verified harnesses, coding ones first.
func onlyVerified(all []harness.Manifest) []harness.Manifest {
	var out []harness.Manifest
	for _, m := range all {
		if m.Verified.Status == "verified" {
			out = append(out, m)
		}
	}
	slices.SortStableFunc(out, func(a, b harness.Manifest) int {
		switch {
		case a.Kind == "coding" && b.Kind != "coding":
			return -1
		case a.Kind != "coding" && b.Kind == "coding":
			return 1
		}
		return 0
	})
	return out
}

// changeHarnesses adds or removes harness ids, keeping the list's order and
// refusing unknown ids and an empty result. changed is false when nothing
// would change.
func changeHarnesses(have []string, ids []string, add bool, known []harness.Manifest) (out []string, changed bool, err error) {
	if len(ids) == 0 {
		return nil, false, usageError("Name at least one harness, such as: ezbx harness add opencode")
	}
	out = slices.Clone(have)
	for _, id := range ids {
		if !slices.ContainsFunc(known, func(m harness.Manifest) bool { return m.ID == id }) {
			var names []string
			for _, m := range known {
				names = append(names, m.ID)
			}
			return nil, false, usageError(fmt.Sprintf("unknown harness %q (verified: %s)", id, strings.Join(names, ", ")))
		}
		i := slices.Index(out, id)
		switch {
		case add && i < 0:
			out, changed = append(out, id), true
		case !add && i >= 0:
			out, changed = slices.Delete(out, i, i+1), true
		}
	}
	if len(out) == 0 {
		return nil, false, usageError("a box needs at least one harness; add another before removing the last")
	}
	return out, changed, nil
}

func runHarness(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, harnessUsage)
		return 2
	}
	verb := args[0]
	if verb == "update" {
		fs := flag.NewFlagSet("harness update", flag.ContinueOnError)
		fs.SetOutput(stderr)
		boxFlag := fs.String("box", "", "box to update")
		configFile := fs.String("config", "", "config file")
		rebuild := fs.Bool("rebuild", false, "rebuild images from scratch without Docker layer cache")
		asJSON := fs.Bool("json", false, "print one JSON result; build output goes to stderr")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 || strings.TrimSpace(*boxFlag) == "" {
			errMsg := usageError("Usage: ezbx harness update --box NAME [--config FILE] [--rebuild] [--json]")
			if *asJSON {
				return writeResult(stdout, *boxFlag, nil, errMsg)
			}
			fmt.Fprintln(stderr, errMsg)
			return 2
		}
		buildArgs := []string{"--box=" + *boxFlag}
		if *configFile != "" {
			buildArgs = append(buildArgs, "--config="+*configFile)
		}
		if *rebuild {
			buildArgs = append(buildArgs, "--rebuild")
		}
		buildOut := stdout
		if *asJSON {
			buildOut = stderr
		}
		code := runBuild(buildArgs, buildOut, stderr)
		if *asJSON {
			if code != 0 {
				return writeResult(stdout, *boxFlag, nil, fmt.Errorf("failed to prepare harness update for box %q", *boxFlag))
			}
			t, err := resolveBox(*configFile, *boxFlag)
			if err != nil {
				return writeResult(stdout, *boxFlag, nil, err)
			}
			b, err := t.needBox()
			if err != nil {
				return writeResult(stdout, *boxFlag, nil, err)
			}
			known, _ := verifiedHarnesses()
			pins := map[string]string{}
			for _, id := range b.Harnesses {
				if m, ok := harness.Find(known, id); ok {
					pins[id] = m.Install.Version
				}
			}
			restartRequired := false
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if st, err := statusOf(ctx, &box.Runner{Docker: dockerIn}, t); err == nil && st.State != "stopped" && st.State != "missing" {
				restartRequired = true
			}
			return writeResult(stdout, *boxFlag, map[string]any{
				"prepared": true, "rebuild": *rebuild, "harnesses": b.Harnesses,
				"pins": pins, "restartRequired": restartRequired,
			}, nil)
		}
		if code == 0 {
			fmt.Fprintln(stdout, "Prepared the harness pins bundled with this ezbx version. Restart the box with ezbx down and ezbx up when ready.")
		}
		return code
	}
	if verb == "updates" {
		return runHarnessUpdates(args[1:], stdout, stderr, registryClient())
	}
	fs := flag.NewFlagSet("harness "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgFlag := fs.String("config", "", "config file")
	boxFlag := fs.String("box", "", "box name; needed when ezbx.toml has several")
	asJSON := fs.Bool("json", false, "list: print JSON")
	words, rest, err := parseInterleaved(fs, args[1:])
	if err != nil {
		return 2
	}
	if len(rest) > 0 || (verb == "list" && len(words) > 0) || (verb != "list" && verb != "add" && verb != "remove") {
		fmt.Fprintln(stderr, harnessUsage)
		return 2
	}
	t, err := resolveBox(*cfgFlag, *boxFlag)
	if err != nil {
		return report(stderr, err)
	}
	known, err := verifiedHarnesses()
	if err != nil {
		return report(stderr, err)
	}
	b, err := t.needBox()
	if err != nil {
		return report(stderr, err)
	}

	if verb == "list" {
		if *asJSON {
			type row struct {
				ID, Name, Kind string
				InBox          bool `json:"inBox"`
			}
			var rows []row
			for _, m := range known {
				rows = append(rows, row{m.ID, m.Name, m.Kind, slices.Contains(b.Harnesses, m.ID)})
			}
			out, _ := json.Marshal(rows)
			fmt.Fprintln(stdout, string(out))
			return 0
		}
		fmt.Fprintf(stdout, "Harnesses for box %q (* = in the box):\n", t.name)
		for _, m := range known {
			mark := " "
			if slices.Contains(b.Harnesses, m.ID) {
				mark = "*"
			}
			fmt.Fprintf(stdout, "  %s %-9s %-14s %s\n", mark, m.ID, m.Name, m.Kind)
		}
		return 0
	}

	list, changed, err := changeHarnesses(b.Harnesses, words, verb == "add", known)
	if err != nil {
		return report(stderr, err)
	}
	if !changed {
		fmt.Fprintf(stdout, "Nothing to change: box %q has harnesses %s.\n", t.name, strings.Join(b.Harnesses, ", "))
		return 0
	}
	a, _ := setup.FromConfigBox(t.cfg, t.name)
	a.Harnesses = list
	cfgFile := t.dirs.ConfigFile(*cfgFlag, os.Getenv)
	if err := writeConfig(cfgFile, setup.ConfigText(a, time.Now())); err != nil {
		return report(stderr, err)
	}
	fmt.Fprintf(stdout, "Box %q now has harnesses %s (in %s; the old file is kept as .previous).\n", t.name, strings.Join(list, ", "), cfgFile)
	fmt.Fprintf(stdout, "To use them: ezbx build --box %s, then ezbx down --box %s and ezbx up --box %s\n", t.name, t.name, t.name)
	return 0
}

// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/OranjSvensk/ezbx/v2"
	"github.com/OranjSvensk/ezbx/v2/catalog"
	"github.com/OranjSvensk/ezbx/v2/harnesses"
	"github.com/OranjSvensk/ezbx/v2/internal/box"
	"github.com/OranjSvensk/ezbx/v2/internal/config"
	"github.com/OranjSvensk/ezbx/v2/internal/harness"
	"github.com/OranjSvensk/ezbx/v2/internal/images"
	"github.com/OranjSvensk/ezbx/v2/internal/paths"
	"github.com/OranjSvensk/ezbx/v2/internal/pins"
	"github.com/OranjSvensk/ezbx/v2/internal/setup"
	"github.com/OranjSvensk/ezbx/v2/internal/tools"
)

// imageSpecs works out the two images a box needs, from the files carried
// in this program, the box's tools setting (nil means none chosen) and its
// harnesses (nil means every verified one, for a build without a config).
func imageSpecs(chosen, harnessIDs []string) (gw, bx images.Spec, err error) {
	return imageSpecsOpts(chosen, harnessIDs, images.BoxOptions{})
}

func imageSpecsForBox(b *config.Box) (gw, bx images.Spec, err error) {
	return imageSpecsForBoxState(b, "")
}

func imageSpecsForBoxState(b *config.Box, boxStateDir string) (gw, bx images.Spec, err error) {
	if b == nil {
		return imageSpecs(nil, nil)
	}
	return imageSpecsOptsState(b.Tools, b.Harnesses, images.BoxOptions{
		HermesDiscord: b.Hermes != nil && b.Hermes.Discord,
	}, boxStateDir)
}

func imageSpecsOpts(chosen, harnessIDs []string, opts images.BoxOptions) (gw, bx images.Spec, err error) {
	return imageSpecsOptsState(chosen, harnessIDs, opts, "")
}

func imageSpecsOptsState(chosen, harnessIDs []string, opts images.BoxOptions, boxStateDir string) (gw, bx images.Spec, err error) {
	all, err := harness.LoadFS(harnesses.FS)
	if err != nil {
		return gw, bx, fmt.Errorf("internal error loading harnesses: %w", err)
	}
	var hs []harness.Manifest
	if harnessIDs == nil {
		// A harness that always needs an account is left out: with no config
		// there is none for it to use.
		for _, m := range all {
			if m.Verified.Status == "verified" && (m.Account == nil || !m.Account.Required) {
				hs = append(hs, m)
			}
		}
	}
	for _, id := range harnessIDs {
		m, ok := harness.Find(all, id)
		if !ok {
			return gw, bx, fmt.Errorf("unknown harness %q", id)
		}
		hs = append(hs, m)
	}
	cat, err := tools.Load(catalog.FS)
	if err != nil {
		return gw, bx, fmt.Errorf("internal error loading the tool catalogue: %w", err)
	}
	if gw, err = images.Gateway(ezbx.Source); err != nil {
		return gw, bx, err
	}
	boxSrc, _, err := pins.OverlayFS(ezbx.Source, boxStateDir)
	if err != nil {
		return gw, bx, fmt.Errorf("box image pins: %w", err)
	}
	if bx, err = images.BoxWithOptions(boxSrc, hs, cat, chosen, opts); err != nil {
		return gw, bx, fmt.Errorf("box image: %w", err)
	}
	return gw, bx, nil
}

func planImage(s images.Spec) box.Image { return box.Image{Tag: s.Tag(), Inputs: s.Inputs} }

func imageRunner(stdout io.Writer) *images.Runner {
	return &images.Runner{Docker: dockerIn, Stream: dockerStream(stdout), Out: stdout, ExtraCA: os.Getenv(images.ExtraCAEnv)}
}

// runBuild builds the images the config needs, if they aren't built yet,
// and records what it built in images.json next to the config.
func runBuild(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgFlag := fs.String("config", "", "config file; its tools setting decides what goes into the box image")
	prune := fs.Bool("prune", false, "then remove ezbx's older images, keeping the current ones and the ones before them")
	rebuild := fs.Bool("rebuild", false, "rebuild images from scratch without Docker layer cache")
	boxFlag := fs.String("box", "", "build only this box's image (default: every box in ezbx.toml)")
	yes := fs.Bool("yes", false, "with --prune, remove without asking")
	words, _, err := parseInterleaved(fs, args)
	if err != nil {
		return 2
	}
	if len(words) != 0 {
		fmt.Fprintln(stderr, "Usage: ezbx build [--box NAME] [--config FILE] [--rebuild] [--prune [--yes]]")
		return 2
	}
	dirs, err := paths.Default()
	if err != nil {
		return report(stderr, err)
	}
	cfgFile := dirs.ConfigFile(*cfgFlag, os.Getenv)
	var cfg *config.Config
	switch c, err := config.Load(cfgFile); {
	case err == nil:
		cfg = c
		fmt.Fprintln(stdout, "config:", cfgFile)
	case *boxFlag != "":
		return report(stderr, err)
	case *cfgFlag == "" && os.Getenv("EZBX_CONFIG") == "" && errors.Is(statErr(cfgFile), os.ErrNotExist):
		fmt.Fprintln(stdout, "No config yet, so the box image gets every verified harness that works with a local model, and only their own tools. Run ezbx init to choose.")
	default:
		return report(stderr, err)
	}
	build, current, err := buildSetsWithDirs(cfg, dirs, *boxFlag)
	if err != nil {
		return report(stderr, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Minute)
	defer cancel()
	r := &box.Runner{Docker: dockerIn, Out: stdout}
	if err := r.CheckDocker(ctx); err != nil {
		return report(stderr, err)
	}
	if *rebuild {
		if err := rebuildImages(ctx, dirs, stdout, build...); err != nil {
			return report(stderr, err)
		}
	} else if err := buildImages(ctx, dirs, stdout, build...); err != nil {
		return report(stderr, err)
	}
	if *prune {
		return pruneImages(ctx, dirs, stdout, stderr, *yes, current...)
	}
	return 0
}

// buildSets works out which images ezbx build builds (the gateway and every
// box's image, or only the named box's) and which are current, the ones
// --prune keeps: the gateway's and every box's, even when only one box was
// built, so pruning never removes another box's image. Without a config
// (cfg nil) the box image gets every verified harness.
func buildSets(cfg *config.Config, only string) (build, current []images.Spec, err error) {
	return buildSetsWithDirs(cfg, paths.Dirs{}, only)
}

func buildSetsWithDirs(cfg *config.Config, dirs paths.Dirs, only string) (build, current []images.Spec, err error) {
	type namedBox struct {
		name string
		box  config.Box
	}
	boxes := []namedBox{{}}
	if cfg != nil {
		boxes = nil
		if only != "" {
			b, ok := cfg.Get(only)
			if !ok {
				return nil, nil, fmt.Errorf("box %q isn't in ezbx.toml (it has %s)", only, strings.Join(cfg.Names(), ", "))
			}
			boxes = append(boxes, namedBox{name: only, box: *b}) // first, so build can be cut from the front
		}
		for _, n := range cfg.Names() {
			b, _ := cfg.Get(n)
			boxes = append(boxes, namedBox{name: n, box: *b})
		}
	}
	seen := map[string]bool{}
	for i, nb := range boxes {
		stateDir := ""
		if nb.name != "" && dirs.State != "" {
			stateDir = dirs.Box(nb.name)
		}
		gw, bx, err := imageSpecsForBoxState(&nb.box, stateDir)
		if err != nil {
			return nil, nil, err
		}
		for _, s := range []images.Spec{gw, bx} {
			if !seen[s.Tag()] {
				seen[s.Tag()] = true
				current = append(current, s)
			}
		}
		if i == 0 && only != "" {
			build = slices.Clone(current)
		}
	}
	if only == "" {
		build = current
	}
	return build, current, nil
}

// buildImages builds each image that isn't built yet and records it.
func buildImages(ctx context.Context, dirs paths.Dirs, stdout io.Writer, specs ...images.Spec) error {
	return buildImagesWith(ctx, dirs, stdout, false, specs...)
}

// rebuildImages builds every layer again, even of images that are built,
// for ezbx reset --rebuild.
func rebuildImages(ctx context.Context, dirs paths.Dirs, stdout io.Writer, specs ...images.Spec) error {
	return buildImagesWith(ctx, dirs, stdout, true, specs...)
}

func buildImagesWith(ctx context.Context, dirs paths.Dirs, stdout io.Writer, again bool, specs ...images.Spec) error {
	arch, err := dockerArch(ctx)
	if err != nil {
		return err
	}
	if err := checkArch(arch, specs); err != nil {
		return err
	}
	ir := imageRunner(stdout)
	ir.NoCache = again
	file := images.RecordFile(dirs.Config)
	rec, err := images.ReadRecord(file)
	if err != nil {
		return err
	}
	for _, s := range specs {
		err := ir.Check(ctx, s)
		var missing images.ErrNotBuilt
		switch {
		case err == nil && again:
		case err == nil:
			fmt.Fprintf(stdout, "%s is built already (%s image)\n", s.Tag(), s.Kind)
			if b, ok := rec.Lookup(s); !ok || b.Tag != s.Tag() {
				// Built by an earlier run that didn't get to record it.
				if b, err := ir.Observe(ctx, s); err == nil {
					rec.Put(s.Kind, b)
				}
			}
			continue
		case !errors.As(err, &missing):
			return err
		}
		b, err := ir.Build(ctx, s)
		if err != nil {
			return err
		}
		rec.Put(s.Kind, b)
		if err := rec.Write(file); err != nil {
			return fmt.Errorf("the image is built, but recording it in %s failed: %w", file, err)
		}
		fmt.Fprintf(stdout, "built %s\n", s.Tag())
		if s.Kind == "box" {
			fmt.Fprintf(stdout, "  harnesses: %s\n  tools: %s\n", harnessLine(s.Harnesses), toolsLine(s.Tools.Chosen))
		}
	}
	if err := rec.Write(file); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "recorded in", file)
	return nil
}

func harnessLine(hs []harness.Manifest) string {
	var ids []string
	for _, m := range hs {
		ids = append(ids, m.ID)
	}
	return strings.Join(ids, ", ")
}

func toolsLine(ids []string) string {
	if len(ids) == 0 {
		return "none"
	}
	return strings.Join(ids, ", ")
}

// pruneImages removes ezbx's older gateway and box images after asking.
// The current images and the ones they replaced are kept, and so is any
// image a container uses, running or stopped.
func pruneImages(ctx context.Context, dirs paths.Dirs, stdout, stderr io.Writer, yes bool, current ...images.Spec) int {
	rec, err := images.ReadRecord(images.RecordFile(dirs.Config))
	if err != nil {
		return report(stderr, err)
	}
	ir := imageRunner(stdout)
	old, inUse, err := ir.Old(ctx, rec.Keep(current...))
	if err != nil {
		return report(stderr, err)
	}
	for _, t := range inUse {
		fmt.Fprintf(stdout, "kept %s: a container uses it (ezbx down first to remove it)\n", t)
	}
	if len(old) == 0 {
		fmt.Fprintln(stdout, "No older ezbx images to remove.")
		return 0
	}
	fmt.Fprintln(stdout, "\nOlder ezbx images (the current ones and the ones before them are kept):")
	for _, t := range old {
		fmt.Fprintln(stdout, "  "+t)
	}
	if !yes {
		p := &setup.Prompter{In: bufio.NewReader(stdin), Out: stdout}
		ok, err := p.YesNo(fmt.Sprintf("Remove these %d image(s)?", len(old)), false)
		if err != nil {
			return report(stderr, err)
		}
		if !ok {
			fmt.Fprintln(stdout, "Nothing was removed.")
			return 0
		}
	}
	failed := 0
	for _, t := range old {
		if err := ir.Remove(ctx, t); err != nil {
			fmt.Fprintf(stderr, "kept %s: %v\n", t, firstLine(err))
			failed++
			continue
		}
		fmt.Fprintln(stdout, "removed", t)
	}
	if failed > 0 {
		fmt.Fprintln(stderr, "Some images were kept (see above).")
		return 1
	}
	return 0
}

// firstLine keeps the first line of an error, which for docker is the
// message without its usage text.
func firstLine(err error) string {
	s, _, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")
	return s
}

func statErr(file string) error {
	_, err := os.Stat(file)
	return err
}

// dockerStream runs a long docker command with its output going straight to
// the person's terminal, and the build context on standard input.
func dockerStream(out io.Writer) func(ctx context.Context, stdin []byte, args ...string) error {
	return func(ctx context.Context, stdin []byte, args ...string) error {
		cmd := exec.CommandContext(ctx, "docker", args...)
		cmd.Stdin = bytes.NewReader(stdin)
		cmd.Stdout, cmd.Stderr = out, out
		return cmd.Run()
	}
}

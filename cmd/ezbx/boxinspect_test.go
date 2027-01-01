// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/OranjSvensk/ezbx/v2/internal/box"
	"github.com/OranjSvensk/ezbx/v2/internal/paths"
)

func TestParseDockerSize(t *testing.T) {
	cases := map[string]int64{
		"0B":             0,
		"1.5KB":          1500,
		"2MiB":           2 * 1024 * 1024,
		"12.5MB (100%)":  12500000,
		"1GB":            1000000000,
		"N/A":            -1,
		"":               -1,
		"unknown-format": -1,
	}
	for raw, want := range cases {
		if got := parseDockerSize(raw); got != want {
			t.Errorf("parseDockerSize(%q) = %d, want %d", raw, got, want)
		}
	}
}

func TestListAndInspectBoxWithFakeDocker(t *testing.T) {
	cfg := cfgWith(t, `["claude"]`)
	want, _ := expectedImages(target{name: "t", cfg: cfg})
	bxTag, bxInputs := want["box"].Tag, want["box"].Inputs
	names := box.NamesFor("t")

	docker := func(_ context.Context, _ []byte, args ...string) ([]byte, error) {
		switch {
		case args[0] == "version":
			return []byte("29.10.1"), nil
		case args[0] == "container" && args[1] == "ls" && args[3] == "--filter" && strings.HasPrefix(args[4], "label="):
			return []byte(names.Box + "|t|" + bxTag + "|running|\n" + names.Gateway + "|t|ezbx-gateway:g|running|\nezbx-orphan-box|orphan|ezbx-box:old|exited|\n"), nil
		case args[0] == "container" && args[1] == "ls":
			joined := strings.Join(args, " ")
			hasBox := strings.Contains(joined, `ezbx.box`)
			for _, a := range args {
				if strings.HasPrefix(a, "name=") {
					targetName := strings.TrimPrefix(a, "name=")
					if targetName == names.Box || targetName == names.Gateway {
						if hasBox {
							return []byte(targetName + "|true|t\n"), nil
						}
						return []byte(targetName + "|true\n"), nil
					}
					if targetName == "ezbx-orphan-box" {
						if hasBox {
							return []byte("ezbx-orphan-box|true|orphan\n"), nil
						}
						return []byte("ezbx-orphan-box|true\n"), nil
					}
					return []byte(""), nil
				}
			}
			return []byte(names.Box + "|" + bxTag + "\n" + names.Gateway + "|ezbx-gateway:g\nezbx-orphan-box|ezbx-box:old\n"), nil
		case args[0] == "container" && args[1] == "inspect":
			name := args[len(args)-1]
			full := "false||ezbx-box:old"
			if name == names.Gateway {
				full = "true|healthy|ezbx-gateway:g"
			} else if name == names.Box {
				full = "true||" + bxTag
			}
			if strings.Contains(strings.Join(args, " "), "Health") {
				return []byte(full), nil
			}
			return []byte(strings.SplitN(full, "|", 2)[0]), nil
		case args[0] == "exec" && len(args) >= 5 && args[len(args)-1] == "--version":
			return []byte("2.1.330 (Claude Code)\n"), nil
		case args[0] == "exec":
			b, _ := json.Marshal(map[string]any{"engine": "openai", "network": map[string]any{"mode": "off", "allow": []string{}}})
			return b, nil
		case args[0] == "network" && args[1] == "ls":
			if strings.HasPrefix(args[3], "label=") {
				return []byte(names.Inside + "|t\n"), nil
			}
			return []byte(""), nil
		case args[0] == "volume" && args[1] == "ls":
			if strings.HasPrefix(args[3], "label=") {
				return []byte(names.Home + "|t\nezbx-orphan-home|orphan\n"), nil
			}
			if strings.Contains(strings.Join(args, " "), "name="+names.Home) {
				return []byte(names.Home + "|true|t\n"), nil
			}
			return []byte(""), nil
		case args[0] == "image" && args[1] == "ls":
			return []byte("img123|" + bxTag + "|2.1GB\n"), nil
		case args[0] == "image" && args[1] == "inspect":
			return []byte("sha256:img123full|box|claude|" + bxInputs + "\n"), nil
		case args[0] == "system" && args[1] == "df" && args[2] == "-v":
			return []byte(`{"Volumes":[{"Name":"` + names.Home + `","Size":"42.5MB"}]}`), nil
		case args[0] == "system" && args[1] == "df":
			return []byte("{\"Type\":\"Build Cache\",\"Size\":\"1.2GB\",\"Reclaimable\":\"800MB (66%)\"}\n"), nil
		}
		return []byte(""), nil
	}

	r := &box.Runner{Docker: docker}
	dirs := paths.Dirs{Config: t.TempDir(), State: t.TempDir()}

	entries, err := listBoxes(context.Background(), r, cfg, dirs)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name != "orphan" || entries[0].Configured || entries[1].Name != "t" || !entries[1].Configured || entries[1].State != "running" {
		t.Fatalf("unexpected box list: %+v", entries)
	}

	rep, err := inspectBox(context.Background(), r, target{name: "t", cfg: cfg, dirs: dirs}, true)
	if err != nil {
		t.Fatal(err)
	}
	if rep.State != "running" || rep.RenameSupported || rep.Storage.VolumeSize != "42.5MB" || rep.Storage.BuildCacheSize != "1.2GB" {
		t.Fatalf("unexpected inspect report: %+v", rep)
	}
	if len(rep.InstalledHarnesses) != 1 || rep.InstalledHarnesses[0].InstalledVersion != "2.1.330" || rep.InstalledHarnesses[0].VersionSource != "container_probe" {
		t.Fatalf("unexpected harness probe: %+v", rep.InstalledHarnesses)
	}
}

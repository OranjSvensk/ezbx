<!--
Copyright (c) 2026 Ryan Ven
SPDX-License-Identifier: Apache-2.0
-->

# ezbx Desktop (Wails GUI)

A standalone Wails v2 desktop app (`gui/go.mod`) that drives the `ezbx` CLI over its `contractVersion: 1` JSON interface. Keeping it in its own Go module keeps the core `ezbx` CLI and `scratch` gateway container build zero-dependency.

## Included screens

- **Overview:** independent status cards for **Box**, **Model Engine**, **Gateway & Network**, **Board Bridge**, and **Hermes Discord** (with auto-start toggle, start/stop/restart, and redacted log tail), plus a live event stream.
- **New Sandbox wizard:** guided setup with live local model detection, starter profiles, harnesses and tool packs, OS folder/file pickers (clearly distinguishing board keys from bot tokens), and plan review.
- **Network & Settings:** live `airgap`/`off`/`allow`/`on` switch, blocked-host approval, and independent **Engine** and **Box** editors with `--plan` diff preview.
- **Doctor:** grouped checks for Docker, Engine, Board route (host listener vs. gateway probe), Box, Hermes & Discord, and Workspace & Git hygiene.
- **Undo & Snapshots:** take manual snapshots, inspect unified diffs, and rewind safely.

## Development

Build the `ezbx` CLI in the repo root (or put it on your `PATH`), then from `gui/`:

```sh
wails dev
```

To build a desktop binary:

```sh
wails build
```

To run checks without opening a window:

```sh
npm --prefix frontend run build
go test ./...
go vet ./...
```

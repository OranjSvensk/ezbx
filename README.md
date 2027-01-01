<!--
Copyright (c) 2026 Ryan Ven
SPDX-License-Identifier: Apache-2.0
-->

<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/v2/wordmark-dark.svg">
    <img src="assets/v2/wordmark-light.svg" alt="ezbx" width="218" height="84">
  </picture>
</h1>

**Boxed-up local AI agents.**

ezbx is a one-command setup for running AI coding and agent tools inside a sandboxed container, while the model itself keeps running on your own machine.

**[v2.1.0](https://github.com/OranjSvensk/ezbx/releases/tag/v2.1.0)** adds Google's Antigravity CLI (`agy`) with your own Google account, building on **[v2.0.0](https://github.com/OranjSvensk/ezbx/releases/tag/v2.0.0)**'s standalone Wails desktop GUI, Hermes Discord controls, account sign-in for Claude Code and Codex, and host-side Git hygiene checks. The core CLI keeps zero third-party Go dependencies and stays `contractVersion: 1` compatible.

## Get started

Install Docker Engine 28 or later. Start your local model server if you plan to use a local model, or configure a supported harness to use your own account instead ([how to](docs/getting-started.md#using-your-own-account)). [Download the v2.1.0 CLI](https://github.com/OranjSvensk/ezbx/releases/tag/v2.1.0) for Windows, Linux or macOS on amd64 or arm64. Check the archive against `checksums.txt` and put the executable on your `PATH`.

The release archives contain the CLI, not the desktop application. To use the Wails GUI, build it from source using the [desktop instructions below](#desktop-gui).

To build the CLI from the tagged source instead, check out `v2.1.0` and run `go build ./cmd/ezbx` with Go 1.27 or later.

```sh
ezbx --version
ezbx init                 # review the plan, build and start your first box
ezbx shell pi             # open Pi if you selected it during setup
```

On Windows, [Scoop](https://github.com/OranjSvensk/scoop-bucket/blob/main/bucket/ezbx.json) follows its own update schedule. Check the bucket version before installing. The [WinGet submission](https://github.com/microsoft/winget-pkgs/pull/501105) is awaiting review.

```powershell
scoop bucket add ezbx https://github.com/OranjSvensk/scoop-bucket
scoop install ezbx
```

See the [setup guide](docs/getting-started.md), [example configuration](ezbx.toml.example) and [wiki](https://github.com/OranjSvensk/ezbx/wiki) for a walkthrough.

## The idea

- **The model stays on your machine.** Whatever program serves your model keeps full access to your GPU and models. ezbx works with any server that offers an OpenAI- or Anthropic-compatible API (with better model facts from LM Studio's own API), so there is no list of supported engines.
- **You choose the workspace.** Agents run in a container and can only write to folders you choose.
- **One stable address between them.** A small gateway lets the box talk to your model server, so moving to another server or port doesn't mean reconfiguring every tool.
- **You choose the harnesses.** Pick from Pi, OpenCode, oh-my-pi, Codex CLI, Claude Code, Hermes Agent and OpenClaw, in any combination. The Antigravity CLI works too, with your own Google account. Each one's install method is verified and pinned in `ezbx.lock`.
- **Network on or off.** Choose `airgap` to block model and internet access, `off` for the local model, `allow` for approved hosts or `on` for public internet access.
- **Root stays with you.** The agent runs as an unprivileged user. Admin access is reserved for the human.

## What works today

| Area | What you get |
|---|---|
| Setup | `ezbx init` finds the model server, asks the questions (or takes a starter profile, [docs/profiles.md](docs/profiles.md)), writes `ezbx.toml` and shows the plan first |
| Images | `ezbx build` builds from pinned versions in `ezbx.lock`, with the tool packs you chose ([docs/build.md](docs/build.md)) |
| The box | `ezbx up` / `down`, `ezbx shell [harness]`, `ezbx harness add\|remove\|list` |
| Model servers | Any server with an OpenAI- or Anthropic-compatible API, or LM Studio's own (`openai`, `anthropic`, `lmstudio`; [docs/engine-adapters.md](docs/engine-adapters.md)); `ezbx engine detect` / `use`. All seven harnesses [select the `default` alias](docs/getting-started.md#choosing-the-default-model) when a default model is configured. |
| Desktop GUI | Source-built standalone Wails v2 app in [`gui/`](gui/README.md) with Overview cards, New Sandbox wizard, Network & Settings, Doctor, Undo & Snapshots, Windows system tray, managed board bridge sidecar, and Windows Credential Manager board keys |
| Your own account | `account = ["claude"]`, `["codex"]`, or `["agy"]` lets Claude Code, Codex or the Antigravity CLI use your own account in a box, with no model server needed ([how to](docs/getting-started.md#using-your-own-account)) |
| Hermes & Discord | `ezbx hermes status\|start\|stop\|restart\|logs --json`, `[box.<name>.hermes] auto_start = true`, opt-in `discord = true` (`requirements-discord.lock`), and Discord checks in `ezbx doctor` |
| Network | `ezbx net airgap\|off\|allow\|on` switches modes. Use `ezbx net allow HOST` to approve a host. |
| Read-only folders | Host folders the agent may read at `/readonly/<name>`, with secret files masked ([docs/readonly.md](docs/readonly.md)) |
| Undo | `ezbx snapshot` / `review` / `rewind`; `ezbx shell` takes a snapshot first ([docs/snapshots.md](docs/snapshots.md)) |
| For the human | `ezbx admin shell` (a separate root container), `ezbx reset` (with a backup), `ezbx destroy` (scoped previews including `--containers-only` and `--plan-id` revalidation; never the workspace), `ezbx box list` / `inspect` (storage and version inspection), `ezbx doctor` including host-side Git hygiene checks ([docs/admin.md](docs/admin.md)) |
| Several boxes | `[box.<name>]` sections in one `ezbx.toml`, sharing the model server; `--box NAME` |
| For other programs | `ezbx version --json`, `create`, `start`, `exec`, `status`, `stop`, `destroy --json`, and `ezbx events --jsonl` for live events and recent replay. ([docs/runtime-contract.md](docs/runtime-contract.md)) |
| Local MCP board | An optional per-box route through the [gateway](docs/gateway.md) keeps the board key out of the box. |
| Logging | The gateway logs every request without its content ([docs/gateway.md](docs/gateway.md)), with token counts and rotation at 10 MB |
| Model requests at once | Optional `[gateway] max_model_requests` per box; the rest wait their turn ([docs/gateway.md](docs/gateway.md#8a-model-requests-at-once)) |

### Where it runs

| Platform | State |
|---|---|
| Windows 11 + Docker Desktop (Engine 28+) | All seven harnesses tested. Hermes structured chat verified through the gateway with a real local model |
| Ubuntu 24.04 and 26.04 `amd64` + local Docker Engine | CI pilot with text completions for all seven harnesses and a fake model server ([setup and limits](docs/getting-started.md#native-linux-pilot)) |
| Ubuntu 24.04 `arm64` + local Docker Engine | CI pilot with text completions for all seven harnesses and a fake model server |
| Other Linux setups, macOS | Experimental builds ([threat model](docs/threat-model.md)) |

## Desktop GUI

The ezbx source includes a standalone Wails v2 React + TypeScript desktop app in [`gui/`](gui/README.md) with its own `gui/go.mod`, driving the CLI over `contractVersion: 1` JSON so the core CLI and gateway stay zero-dependency.

> Screenshots below show sanitized demo data. Antigravity CLI (`agy`) boxes are not listed in the GUI yet—set those up from the CLI (`account = ["agy"]`, `network = "allow"`).

### Run the GUI from source

Build the `ezbx` CLI (or put a release binary on your `PATH`), then launch or package the desktop app from `gui/`:

```sh
# 1. Build the CLI binary in the repo root (optional if ezbx is already on PATH)
go build -o ezbx.exe ./cmd/ezbx   # omit .exe on Linux/macOS

# 2. Run in development mode or build a desktop executable
cd gui
wails dev                         # live dev window
wails build                       # outputs gui/build/bin/ezbx-desktop(.exe)
```

On Windows, closing the window hides ezbx to the system tray (right-click or left-click the tray icon to restore or quit).

### Screens & how to use them

- **Overview:** 5 independent status cards for **Box**, **Model Engine**, **Gateway & Network** (with the live `airgap`/`off`/`allow`/`on` mode switch), **Board Bridge** (start/stop/restart host sidecar + redacted logs), and **Hermes Discord** (`auto_start` toggle, start/stop/restart, redacted logs), plus the live `ezbx events --jsonl` stream and image build trigger.

![ezbx desktop Overview screen](docs/images/gui/overview.png)

- **New Sandbox:** 5-step guided wizard (**Model → Profile → Harnesses & Tools → Folders & Board → Review**) with live local engine detection, starter profiles (`offline`, `hermes-discord`, `mcp-worker`, `web-dev`, etc.), OS folder/file pickers, and clear separation between host board keys and `.env` bot tokens.

![ezbx desktop New Sandbox wizard](docs/images/gui/wizard.png)

- **Network & Settings:** approve or remove allowed hosts (including one-click approval for recently blocked hosts), edit **Engine** and **Box** settings independently with `--plan` diff previews, configure the background **Host Board Bridge Sidecar**, run **Harness Updates**, and manage board keys in **Windows Credential Manager** (**Save Key**, **Sync to key_file**, **Delete Key** — secrets are never echoed to JS or logs).

![ezbx desktop Network and Settings screen](docs/images/gui/settings.png)

- **Doctor:** grouped checks for Docker, Engine, Board route (host listener vs. gateway mount), Hermes & Discord (missing `discord.py` warns when no bot token is set), Workspace & Git hygiene (with a one-click repo-local `core.autocrlf = false` button on CRLF warnings), and inside-box isolation tests.

![ezbx desktop Doctor screen](docs/images/gui/doctor.png)

- **Undo & Snapshots:** take manual snapshots, inspect unified diffs before touching files on your host, and rewind safely.

![ezbx desktop Undo and Snapshots screen](docs/images/gui/snapshots.png)

## Update a box

Use `ezbx harness updates` to compare the versions bundled in your ezbx executable with upstream releases. This check contacts npm and GitHub and leaves your boxes alone. It cannot tell you which versions are running inside an older image.

```sh
ezbx harness updates
ezbx harness updates hermes codex --json
```

After upgrading ezbx, replace `NAME` with your box name. The singular `update` command builds or reuses images with the reviewed versions bundled in that release for **all selected harnesses**. It never installs a version straight from the report.

```sh
ezbx harness update --box NAME
# Finish active sessions before switching images.
ezbx down --box NAME
ezbx up --box NAME
```

See [how harness updates are reviewed](docs/harness-updates.md) and the [pinned versions](ezbx.lock).

## Stream a Hermes reply

In a running box with Hermes selected and a local model available, try the following command.

```sh
ezbx exec --box NAME -- hermes chat --format stream-json --max-turns 1 --ignore-rules -q "Say hi"
```

Hermes writes one JSON record per line. Look for a `system` record with subtype `init`, streamed `text` records and a final `result` with `exit_code` 0 on success. These are Hermes records. For box activity and gateway events, see the [ezbx runtime contract](docs/runtime-contract.md).

## Release highlights

Full cleanup checks the contents of saved state, including backups, against the reviewed plan. If those files change, preview again. Large snapshots can take longer to check. Before release, verify the packaged build with a disposable live Docker box.

To rehearse a release, run **Release** manually in GitHub Actions and enter a candidate version such as `v2.2.0`. It builds the archives, checks the hashes and tests the Linux package without publishing. Only a version tag push triggers publication.

- [v2.2.0](docs/releases/v2.2.0.md) adds scoped cleanup previews with `--plan` / `--plan-id`, `ezbx.box` ownership checks, `ezbx box list` / `inspect`, `ezbx build --rebuild`, `ezbx harness update --rebuild --json`, `ezbx harness updates --offline`, and Google Antigravity update discovery.
- [v2.1.0](docs/releases/v2.1.0.md) adds the Antigravity CLI with your own Google account.
- [v2.0.0](docs/releases/v2.0.0.md) adds the standalone Wails desktop GUI in [`gui/`](gui/README.md) (system tray, managed board bridge sidecar, Windows Credential Manager board keys, live build logs), Hermes Discord controls, opt-in `discord.py` pinning (`hermes.discord = true`), `hermes-discord` / `mcp-worker` profiles, and host-side Git hygiene checks. The core CLI keeps zero third-party Go dependencies and stays `contractVersion: 1` compatible.
- [v1.0.2](docs/releases/v1.0.2.md) adds box updates and Hermes streaming. Hermes uses private Python 3.14.11. Its upstream tag is `v1.0.8` and the wheel reports `1.0.6`.
- [v1.0.1](docs/releases/v1.0.1.md) introduced update discovery and a scheduled workflow for reviewing dependency changes.

### What 1.0.0 delivered

- All seven harnesses on `arm64`: each lockfile pins the `amd64` and `arm64` builds side by side, and the install picks the one for the build's CPU. Verified in the `arm64` CI pilot.
- Model server keys on native Linux: the gateway runs as your account, so it can read a key file and the admin token that only you can read. Tested with a keyed llama.cpp server on native Docker Engine ([results](docs/isolation-test.md#a-real-model-server-with-a-key-on-native-linux-2026-12-08)); Docker Desktop for Linux and SELinux hosts are not verified yet.
- A stable runtime contract: `contractVersion` 1 carries through every `1.x` release, so programs that drive ezbx can pin `<2.0.0`. The contract says what stays the same and what may be added, and the `error-codes-v2` feature adds specific codes for config and model server failures ([docs/runtime-contract.md](docs/runtime-contract.md#5-stability-in-1x)).
- Contribution guidelines, issue and pull request templates, and a DCO sign-off check ([CONTRIBUTING.md](CONTRIBUTING.md)).
- No third-party dependencies: ezbx reads and writes TOML, JSON and YAML with its own `internal/format` package. It replaced BurntSushi/toml, passes the official toml-test suite for TOML 1.1, and was checked against BurntSushi/toml by fuzzing before the switch.
- The initial WinGet submission for Windows.

## What's next

- The macOS pilot: run and verify ezbx on a Mac with Docker Desktop. It moved past `1.0.0` because GitHub's Apple Silicon runners can't run Docker, so it needs testing on a real Mac. macOS stays experimental until then; the `arm64` harness builds it needs are done.
- Adding Antigravity CLI (`agy`) support to the desktop GUI wizard and box selector.
- Upgrading the Hermes Python base image beyond Debian 12 Bookworm (to resolve the informational SQLite 3.40.1 WAL-reset warning).
- Cloud API keys through the gateway, kept out of the box like local keys.
- Cross-platform OS keychain support in `gui/` (Windows Credential Manager is already built in), plus more built-in harnesses and registering your own.
- Other container runtimes, and a tool-calling self-test for models.

## Release history

For v1.0.1 and v1.0.2, see [Release highlights](#release-highlights).

`v0.1.0`/`v0.1.1` (setup, the gateway and network switch, snapshots, the harnesses), `v0.2.0` (`allow` mode, more model servers, `reset` with backup), `v0.3.0`/`v0.3.1` (read-only folders with secret masking, model servers by API kind, starter profiles), `v0.4.0` (several boxes, `airgap`, the runtime contract), `v0.5.0` (runtime events, replay, and harness selection of the `default` alias), `v0.5.1` (engine-free airgap startup), `v0.6.0` (native Linux pilot), `v0.6.1` (first-run recovery, gateway events, and OpenCode in the Ubuntu pilot), `v0.6.2` (box recovery, reliable gateway event reads on Windows, and all seven harnesses in the Ubuntu pilot), `v0.7.0` (an opt-in per-box MCP board route and gateway activity events for board calls), `v0.7.1` (Docker Desktop host-alias support for the board route), `v0.8.0` (gateway log rotation, an optional limit on model requests at once, and an Ubuntu `arm64` pilot), and `v1.0.0` (all seven harnesses on `arm64`, a runtime contract stable for `1.x`, model server keys on native Linux, no third-party Go modules, and contribution guidelines). The milestones are in [docs/design.md](docs/design.md), section 12. See [Releases](https://github.com/OranjSvensk/ezbx/releases) for notes and downloads.

## Safety note

A container is a strong boundary but not a perfect one. It shares a kernel with its host, and the agent can change files in its writable workspace. What ezbx protects, against whom, and the risks it leaves to you are in the [threat model](docs/threat-model.md). The most important one: check what the agent wrote (`ezbx review --diff`) before you run it outside the box.

## Contributing and security

Contributions are welcome. For anything beyond a small fix, please open an issue first so we can agree on the approach. [CONTRIBUTING.md](CONTRIBUTING.md) covers setup, the checks to run, the commit style and the DCO sign-off (`git commit -s`). Every pull request needs passing checks and my review, and I work on ezbx alongside a job, so a review can take a few days.

To report a security problem, see [SECURITY.md](SECURITY.md).

For information about local data storage, credentials, network requests and third-party integrations, see the [Privacy Policy](PRIVACY.md).

## License

[Apache License 2.0](LICENSE). Copyright (c) 2026 Ryan Ven (OranjSvensk https://github.com/OranjSvensk).

Releases distributed before this license change retain their original MIT terms. Separately licensed third-party materials retain their own licenses.

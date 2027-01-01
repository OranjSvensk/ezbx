<!--
Copyright (c) 2026 Ryan Ven
SPDX-License-Identifier: Apache-2.0
-->

# Runtime contract for external callers

> **Status:** v0.4.0 shipped phase 1 with lifecycle commands, status, several boxes and four network modes. v0.5.0 added `events --jsonl`, and v0.5.1 added engine-free startup for airgap boxes. v0.7.0 added the optional board route. v1.0.0 added `error-codes-v2`, with specific codes for config and model server failures, and made the contract stable: section 5 sets what stays the same through every `1.x` release.

This document defines the stable CLI and JSON contract between `ezbx` (the sandbox runtime) and external desktop or orchestration programs that drive it. `ezbx` owns container isolation, gateway routing, network enforcement, and snapshots; the caller owns Git worktrees, per-agent branch governance, prompt assembly, and human approvals.

---

## 1. Design rules

1. **CLI, not a daemon.** Callers run the `ezbx` binary as a subprocess. With `--json` a command prints one JSON object on stdout and nothing else there; progress and diagnostics go to stderr. There is no background server to discover or authenticate against.
2. **Nothing interactive.** The contract commands never ask a question. A destructive command needs `--yes`, and `--json` on one that would ask (`destroy`) is refused without it.
3. **Fail closed.** If Docker is unavailable, the box isn't running, or its images don't match `ezbx.toml`, `ezbx` exits non-zero with a structured error and never falls back to running anything on the host.
4. **No secrets or prompts in results.** Results report box names, network state, exit codes and timings. Engine keys never enter the box or any result. `exec --json` returns the output of the command the caller ran, which is the caller's own.

---

## 2. Commands

Every command takes `--box NAME`. With one box in `ezbx.toml` it may be left out; with several, it is required (the box is never guessed). `--config FILE` names another config file.

| Command | Purpose | Same as |
|---|---|---|
| `ezbx version --json` | The handshake: version, contract version, features | |
| `ezbx create` | Add a box to `ezbx.toml` without asking anything; builds, starts and downloads nothing | `ezbx init`, non-interactive |
| `ezbx build --box NAME` | Build the box's images (the only command that downloads) | |
| `ezbx start` | Start the box from images that match `ezbx.toml`; never builds or pulls | `ezbx up --no-doctor` (`--doctor` runs the doctor too) |
| `ezbx exec` | Run one command in the running box, without a terminal | `ezbx shell`, non-interactive |
| `ezbx status` | Whether the box is missing, stopped, running or unhealthy | |
| `ezbx stop` | Remove the box's containers and networks; keep its home volume, snapshots and workspace | `ezbx down` |
| `ezbx destroy --yes` | Remove the box and leave a short-lived removal receipt; keep the workspace | |
| `ezbx net MODE` | Change the network mode of a running box (section 3) | |
| `ezbx events --jsonl` | Follow runtime events with optional replay | |

### Command details

- **`ezbx create --box NAME --workspace FOLDER [--network MODE] [--allow HOST]... [--readonly FOLDER]... [--harness LIST] [--account LIST] [--tools LIST] [--profile NAME] [--memory 8g] [--board-url URL --board-key-env NAME] [--json]`**
  - Writes a `[box.NAME]` section (the file's old content is kept as `ezbx.toml.previous`) and makes the workspace folder. Defaults come from the `offline` starter profile unless `--profile` names another.
  - Refuses a box name that exists already (`box_exists`), a workspace that is, holds or sits inside another box's workspace, and the folders `ezbx init` refuses (drive roots, the home folder, system folders, `ezbx`'s own folders). Read-only folders get the default secret masks.
  - `[engine]` (the model server) is shared by every box. `--url`, `--api` and `--key-env` are taken only when `ezbx.toml` doesn't exist yet; otherwise change the server with `ezbx init` or `ezbx engine use`.
  - `--account` lists harnesses that use your account with their maker instead of the local model (feature `account-login`). It needs `--network allow` or `on`. See [getting-started.md](getting-started.md#using-your-own-account).
  - `data` includes `configFile`, `workspace`, `network`, `allow`, `harnesses`, `tools`, and `readonly`. When configured, it also includes `boardRoute` and `account`.
- **`ezbx start --box NAME [--doctor] [--json]`**
  - Refuses images that aren't built from the current inputs (`image_mismatch`) and a box that is already up (`box_already_running`). Waits until the gateway's health check passes. `data` is the box's state, as `status` reports it.
  - A box configured with `network = "airgap"` can start with no `[engine].url`. Both `start` and `up` skip model-server discovery and harness model configuration for this startup, including when they run the doctor. So can a box in `allow` or `on` whose harnesses are all listed under `account`. Any other box still requires a reachable model server at startup.
- **`ezbx exec --box NAME [--cwd DIR] [--timeout 10m] [--env NAME=VALUE]... [--snapshot] [--json] -- COMMAND [ARGS...]`**
  - Runs as the unprivileged `agent` user (uid 1000) in `/workspace` (or `--cwd`, a clean full path inside the box). Standard input is passed through. Some harness commands, such as `pi -p`, read standard input until it ends before they answer, so a caller with no input to give should close it (`</dev/null`), or the command waits until `--timeout`.
  - `--timeout` ends the command inside the box (coreutils `timeout`, killed 5 seconds later if it hasn't ended), so nothing keeps running there after `ezbx` gives up.
  - `--env` passes plain variables only: proxy variables, `HOME`, `PATH`, `USER`, and names containing `KEY`, `TOKEN`, `SECRET` or `PASSWORD` are refused (`invalid_args`). A model server's key belongs under `[engine] key_env`, where only the gateway reads it.
  - No workspace snapshot unless `--snapshot` (the caller owns its worktrees). The read-only folder check of `ezbx shell` runs every time: a new secret file in a read-only folder stops the command.
  - Without `--json`, the command's output streams through and `ezbx` exits with its exit code. With `--json`, `ezbx` exits 0 once the command has run, and `data` is `{"exitCode": 0, "durationMs": 412, "stdout": "...", "stderr": "..."}`, with `stdoutTruncated`/`stderrTruncated` when either passed 1 MiB (the first 1 MiB is kept) and bytes that aren't UTF-8 replaced. A command stopped by `--timeout` gives `ok: false`, error `timeout`, and the partial `data` with `timedOut: true`.
- **`ezbx status --box NAME [--json]`**
  - `data`: `state` (`missing`: not in `ezbx.toml` and nothing exists; `stopped`; `running`; `unhealthy`, with `problems`), `workspace`, `networkMode` (the running gateway's, else `ezbx.toml`'s), `configNetworkMode`, `allow`, `gatewayHealthy`, `imageTag`, `imageCurrent` (whether the running box uses the image `ezbx.toml` needs now), `ezbxVersion`. It only reads.
- **`ezbx stop --box NAME [--json]`**: `data` is the box's state afterwards.
- **`ezbx destroy --box NAME --yes [--remove-config] [--images] [--json]`**
  - Removes the box's containers, networks, home volume and state folder (snapshots and backups too), and the box's images that no other box in `ezbx.toml` needs and no other container uses. `--images` also removes every other `ezbx` image no container uses, and the build record. Never the workspace.
  - `--remove-config` also takes the box's section out of `ezbx.toml` (the whole file only when it was the only box).
  - A successful removal clears the box's event history and leaves a short-lived `box.destroyed` receipt in the host event journal.
  - With `--json` the list of what is removed goes to stderr, and `data` is `{"removed": [...], "kept": [...]}`.

### The JSON result

Every `--json` command except `version` prints one object:

```json
{
  "ok": true,
  "box": "agent-ada",
  "contractVersion": 1,
  "data": {}
}
```

On failure `ok` is `false`, the exit code is non-zero (2 for `invalid_args`, else 1), and `error` carries a machine-readable `code` plus a plain-English `message`:

```json
{
  "ok": false,
  "box": "agent-ada",
  "contractVersion": 1,
  "error": {
    "code": "image_mismatch",
    "message": "the image ezbx-box:3f2a91c0d4be isn't built yet. Run ezbx build (it needs the internet once), then ezbx up"
  }
}
```

| Code | Meaning |
|---|---|
| `invalid_args` | A flag or value was wrong, or a setting was refused (exit code 2) |
| `box_not_found` | `ezbx.toml` has no box by that name |
| `box_exists` | `create` was asked for a box `ezbx.toml` already has |
| `box_not_running` | The box's containers aren't running |
| `box_already_running` | `start` found the box up already; `stop` it first to apply changes |
| `docker_unavailable` | Docker doesn't answer, or is older than Engine 28 |
| `image_mismatch` | An image isn't built, or wasn't built from the current inputs; run `ezbx build` |
| `timeout` | `exec --timeout` stopped the command, or a step took too long |
| `config_invalid` | `ezbx.toml` is missing, can't be read, isn't valid TOML, has a setting ezbx refuses, or names no model server (`error-codes-v2`) |
| `engine_unavailable` | Nothing answered at `[engine].url` with the API kind asked for: start the model server, or fix the address (`error-codes-v2`) |
| `engine_key_missing` | The model server wants a key, and `[engine] key_env` is missing, or names a variable that is empty, not set, or can't hold a working key (`error-codes-v2`) |
| `engine_key_refused` | The model server refused the key in the variable `key_env` names (`error-codes-v2`) |
| `internal_error` | Anything else; the message says what |

The four `error-codes-v2` codes came before `1.0.0`; earlier releases report those failures as `internal_error`. A caller that needs them checks for `error-codes-v2` in `features`. Any code a caller doesn't know is to be read as `internal_error` (section 5).

A caller may also define `contract_mismatch` for itself (section 4); `ezbx` never prints it.

### `ezbx events --jsonl [--box NAME] [--config FILE] [--since RFC3339]`

One compact JSON line per event on stdout until interrupted. Diagnostics go to stderr. Omit `--since` for live events only. Pass a timestamp to replay retained records at or after it, then follow new records from the same journal without a replay-to-live gap.

```json
{"id":"0a5fcf7996274c668c51b135025ca549","ts":"2026-11-24T19:00:00Z","event":"box.started","box":"agent-ada","data":{"networkMode":"off"}}
{"id":"1b5fcf7996274c668c51b135025ca549","ts":"2026-11-24T19:00:08Z","event":"net.changed","box":"agent-ada","data":{"previousMode":"off","networkMode":"airgap"}}
```

| Event | When ezbx records it | Data |
|---|---|---|
| `box.created` | `create` or `init` adds a box | `networkMode` |
| `box.started` | `start` or `up` has brought the box up, before any doctor checks | `networkMode` |
| `box.stopped` | `stop` or `down` completes for a configured box | Empty |
| `box.destroyed` | `destroy` completes a removal | Empty |
| `exec.started` | After preflight, just before ezbx invokes Docker exec | `execId`, `program` (basename or `(unnamed)`), `argCount` |
| `exec.exited` | The exec attempt returns | `execId`, `durationMs`, `timedOut`, and either `exitCode` or `errorCode` |
| `net.changed` | `net MODE` changes the running gateway mode | `previousMode`, `networkMode` |
| `snapshot.created` | A manual, automatic, or rewind safety snapshot is saved | `snapshotId`, `kind` |

- Records appear in journal order for one box. Timestamps are UTC and can repeat. To reconnect, pass the last timestamp seen and deduplicate by `id`. Both exec records share an `execId`. Arguments, command output, request content, and snapshot notes stay out of the journal.
- The host journal keeps up to 1,024 records per box, including while it is stopped. Reading it works independently of Docker and gateway logging. After destroy, use the explicit box name to look up its receipt, even if the config was removed. The receipt is eligible for replay for up to 24 hours and is removed when the journal is next accessed after expiry. A new box with the same name produces new records and IDs.
- If the requested history has been pruned or destroyed, or a live reader falls behind retention, the command reports the gap on stderr and exits 1. An available removal receipt is sent first when the gap crosses a destroy. Refresh state with `status` before resuming.
- The stream records ezbx CLI actions. Use `status` to check current state, including Docker restarts and manual container changes. A process interruption can leave an exec start without an exit. Journal write failures go to stderr and the command keeps the result of the operation it already performed.

From the repository root on Windows with Go, Python, and Docker Desktop, run `python scripts/test-runtime-events.py` for the fake-engine acceptance checks. The test builds the pinned Pi and gateway images, which may fetch build inputs, and uses temporary workspaces and a loopback fake engine.

### Gateway activity

Starting with `v0.6.1`, use `ezbx events --jsonl --gateway --box NAME` to watch model request outcomes and blocked proxy hosts. With the `board-route` feature, the same stream reports board request outcomes. Check for `gateway-events-jsonl` in `ezbx version --json` and rebuild and recreate older boxes to enable the producer. The existing `events --jsonl` stream continues to carry lifecycle, exec, network-mode, and snapshot events.

| Event | Data |
|---|---|
| `gateway.request` | `requestId`, `endpoint`, `status`, `durationMs`, and when present `queueMs`, `tokensIn`, `tokensOut`, `end`, `closed`, or `reason`. The endpoint is a known model API path or `other`. Status may be 499 if the client disconnected. `queueMs` is the time a request waited for a turn under `[gateway] max_model_requests` (feature `gateway-queue`) and is included in `durationMs`. |
| `gateway.board_request` | `requestId`, `method` (`GET`, `POST`, `DELETE` or `other`), `status`, `durationMs`, and optionally `reason`. Streaming requests are recorded on completion. |
| `gateway.blocked_host` | `requestId`, `host`, `status`, `reason`, and `doctor: true` when the probe marker was present. Hostnames and IP addresses are normalized. Ports and IPv6 scope identifiers are omitted. DNS and connection failures are outside this event type. |

- The gateway records summary events when requests finish, including refused model and board requests. The event data excludes prompts, replies, keys, model names, arbitrary request paths and query strings.
- `--since` replays up to 256 retained gateway records per box, then follows new ones. This retention is independent of the 1,024 lifecycle records. Each stream has its own reconnect timestamp. Reuse the last timestamp from that stream and deduplicate by event ID. A retention gap is reported on stderr with exit status 1.
- After a retention gap, refresh the current box state with `ezbx status --json --box NAME`. Reconnect without `--since` to follow new gateway events if you have no retained timestamp to resume from.
- Stopping the box preserves the gateway history. Destroy removes it and leaves a receipt on the lifecycle stream. A reader that has seen a gateway journal exits with a gap error if the journal is removed or replaced by a new one.
- With `[gateway] log = false`, the command reports that gateway events are disabled. Recreate the box after changing logging to apply the setting to the gateway. Existing gateway history stays on disk until destroy or retention replaces it. The gateway reports a journal write error in its diagnostics and continues serving requests.

---

### Optional board route

Check for the `board-route` feature before using the new flags. Set either `--board-key-env NAME` or `--board-key-file FILE` alongside `--board-url URL` at create (`board-key-file` feature), or add the following table to the box:

```toml
[box.worker.board]
url = "http://127.0.0.1:18081/mcp"
key_env = "BOARD_WORKER_TOKEN" # or key_file = "~/secrets/board.key" (outside workspace and read-only folders)
```

The URL names the exact MCP endpoint. On Docker Desktop, configure host loopback (or `host.docker.internal`) and bind the MCP server to host loopback. On the native Linux pilot, specify the host address of Docker's default bridge and bind the service or a narrow forwarder to that address. Scope the firewall to the intended Docker path. The gateway sends a loopback HTTP `Host` header using the endpoint’s port, including when the configured host is `host.docker.internal` or the network connection uses the Linux bridge address. HTTPS uses the gateway’s system trust bundle and verifies the configured URL host.

The caller supplies a distinct token for each box when starting it. The boxed client calls `http://gateway:8001/mcp` without needing the token. The gateway adds it as a bearer credential. Use `stop` and `start` to apply URL or token changes. An empty, unavailable, or invalid token causes startup to fail.

The optional `data.boardRoute` object in `create`, `start`, `status`, and `stop` has `configured`, `state`, and `endpoint` when the listener is attached. An absent object means disabled. State is `stopped`, `active`, `blocked_airgap`, or `unavailable`. An active route can accept calls. Use doctor for upstream transport reachability and the service for application authentication.

## 3. Four network modes

| Mode | Outbound internet | Model route | Board route when configured | Intended use |
|---|---|---|---|---|
| `airgap` | Blocked | Blocked | Blocked | Offline tests, builds, linters and reviewed scripts |
| `off` | Blocked | Allowed | Allowed | Local AI coding with no internet at all (the default) |
| `allow` | Approved hosts only | Allowed | Allowed | Package registries or other hosts on an explicit allowlist |
| `on` | The public internet through the proxy | Allowed | Allowed | Research or setup sessions a human approved |

- The same four words are used in `ezbx.toml`, `ezbx create --network`, `ezbx init --network` and `ezbx net`. Existing configs keep their behavior. `off` allows the model and any explicitly configured board route, with internet egress blocked.
- In `airgap` the gateway refuses every model request with 403 (`network_airgap`) and its proxy refuses everything. Switching a running box to `airgap` ends model requests in flight, streams included, and cancels them at the engine. The board route also refuses all requests and cancels open streams. Gateway sockets can still answer with a refusal.
- A box started in `airgap` has no model server attached. If you change its network mode while it runs, model requests return 503 (`engine_unconfigured`) until you attach an unkeyed server with `ezbx engine use` or restart using an engine and a model-enabled mode in `ezbx.toml`. A box started in a model-enabled mode keeps its engine when switched into and out of `airgap`.
- **No silent escalation:** `ezbx net` changes the mode only when asked, and the next `start` goes back to the mode in `ezbx.toml`.

---

## 4. Version pinning and capability handshake

Callers check compatibility before creating or starting any box:

```text
ezbx version --json
```

```json
{
  "ok": true,
  "version": "0.8.0",
  "contractVersion": 1,
  "features": ["account-login", "board-key-file", "board-route", "box-inspect", "cleanup-plan", "error-codes-v2", "events-jsonl", "gateway-events-jsonl", "gateway-queue", "lifecycle-v1", "net-four-modes", "readonly-files", "readonly-masks", "status-v1"],
  "platform": "windows/amd64"
}
```

Callers that need the event stream check for `events-jsonl` in `features`.

Pinning rules for callers:

1. **Exact contract major check:** require `contractVersion === 1`. Any breaking change to flags, JSON fields or error codes raises it.
2. **Minimum SemVer range:** pin a tested minimum and the next major version as the upper bound (for example `>=1.0.0 <2.0.0`). Every release since `0.4.0` speaks contract version 1, so a caller tested on a `0.x` release may use `>=0.x.0 <2.0.0`, checking `features` for what it needs.
3. **Fail closed on mismatch:** if `ezbx` is absent, exits non-zero, reports an unsupported `contractVersion`, or lacks a required feature, the caller surfaces an actionable message pointing to `ezbx doctor` and refuses sandboxed execution.
4. **No silent auto-updates:** callers never download or overwrite the `ezbx` binary or its images without explicit human consent.

---

## 5. Stability in 1.x

Contract version 1 holds for every `1.x` release. Within it:

**Stays the same.** Commands and their flags, and what they do. The JSON envelope (`ok`, `box`, `contractVersion`, `data`, `error.code`, `error.message`) and every documented field in `data` and in events, with its meaning and type. Exit codes (0, 1, and 2 for `invalid_args`). Error codes, event names, feature names, and the four network mode words: none is renamed, removed or given another meaning.

**May be added.** New commands, new optional flags, new fields in `data` and in events, new event types, new error codes, and new feature names. Each addition that a caller might rely on is announced by a new name in `features`.

**Not part of the contract.** The wording of `error.message` and of anything on stderr, output without `--json`, the order of keys in JSON, and ezbx's own files on disk. Plain-English text gets clearer over time; callers act on codes and fields, never on text.

**Callers** ignore fields, event types and features they don't know, read an unknown error code as `internal_error`, and check `features` rather than version numbers for what they need.

**Changing something above** means contract version 2, which only comes with ezbx `2.0.0`. Something to be removed is first marked deprecated here, keeps working for the rest of `1.x`, and goes only in `2.0.0`.

## 6. Security invariants

All protections in [threat-model.md](threat-model.md) and [readonly.md](readonly.md) stay enforced whoever calls:

- The box runs unprivileged (`agent`, uid 1000), with all Linux capabilities dropped, `no-new-privileges`, no Docker socket, and memory, CPU and process limits.
- Only `/workspace` (the caller's chosen project or worktree folder) is writable from the box; optional read-only folders get the default secret masks (`.env` files, keys, `.ssh/` and more).
- Engine keys stay with the gateway and never enter the box's environment or files.
- In `airgap` and `off`, the internal Docker network keeps the box away from the LAN, Docker's own addresses and the internet.
- Several boxes never share a workspace, so one box's `rewind` can't undo another agent's work.

## Scoped cleanup

With the `cleanup-plan` feature, run `ezbx destroy --box NAME --plan --json` to inspect `items`, `scope`, `categories`, `kept`, `busy`, `before`, and a `planId`. Repeat the same scope with `--yes --plan-id ID` instead of `--plan`. Ownership is checked against both `ezbx.managed=true` and `ezbx.box=NAME` labels before any container, network, or volume is removed. A changed removal list, retargeted image ID, or active session blocks unattended cleanup. On completion, `--json` returns `removed`, `kept`, `scope`, `failed`, `before`, and `after`.

- `--home-only` removes only the stopped box's agent home volume (including in-box credentials and sessions).
- `--builds-only` removes only eligible image tags for this box that no other box or container uses.
- `--keep-images` leaves images in place during full removal.
- Image sharing is known only within the selected config and existing Docker containers. No global Docker build cache is pruned.

## Box listing, inspection and updates

With the `box-inspect` feature:

- `ezbx box list [--config FILE] [--json]` lists configured boxes and any Docker-only boxes carrying `ezbx.managed=true` and `ezbx.box=NAME`.
- `ezbx box inspect [--box NAME] [--config FILE] [--versions] [--json]` returns configuration, lifecycle state, container/network/volume/image ownership metadata, state directory and volume sizes, a read-only Docker build cache summary, and installed harness versions (live `container_probe` when `--versions` is passed on a running box, `verified_image` when the image label matches the bundled hash, or `unknown`).
- `ezbx build [--box NAME] [--rebuild]` rebuilds images from scratch without layer cache.
- `ezbx harness update --box NAME [--config FILE] [--rebuild] [--json]` prepares the reviewed bundled pins for the box without restarting it; with `--json`, build output goes to stderr.
- `ezbx harness updates [ID...] [--offline] [--json]` lists bundled versions without network access when `--offline` is set, or compares npm, PyPI, GitHub and Google Antigravity manifests when online.

<!--
Copyright (c) 2026 Ryan Ven
SPDX-License-Identifier: Apache-2.0
-->

# ezbx Privacy Policy

Effective upon publication.

This policy describes how ezbx, maintained by Ryan Ven (OranjSvensk), handles information in its command-line application and optional source-built desktop GUI. It applies to ezbx v2.2.0 and later versions unless superseded. The Windows release archives contain the CLI, not the desktop GUI.

## Local processing and storage

ezbx runs agent tools in Docker containers on infrastructure you control. No ezbx-hosted account is required. It uses your selected workspace and optional read-only folders, locally installed container runtime, configured model endpoint, box names, model identifiers, paths and network settings to create and manage boxes. Configuration is saved in `ezbx.toml`. The agent's home volume may contain its settings, conversation history, login sessions and other harness-created files. Host-side state also contains approved hosts, runtime metadata, diagnostic logs, administrative credentials, backups and snapshots. The GUI stores its host bridge command and settings locally.

Workspace snapshots contain copies of file contents, paths and metadata, including Git history, and can include personal information or secrets present in those files. Snapshots remain on the host, outside the agent's mounts. File exclusions and retention are configurable; do not put secrets in a workspace or assume that a snapshot excludes them.

## Credentials and optional integrations

- When a model server requires a key, ezbx reads the configured host environment variable and stages a restricted key file for its gateway while the box is running. The gateway adds the credential when forwarding requests to the configured model endpoint. The agent is not given this key.
- An optional MCP board connection uses a per-box bearer token from a configured host environment variable or file. The token is staged for the gateway, which forwards requests to the configured board endpoint. That service receives the request and credential; its data handling and authorization are its own responsibility.
- On Windows, the optional GUI's **Save Key** stores a board key in Windows Credential Manager under `ezbx:board:<box-name>`. **Sync to key_file** reads that stored credential and writes a separate local file at the chosen path for the gateway to use. It does not synchronize the key to an ezbx cloud service. **Delete Key** removes the Credential Manager entry; it does not erase a separately synced file, revoke the credential with its issuer or remove a running box's staged copy. The credential value is not returned in GUI status responses or intentionally written to logs. The synced file contains the credential itself; keep it outside mounted folders and restrict access to it.
- If you choose account-based authentication for a supported harness, the third-party harness performs the login and can retain authentication material in its agent home. The agent can read that home. Optional Hermes Discord functionality uses a bot token configured inside the box and exchanges messages and associated data with Discord. Optional host bridge commands run under your host account and may communicate with services you configure.

## Network use and disclosure to other services

The gateway processes model requests, which may include prompts, conversation history, tool results, files or other media that you or an agent provide. It sends those requests and any required model authentication to the endpoint you selected. A local endpoint can process requests locally; a remote model endpoint or a harness using an online account may transmit that information to the relevant provider. Model servers and harnesses have their own policies, storage and telemetry behavior. ezbx cannot guarantee their privacy practices.

The box's `airgap` mode blocks model, board and internet routes; `off` blocks general internet proxy requests but permits the configured model route and any optional board route; `allow` permits approved destinations; `on` permits public internet access subject to the gateway's restrictions. These settings control the box, not all activity of the host, model server or external integrations. A model server may run its own network tools outside the box. Agents can read the files you expose and, where the chosen routes permit, send their contents to other services. Keep credentials and sensitive files outside mounted workspaces and choose the narrowest network mode that fits the task.

Setup, image building, explicit online update checks (`ezbx harness updates`) and opt-in harness update modes (`ezbx harness update --feed` and `ezbx harness update --latest`) may contact GitHub, Docker, Google's Antigravity CLI release manifest or package registries, including npm and PyPI, to retrieve software, signed pins bundles or harness metadata. `--feed` downloads `harness-pins.json` and its detached signature from GitHub Releases and caches the verified bundle locally; `--latest` queries npm and Google's Antigravity CLI manifest from the host to resolve exact stable versions and lockfile metadata. These services receive ordinary connection and request information such as the connecting IP address and requested package. Their own privacy policies apply. `ezbx harness updates --offline` lists bundled versions with no network requests.

For Claude Code boxes, both local and account launches set environment variables requesting reduced optional background traffic, including telemetry, error reporting, automatic updates and automatic marketplace installation. Signing in and using a hosted model still send requests to Anthropic's allowed provider domains under Anthropic's policies.

## Diagnostics and logging

The ezbx gateway writes local diagnostic records by default: timestamps, request IDs, methods, endpoint paths or hosts, model and engine identifiers, status codes, timing and token counts where available, and network blocks or errors. It does not intentionally log prompt or reply bodies or authentication keys. Request-controlled paths and identifiers may still carry sensitive information. Lifecycle and gateway event journals support local status monitoring and bounded replay. `ezbx box list` and `ezbx box inspect` (including `--versions`) inspect Docker metadata, state and volume sizes, read-only build cache usage and running container harness versions locally without transmitting them. The `doctor` command checks local configuration, container status and model connectivity, including a model-list request and a short model completion. The GUI can show local sidecar and Hermes logs, with redaction applied; review them before sharing because third-party output may still contain private information.

The maintainer does not operate an ezbx telemetry collection service. ezbx's own diagnostic records are not automatically submitted to the maintainer. This does not apply to the independent data collection or telemetry of Docker, model providers, harnesses or other services. If you voluntarily report an issue, any details you supply are handled through the platform on which you submit the report; public GitHub issues are public. Do not include keys, tokens, private files or unredacted logs.

## Retention and removal

Local data stays on your system until it is rotated, removed by ezbx's retention mechanisms, or deleted by you. By default, ezbx keeps the last 20 automatic snapshots; manual snapshots are retained until removed. `ezbx snapshot list` and `ezbx snapshot remove ID` let you inspect and remove them. `ezbx shell --no-snapshot` skips snapshot creation for that session. Gateway log rotation normally retains the current and previous log (approximately 20 MB combined); logging may be disabled by setting `[gateway] log = false` and recreating the box. Event journals use bounded retention.

`ezbx down` stops/removes containers while retaining your workspace, agent home and snapshots; the staged model and board credentials are removed during normal teardown. `ezbx reset` replaces the agent home and containers and creates a backup. `ezbx destroy` checks both `ezbx.managed=true` and `ezbx.box=NAME` labels before removing containers, networks or volumes, and supports previewing and locking exact targets with `--plan` and `--plan-id`. Scoped modes include `--containers-only` (removes containers and networks while keeping the home volume, state, images and config), `--home-only` (stopped box home volume only), `--builds-only` (eligible unshared box images only) and `--keep-images`. Before removing saved state, `ezbx destroy` rechecks durable state contents (including backups) against the reviewed plan. It removes the box's home volume and box state, including snapshots, logs and backups, in full removal while preserving your workspace, and never runs a global Docker build cache prune. It keeps `ezbx.toml` unless `--remove-config` is selected; a minimal local removal receipt may remain. Separately stored files, GUI credentials, host environment variables, third-party service records, and other backups are not necessarily removed. Delete those independently where appropriate. Sign out or revoke provider credentials at their issuer when necessary.

## Security and your choices

The sandbox uses restricted container access, isolated networks and a gateway. It is not a guarantee against malicious host software, compromised third-party services or exposure of data you give an agent. Use restrictive OS permissions, disk encryption as appropriate, trusted model endpoints and narrowly scoped credentials. Review workspace changes before running them outside the box. See the [threat model](docs/threat-model.md) for its limits and the [getting started guide](docs/getting-started.md) for settings and controls.

## Contact and changes

Questions about ezbx's privacy practices can be raised through the [project's issue tracker](https://github.com/OranjSvensk/ezbx/issues). For security vulnerabilities, use [private vulnerability reporting](https://github.com/OranjSvensk/ezbx/security/advisories/new) as described in [SECURITY.md](SECURITY.md). Do not post sensitive information publicly. Changes to this policy will be recorded in this file in the public repository.

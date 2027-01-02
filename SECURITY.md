<!--
Copyright (c) 2026 Ryan Ven
SPDX-License-Identifier: Apache-2.0
-->

# Security policy

ezbx `1.x` is verified on Windows 11 with Docker Desktop, and tested in CI on Ubuntu 24.04 and 26.04 (`amd64`) and Ubuntu 24.04 (`arm64`). macOS and other Linux setups are experimental. See [where it runs](README.md#where-it-runs).

## Supported versions

Security fixes go into the latest `2.x` release. Earlier `0.x` and `1.x` releases are no longer updated: please upgrade.

## Dependency and security workflow

- **Automated dependency updates:** Dependabot opens weekly grouped pull requests for GitHub Actions, the standalone `gui/` Go module, and `gui/frontend` npm packages. The core `ezbx` CLI keeps zero third-party Go modules.
- **Daily vulnerability scanning:** `.github/workflows/security-audit.yml` runs daily (and on dependency or harness changes) using `govulncheck` on both Go modules, `npm audit --omit=dev --audit-level=high` on the GUI frontend, and `scripts/check-harness-advisories.py` against OSV for pinned harness packages.
- **Routine harness updates:** `.github/workflows/harness-refresh.yml` runs daily, stages lock updates, verifies them in disposable Docker (`amd64` and `arm64`; `agy` on `amd64`), and pauses at the `harness-pins-publish` GitHub Environment for required human/agent audit before signing and publishing.
- **Mandatory security harness updates:** When a staged update fixes a `high` or `critical` OSV advisory (or when `force_security_fast_track` is triggered manually), `publish-security-pins` bypasses the manual reviewer gate once all smoke tests pass, signing the bundle with `mandatory: true` via the `harness-pins-security-auto` environment. Locally, `ezbx up` refuses to start any box whose active harness version falls below a cached signed mandatory security floor, and `ezbx harness update --bundled` refuses to downgrade below it. Run `ezbx harness update --box NAME --feed` to apply the fix.

## Reporting a problem

Please use GitHub's **private vulnerability reporting** on this repository (Security tab, then "Report a vulnerability"). Don't open a public issue for a security problem.

## Secrets and personal data

This repository must never contain API keys, tokens, `.env` files, personal paths or machine-specific configuration. A privacy check runs before every commit and in CI. If you find something that slipped through, report it the same way.

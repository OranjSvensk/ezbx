# Security policy

ezbx is an early `0.x` release. It is verified on Windows 11 with Docker Desktop, and tested in CI on Ubuntu 24.04 and 26.04 (`amd64`) and Ubuntu 24.04 (`arm64`). macOS and other Linux setups are experimental. See [where it runs](README.md#where-it-runs).

## Reporting a problem

Please use GitHub's **private vulnerability reporting** on this repository (Security tab, then "Report a vulnerability"). Don't open a public issue for a security problem.

## Secrets and personal data

This repository must never contain API keys, tokens, `.env` files, personal paths or machine-specific configuration. A privacy check runs before every commit and in CI. If you find something that slipped through, report it the same way.

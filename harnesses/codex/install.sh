#!/bin/sh
# Copyright (c) 2026 Ryan Ven
# SPDX-License-Identifier: Apache-2.0

# Installs OpenAI Codex CLI for the box image.
#
# Runs at image build time as an unprivileged user, in a folder holding this
# script, package.json and package-lock.json.
#
# The main @openai/codex npm package is a Node wrapper that looks up its
# prebuilt native Linux musl program in a platform package, published as the
# versions @openai/codex@<version>-linux-x64 and -linux-arm64. The lockfile
# pins both directly under aliases (codex-linux-x64, codex-linux-arm64), with
# their integrity hashes, and installs with scripts off.
set -eu

# The build's CPU, in the names the platform packages use. npm ci installs
# only the optional package whose "cpu" matches, so exactly one is present.
case "$(uname -m)" in
  x86_64) arch=x64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) echo "unsupported CPU $(uname -m): ezbx builds this harness for x86_64 and aarch64" >&2; exit 1 ;;
esac

npm ci --ignore-scripts --omit=dev --no-audit --no-fund
npm cache clean --force

# Fail the build now if the program is missing, not later at run time.
case "$arch" in
  x64) program=node_modules/codex-linux-x64/vendor/x86_64-unknown-linux-musl/bin/codex ;;
  arm64) program=node_modules/codex-linux-arm64/vendor/aarch64-unknown-linux-musl/bin/codex ;;
esac
test -f "$program"
chmod 0755 "$program"
# The box image links bin/codex into the agent's PATH (a relative link, so it
# still works after the folder moves to /opt/ezbx/harnesses/codex).
mkdir bin
ln -s "../$program" bin/codex

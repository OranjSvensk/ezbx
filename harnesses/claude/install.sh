#!/bin/sh
# Copyright (c) 2026 Ryan Ven
# SPDX-License-Identifier: Apache-2.0

# Installs Claude Code for the box image.
#
# Runs at image build time as an unprivileged user, in a folder holding this
# script, package.json and package-lock.json.
#
# The main @anthropic-ai/claude-code npm package ships a stub command until
# its postinstall script (install.cjs) copies the real native program out of
# a platform package. ezbx keeps install scripts off, so the lockfile pins
# the platform packages directly instead (@anthropic-ai/claude-code-linux-x64
# and -linux-arm64), with their integrity hashes. Each holds one prebuilt
# program and has no install script or dependencies.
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
program=node_modules/@anthropic-ai/claude-code-linux-$arch/claude
test -f "$program"
chmod 0755 "$program"
# The box image links bin/claude into the agent's PATH (a relative link, so it
# still works after the folder moves to /opt/ezbx/harnesses/claude).
mkdir bin
ln -s "../$program" bin/claude

#!/bin/sh
# Copyright (c) 2026 Ryan Ven
# SPDX-License-Identifier: Apache-2.0

# Installs OpenCode for the box image.
#
# Runs at image build time as an unprivileged user, in a folder holding this
# script, package.json and package-lock.json.
#
# OpenCode's own npm package (@opencode/cli) is only a launcher: its command
# is a stub until its postinstall script copies the real program out of a
# platform package, and that script runs npm install by itself when the
# platform package is missing. ezbx keeps install scripts off, so the
# lockfile pins the platform packages directly instead, with their
# integrity hashes. Each holds one prebuilt program and has no install
# script or dependencies.
#
# On x64 the baseline build is used because it runs on every x64 CPU; the
# other build needs AVX2, which would make the image depend on the computer
# that built it. arm64 has a single build.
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
  x64) program=node_modules/@opencode/cli-linux-x64-baseline/bin/opencode ;;
  arm64) program=node_modules/@opencode/cli-linux-arm64/bin/opencode ;;
esac
test -f "$program"
chmod 0755 "$program"
# The box image links bin/opencode into the agent's PATH (a relative link, so
# it still works after the folder moves to /opt/ezbx/harnesses/opencode).
mkdir bin
ln -s "../$program" bin/opencode

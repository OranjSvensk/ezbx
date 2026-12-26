#!/bin/sh
# Copyright (c) 2026 Ryan Ven
# SPDX-License-Identifier: Apache-2.0

# Installs oh-my-pi (omp) for the box image.
#
# Runs at image build time as an unprivileged user, in a folder holding this
# script, package.json and package-lock.json.
#
# @oh-my-pi/pi-coding-agent uses the Bun runtime (its entry script starts
# with #!/usr/bin/env bun). The lockfile pins the Bun executable beside it,
# checked by its integrity hash: @oven/bun-linux-x64-baseline, which runs on
# every x64 CPU, or @oven/bun-linux-aarch64 on arm64.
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

case "$arch" in
  x64) bun_pkg=node_modules/@oven/bun-linux-x64-baseline ;;
  arm64) bun_pkg=node_modules/@oven/bun-linux-aarch64 ;;
esac
if [ -f "$bun_pkg/bin/bun" ]; then
  bun_bin=$bun_pkg/bin/bun
else
  bun_bin=$bun_pkg/bun
fi
cli=node_modules/@oh-my-pi/pi-coding-agent/dist/cli.js
test -f "$bun_bin"
test -f "$cli"
chmod 0755 "$bun_bin"

mkdir bin
ln -s "../$bun_bin" bin/bun
cat > bin/omp <<'EOF'
#!/bin/sh
self=$(readlink -f "$0")
dir=$(CDPATH= cd -- "$(dirname -- "$self")" && pwd)
PATH="$dir:$PATH"
exec "$dir/bun" "$dir/../node_modules/@oh-my-pi/pi-coding-agent/dist/cli.js" "$@"
EOF
chmod 0755 bin/omp

#!/bin/sh
# Copyright (c) 2026 Ryan Ven
# SPDX-License-Identifier: Apache-2.0

# Installs Google's Antigravity CLI for the box image.
#
# Runs at image build time as an unprivileged user, in a folder holding this
# script and the manifest. Google's own install script always takes the newest
# release and lets the program update itself, so this fetches one exact release
# from the same storage instead and refuses any other bytes.
#
# To move to a newer release, copy the version, address and SHA-512 from
#   https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_amd64.json
set -eu

case "$(uname -m)" in
  x86_64) ;;
  *) echo "unsupported CPU $(uname -m): ezbx builds this harness for x86_64" >&2; exit 1 ;;
esac

url=https://storage.googleapis.com/antigravity-public/antigravity-cli/1.6.4-4620199824064512/linux-x64/cli_linux_x64.tar.gz
sha512=ec5844c3130cd78b9ccdb10ec9bf6f6ec960933b4cc3efe7c23c6a80b4635591d2a4b3cc9d8e25c5afe0b60adddca3452cbea67112bade42f09240ad5e1d3272

# The base image has Node but no curl.
node -e '
const [url, file] = process.argv.slice(1);
require("https").get(url, res => {
  if (res.statusCode !== 200) { console.error("download failed: HTTP " + res.statusCode); process.exit(1); }
  require("stream").pipeline(res, require("fs").createWriteStream(file), err => { if (err) { console.error("download failed: " + err.message); process.exit(1); } });
}).on("error", err => { console.error("download failed: " + err.message); process.exit(1); });
' "$url" agy.tar.gz
echo "$sha512  agy.tar.gz" | sha512sum -c - >/dev/null || { echo "agy.tar.gz is not the pinned release" >&2; exit 1; }

mkdir bin
tar -xzf agy.tar.gz antigravity
mv antigravity bin/agy
chmod 0755 bin/agy
rm agy.tar.gz

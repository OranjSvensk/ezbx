#!/bin/sh
# Copyright (c) 2026 Ryan Ven
# SPDX-License-Identifier: Apache-2.0

# Installs Google's Antigravity CLI for the box image.
#
# Runs at image build time as an unprivileged user, in a folder holding this
# script, release.json and the manifest. Google's own install script always
# takes the newest release and lets the program update itself, so this fetches
# one exact release named in release.json and refuses any other bytes.
#
# To move to a newer release, copy the version, address and SHA-512 from
#   https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_amd64.json
set -eu

case "$(uname -m)" in
  x86_64) ;;
  *) echo "unsupported CPU $(uname -m): ezbx builds this harness for x86_64" >&2; exit 1 ;;
esac

# The base image has Node but no curl. Read URL and hash from release.json so
# neither value is ever shell-expanded or embedded in this script.
node -e '
const fs = require("fs");
const r = JSON.parse(fs.readFileSync("release.json", "utf8"));
if (typeof r.url !== "string" || !/^https:\/\/storage\.googleapis\.com\/antigravity-public\/[^\s]+$/.test(r.url)) {
  console.error("release.json has an invalid download url");
  process.exit(1);
}
if (typeof r.sha512 !== "string" || !/^[0-9a-f]{128}$/.test(r.sha512)) {
  console.error("release.json has an invalid sha512 checksum");
  process.exit(1);
}
fs.writeFileSync("agy.sha512", r.sha512 + "  agy.tar.gz\n", "utf8");
require("https").get(r.url, res => {
  if (res.statusCode !== 200) { console.error("download failed: HTTP " + res.statusCode); process.exit(1); }
  require("stream").pipeline(res, require("fs").createWriteStream("agy.tar.gz"), err => { if (err) { console.error("download failed: " + err.message); process.exit(1); } });
}).on("error", err => { console.error("download failed: " + err.message); process.exit(1); });
'
sha512sum -c agy.sha512 >/dev/null || { echo "agy.tar.gz is not the pinned release" >&2; exit 1; }

mkdir bin
tar -xzf agy.tar.gz antigravity
mv antigravity bin/agy
chmod 0755 bin/agy
rm -f agy.tar.gz agy.sha512

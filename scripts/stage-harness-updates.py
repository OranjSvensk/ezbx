#!/usr/bin/env python3
# Copyright (c) 2026 Ryan Ven
# SPDX-License-Identifier: Apache-2.0

"""Stage lockfile updates from the ezbx registry report; never install or publish."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
from urllib.parse import quote, urlsplit
from urllib.request import HTTPRedirectHandler, build_opener

STABLE = re.compile(r"[0-9]{1,8}\.[0-9]{1,8}\.[0-9]{1,8}\Z")
ID = re.compile(r"[a-z][a-z0-9-]*\Z")
HASH = re.compile(r"sha512-[A-Za-z0-9+/]{86}==\Z")
AGY_MANIFEST_URL = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_amd64.json"
AGY_URL = re.compile(r"https://storage\.googleapis\.com/antigravity-public/antigravity-cli/\S+\.tar\.gz\Z")
SHA512_HEX = re.compile(r"[0-9a-f]{128}\Z")


def stable(value):
    if not isinstance(value, str) or not STABLE.fullmatch(value):
        raise ValueError("expected an exact stable version")
    return tuple(map(int, value.split(".")))


def updated_package(package, old, new):
    """Replace only the harness's current exact pins; leave runtime pins alone."""
    changes = 0
    for section in ("dependencies", "optionalDependencies"):
        for name, pin in package.get(section, {}).items():
            if pin == old:
                package[section][name] = new
                changes += 1
            elif pin.startswith("npm:"):
                alias, separator, version = pin.rpartition("@")
                if separator and version.startswith(old + "-"):
                    package[section][name] = alias + "@" + new + version[len(old):]
                    changes += 1
    if not changes:
        raise ValueError("no exact root package pin matched the installed harness")
    return package


def validate_lock(package, lock):
    entries = lock.get("packages", {})
    if lock.get("lockfileVersion") != 3 or "" not in entries:
        raise ValueError("npm did not generate a v3 lock")
    root = entries[""]
    for field in ("dependencies", "optionalDependencies"):
        if root.get(field, {}) != package.get(field, {}):
            raise ValueError("lock roots do not match the exact requested pins")
        for name in package.get(field, {}):
            if "node_modules/" + name not in entries:
                raise ValueError("missing direct package or architecture artifact: " + name)
    def pinned(row):
        url = urlsplit(row.get("resolved", ""))
        return (url.scheme == "https" and url.netloc == "registry.npmjs.org"
                and url.path.endswith(".tgz") and not url.query and not url.fragment
                and not row.get("link") and HASH.fullmatch(row.get("integrity", "")))

    for name, row in entries.items():
        if not name or pinned(row):
            continue
        if row.get("inBundle") is True and not any(row.get(k) for k in ("resolved", "integrity", "link")):
            parent = name
            while "/node_modules/" in parent:
                parent = parent.rsplit("/node_modules/", 1)[0]
                if parent in entries and pinned(entries[parent]):
                    break
            else:
                raise ValueError("bundled dependency has no registry-pinned parent")
            continue
        raise ValueError("lock contains a non-registry package or missing SHA-512 integrity")


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def exact_metadata(name, version):
    if not re.fullmatch(r"(?:@[a-z0-9._-]+/)?[a-z0-9._-]+", name):
        raise ValueError("unexpected npm package name")
    if not re.fullmatch(r"[0-9.]+(?:-[a-z0-9-]+)?", version):
        raise ValueError("unexpected npm package version")
    url = "https://registry.npmjs.org/" + quote(name, safe="") + "/" + quote(version, safe="")
    with build_opener(NoRedirect).open(url, timeout=12) as response:
        data = response.read(512 * 1024 + 1)
    if len(data) > 512 * 1024:
        raise ValueError("oversized exact npm metadata")
    meta = json.loads(data)
    if meta.get("name") != name or meta.get("version") != version:
        raise ValueError("npm returned the wrong package or version")
    return meta


def binary_lock(package, fetch=exact_metadata):
    # These packages only pin Linux architecture-specific binaries. Fetch
    # exact version metadata so neither architecture can disappear silently
    # behind npm's optional dependency resolution.
    pins = package["optionalDependencies"]
    root = {"name": package["name"], "optionalDependencies": dict(sorted(pins.items()))}
    entries = {"": root}
    arches = set()
    for alias, pin in sorted(pins.items()):
        name, version = pin[4:].rsplit("@", 1) if pin.startswith("npm:") else (alias, pin)
        meta = fetch(name, version)
        if any(meta.get(k) for k in ("dependencies", "optionalDependencies", "peerDependencies",
                                     "bundleDependencies", "bundledDependencies")):
            raise ValueError("binary package gained dependencies; recheck its packaging")
        if meta.get("os") != ["linux"] or meta.get("cpu") not in (["arm64"], ["x64"]):
            raise ValueError("unexpected binary package platform")
        arches.add(meta["cpu"][0])
        node = {"version": version, "resolved": meta["dist"]["tarball"], "integrity": meta["dist"]["integrity"],
                "os": meta["os"], "cpu": meta["cpu"], "optional": True}
        if alias != name:
            node["name"] = name
        for key in ("libc", "license", "engines", "bin"):
            if key in meta:
                node[key] = meta[key]
        entries["node_modules/" + alias] = node
    if arches != {"arm64", "x64"} or len(pins) != 2:
        raise ValueError("both Linux architecture packages are required")
    lock = {"name": package["name"], "lockfileVersion": 3, "requires": True, "packages": entries}
    validate_lock(package, lock)
    return lock


def fetch_agy_manifest():
    with build_opener(NoRedirect).open(AGY_MANIFEST_URL, timeout=12) as response:
        data = response.read(128 * 1024 + 1)
    if len(data) > 128 * 1024:
        raise ValueError("oversized agy manifest")
    return json.loads(data)


def refresh_agy(latest, fetch=fetch_agy_manifest):
    meta = fetch()
    if meta.get("version") != latest:
        raise ValueError(f"agy manifest version {meta.get('version')!r} did not match {latest!r}")
    url = meta.get("url") or meta.get("download_url") or meta.get("downloadUrl") or ""
    if not isinstance(url, str) or not AGY_URL.fullmatch(url):
        raise ValueError("agy manifest returned an unexpected download URL")
    sha512 = str(meta.get("sha512", "")).strip().lower()
    if not SHA512_HEX.fullmatch(sha512):
        raise ValueError("agy manifest returned an invalid sha512 checksum")
    release = {"version": latest, "url": url, "sha512": sha512}
    return (json.dumps(release, indent=2) + "\n").encode()


def refresh_npm(folder, current, latest):
    # Ignore local/project npm configuration. No lifecycle scripts or package
    # execution; only dependency metadata is fetched and locked.
    package = updated_package(json.loads((folder / "package.json").read_bytes()), current, latest)
    if folder.name in {"claude", "codex", "opencode"}:
        return tuple((json.dumps(x, indent=2) + "\n").encode() for x in (package, binary_lock(package)))
    with tempfile.TemporaryDirectory(prefix="ezbx-refresh-") as temp:
        work = Path(temp)
        (work / "package.json").write_text(json.dumps(package, indent=2) + "\n", encoding="utf-8")
        empty_config = work / "npmrc"
        empty_config.touch()
        env = {k: v for k, v in os.environ.items() if k.upper() in {"PATH", "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "HTTPS_PROXY",
                                                      "HTTP_PROXY", "NO_PROXY", "NODE_EXTRA_CA_CERTS"}}
        env.update(HOME=temp, USERPROFILE=temp, TMPDIR=temp)
        subprocess.run(
            ["npm", "install", "--package-lock-only", "--ignore-scripts", "--no-audit", "--no-fund",
             "--include=optional", "--lockfile-version=3", "--registry=https://registry.npmjs.org/",
             "--userconfig", str(empty_config), "--globalconfig", str(empty_config) + ".global",
             "--cache", str(work / "cache"), "--fetch-retries=1", "--fetch-timeout=30000"],
            cwd=work, env=env, check=True, timeout=180,
        )
        lock = (work / "package-lock.json").read_bytes()
        validate_lock(package, json.loads(lock))
        return (work / "package.json").read_bytes(), lock


def stage(root, report):
    if not isinstance(report, list):
        raise ValueError("expected an array from ezbx harness updates --json")
    changed = set()
    blocked = {}
    seen = set()
    for row in report:
        harness = row["id"]
        if not ID.fullmatch(harness) or harness in seen:
            raise ValueError("invalid or duplicate harness ID")
        seen.add(harness)
        folder = root / "harnesses" / harness
        source = folder / "manifest.json"
        manifest = json.loads(source.read_bytes())
        install = manifest["install"]
        if (manifest["id"] != harness or manifest["verified"]["status"] != "verified"
                or install["package"] != row["package"] or install["version"] != row["pinned"]):
            raise ValueError("report does not match the built-in verified harness: " + harness)
        if row["status"] != "update_available":
            print(f"{harness}: {row['status']} (pin kept)")
            continue
        current, latest = row["pinned"], row["latest"]
        if stable(latest) <= stable(current):
            raise ValueError("refusing a non-upgrade")
        if install["type"] == "binary" and harness == "agy":
            try:
                release_bytes = refresh_agy(latest)
            except (KeyError, ValueError, OSError) as exc:
                blocked[harness] = str(exc)
                print(f"{harness}: could not stage {latest}; pin kept ({exc})")
                continue
            install["version"] = latest
            manifest["verified"]["reverify"] = True
            (folder / "release.json").write_bytes(release_bytes)
            source.write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")
            changed.add(harness)
            print(f"{harness}: staged {current} -> {latest}; verification required")
            continue
        if install["type"] != "npm":
            # Hermes can only move once a suitable upstream wheel and a checked,
            # two-architecture hash lock exist. Never use a mutable source URL.
            print(f"{harness}: {latest} needs a new independently verified wheel lock; pin kept")
            continue
        try:
            package, lock = refresh_npm(folder, current, latest)
        except (KeyError, ValueError, OSError, subprocess.SubprocessError) as exc:
            blocked[harness] = str(exc)
            print(f"{harness}: could not stage {latest}; pin kept ({exc})")
            continue
        install["version"] = latest
        # Preserve the actual previously verified version and its evidence.
        manifest["verified"]["reverify"] = True
        (folder / "package.json").write_bytes(package)
        (folder / "package-lock.json").write_bytes(lock)
        source.write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")
        changed.add(harness)
        print(f"{harness}: staged {current} -> {latest}; verification required")
    if blocked:
        print("Updates requiring manual review: " + ", ".join(sorted(blocked)))
    return changed


def check_release(root):
    bad = []
    for file in sorted((root / "harnesses").glob("*/manifest.json")):
        info = json.loads(file.read_bytes())
        verified = info["verified"]
        if verified["status"] == "verified" and (verified["version"] != info["install"]["version"] or verified["reverify"]):
            bad.append(info["id"])
    if bad:
        raise ValueError("release blocked; verify the exact versions and update verification records for: " + ", ".join(bad))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check-release", action="store_true", help="refuse to publish candidate versions")
    parser.add_argument("--report", type=Path, help="JSON from the built-in registry checker")
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    try:
        if args.check_release:
            check_release(root)
        elif args.report:
            if args.report.stat().st_size > 128 * 1024:
                raise ValueError("oversized update report")
            stage(root, json.loads(args.report.read_bytes()))
        else:
            parser.error("choose --check-release or --report")
    except (KeyError, ValueError, TypeError, OSError, subprocess.SubprocessError) as exc:
        parser.exit(1, f"ezbx: {exc}\n")


if __name__ == "__main__":
    main()

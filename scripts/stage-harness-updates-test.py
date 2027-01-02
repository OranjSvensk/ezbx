#!/usr/bin/env python3
# Copyright (c) 2026 Ryan Ven
# SPDX-License-Identifier: Apache-2.0

import json
from pathlib import Path
import runpy
import tempfile
import unittest
from unittest.mock import patch

script = Path(__file__).with_name("stage-harness-updates.py")
stage = runpy.run_path(str(script))


class RefreshTests(unittest.TestCase):
    def test_architecture_aliases_are_upgraded_and_runtime_is_not(self):
        package = {"optionalDependencies": {
            "x": "npm:@openai/codex@0.1.14-linux-x64",
            "a": "npm:@openai/codex@0.1.14-linux-arm64",
            "runtime": "1.4.5",
        }}
        stage["updated_package"](package, "0.1.14", "0.2.0")
        self.assertEqual(package["optionalDependencies"], {
            "x": "npm:@openai/codex@0.2.0-linux-x64",
            "a": "npm:@openai/codex@0.2.0-linux-arm64",
            "runtime": "1.4.5",
        })

    def test_lock_accepts_both_artifacts_and_rejects_missing_or_untrusted(self):
        package = {"optionalDependencies": {"a": "2.0.0", "b": "2.0.0"}}
        artifact = {"resolved": "https://registry.npmjs.org/a/-/a-2.0.0.tgz", "integrity": "sha512-" + "A" * 86 + "=="}
        lock = {"lockfileVersion": 3, "packages": {"": package, "node_modules/a": artifact, "node_modules/b": artifact}}
        stage["validate_lock"](package, lock)
        lock["packages"]["node_modules/a"] = artifact | {"resolved": "http://registry.npmjs.org/a.tgz"}
        with self.assertRaisesRegex(ValueError, "non-registry"):
            stage["validate_lock"](package, lock)
        del lock["packages"]["node_modules/b"]
        with self.assertRaisesRegex(ValueError, "architecture artifact"):
            stage["validate_lock"](package, lock)

    def test_bundled_dependency_needs_its_tarball_parent(self):
        package = {"dependencies": {"a": "2.0.0"}}
        lock = {"lockfileVersion": 3, "packages": {
            "": package, "node_modules/a": {
                "resolved": "https://registry.npmjs.org/a/-/a.tgz", "integrity": "sha512-" + "A" * 86 + "==",
            }, "node_modules/a/node_modules/b": {"inBundle": True, "version": "1.0.0"},
        }}
        stage["validate_lock"](package, lock)
        lock["packages"]["node_modules/unrelated/node_modules/c"] = {"inBundle": True}
        with self.assertRaisesRegex(ValueError, "no registry-pinned parent"):
            stage["validate_lock"](package, lock)

    def test_binary_packages_require_exact_architecture_artifacts(self):
        package = {"name": "ezbx-harness", "optionalDependencies": {
            "codex-linux-x64": "npm:@openai/codex@0.3.0-linux-x64",
            "codex-linux-arm64": "npm:@openai/codex@0.3.0-linux-arm64",
        }}
        def fetch(name, version):
            return {"os": ["linux"], "cpu": [version.rsplit("-", 1)[1]],
                    "dist": {"tarball": "https://registry.npmjs.org/codex/-/codex.tgz", "integrity": "sha512-" + "A" * 86 + "=="}}
        lock = stage["binary_lock"](package, fetch)
        self.assertEqual(lock["packages"]["node_modules/codex-linux-arm64"]["version"], "0.3.0-linux-arm64")
        package["optionalDependencies"].pop("codex-linux-x64")
        with self.assertRaisesRegex(ValueError, "both Linux"):
            stage["binary_lock"](package, fetch)

    def test_candidate_does_not_rewrite_verification_and_blocks_release(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            folder = root / "harnesses/pi"
            folder.mkdir(parents=True)
            manifest = folder / "manifest.json"
            manifest.write_text(json.dumps({"id": "pi", "install": {"package": "pi", "type": "npm", "version": "1.0.0"},
                                            "verified": {"status": "verified", "version": "1.0.0", "reverify": False}}))
            stage["check_release"](root)
            report = [{"id": "pi", "package": "pi", "pinned": "1.0.0", "latest": "1.1.0", "status": "update_available"}]
            with patch.dict(stage["stage"].__globals__, {"refresh_npm": lambda *_: (b"test", b"lock")}):
                self.assertEqual(stage["stage"](root, report), {"pi"})
            now = json.loads(manifest.read_bytes())
            self.assertEqual(now["install"]["version"], "1.1.0")
            self.assertEqual(now["verified"]["version"], "1.0.0")
            self.assertIs(now["verified"]["reverify"], True)
            with self.assertRaisesRegex(ValueError, "release blocked"):
                stage["check_release"](root)

    def test_rejects_downgrade_or_nonstable_candidate(self):
        self.assertGreater(stage["stable"]("2026.12.16"), stage["stable"]("2026.11.6"))
        for value in ("latest", "1.0.0-rc.1", "https://example.com/pkg.tgz"):
            with self.assertRaises(ValueError):
                stage["stable"](value)

    def test_refresh_agy_and_stage_preserves_verified_record(self):
        valid_sha = "a" * 128
        valid_url = "https://storage.googleapis.com/antigravity-public/antigravity-cli/2.0.0-1/linux-x64/cli_linux_x64.tar.gz"
        raw = stage["refresh_agy"]("2.0.0", lambda: {"version": "2.0.0", "url": valid_url, "sha512": valid_sha})
        parsed = json.loads(raw)
        self.assertEqual(parsed, {"version": "2.0.0", "url": valid_url, "sha512": valid_sha})

        for bad in (
            {"version": "1.9.9", "url": valid_url, "sha512": valid_sha},
            {"version": "2.0.0", "url": "https://evil.example/agy.tar.gz", "sha512": valid_sha},
            {"version": "2.0.0", "url": valid_url, "sha512": "deadbeef"},
        ):
            with self.assertRaises(ValueError):
                stage["refresh_agy"]("2.0.0", lambda b=bad: b)

        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            folder = root / "harnesses/agy"
            folder.mkdir(parents=True)
            manifest = folder / "manifest.json"
            manifest.write_text(json.dumps({
                "id": "agy",
                "install": {"package": "antigravity-cli", "type": "binary", "version": "1.6.4", "lockfile": "release.json"},
                "verified": {"status": "verified", "version": "1.6.4", "reverify": False},
            }))
            report = [{"id": "agy", "package": "antigravity-cli", "pinned": "1.6.4", "latest": "2.0.0", "status": "update_available"}]
            with patch.dict(stage["stage"].__globals__, {"refresh_agy": lambda latest: raw}):
                self.assertEqual(stage["stage"](root, report), {"agy"})
            now = json.loads(manifest.read_bytes())
            self.assertEqual(now["install"]["version"], "2.0.0")
            self.assertEqual(now["verified"]["version"], "1.6.4")
            self.assertIs(now["verified"]["reverify"], True)
            self.assertEqual(json.loads((folder / "release.json").read_bytes()), parsed)


if __name__ == "__main__":
    unittest.main()

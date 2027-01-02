#!/usr/bin/env python3
# Copyright (c) 2026 Ryan Ven
# SPDX-License-Identifier: Apache-2.0

import json
from pathlib import Path
import runpy
import tempfile
import unittest

script = Path(__file__).with_name("check-harness-advisories.py")
mod = runpy.run_path(str(script))


class AdvisoryTests(unittest.TestCase):
    def test_severity_and_alias_preference(self):
        self.assertEqual(mod["classify_severity"]({"database_specific": {"severity": "CRITICAL"}}), "critical")
        self.assertEqual(mod["classify_severity"]({"database_specific": {"severity": "HIGH"}}), "high")
        self.assertEqual(mod["classify_severity"]({"database_specific": {"severity": "MEDIUM"}}), "moderate")
        self.assertEqual(mod["classify_severity"]({"severity": [{"score": "9.8"}]}), "critical")
        self.assertEqual(mod["classify_severity"]({"severity": [{"score": "7.5"}]}), "high")
        self.assertEqual(mod["classify_severity"]({"severity": [{"score": "5.0"}]}), "moderate")
        self.assertEqual(mod["classify_severity"]({"severity": [{"score": "2.1"}]}), "low")

        vuln = {"id": "GHSA-aaaa-bbbb-cccc", "aliases": ["PYSEC-2026-1", "CVE-2026-12345"]}
        self.assertEqual(mod["preferred_advisory_id"](vuln), "CVE-2026-12345")
        self.assertEqual(mod["preferred_advisory_id"]({"id": "GHSA-aaaa-bbbb-cccc"}), "GHSA-aaaa-bbbb-cccc")

    def test_lowest_fixed_version(self):
        vuln = {
            "affected": [{
                "package": {"ecosystem": "npm", "name": "@openai/codex"},
                "ranges": [{"events": [{"introduced": "0"}, {"fixed": "0.180.0"}, {"fixed": "0.175.0"}]}],
            }]
        }
        self.assertEqual(mod["lowest_fixed_version"](vuln, "npm", "@openai/codex", "0.171.0"), "0.175.0")
        self.assertIsNone(mod["lowest_fixed_version"](vuln, "npm", "@openai/codex", "0.180.0"))

    def test_evaluate_report_emits_mandatory_only_when_staged_fixes_high_or_critical(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            codex_dir = root / "harnesses/codex"
            codex_dir.mkdir(parents=True)
            (codex_dir / "manifest.json").write_text(json.dumps({
                "id": "codex",
                "install": {"type": "npm", "package": "@openai/codex", "version": "0.175.0"},
                "verified": {"status": "verified", "version": "0.171.0", "reverify": True},
            }), encoding="utf-8")

            pi_dir = root / "harnesses/pi"
            pi_dir.mkdir(parents=True)
            (pi_dir / "manifest.json").write_text(json.dumps({
                "id": "pi",
                "install": {"type": "npm", "package": "@earendil-works/pi-coding-agent", "version": "1.6.0"},
                "verified": {"status": "verified", "version": "1.5.0", "reverify": True},
            }), encoding="utf-8")

            report = {
                "codex": {"id": "codex", "pinned": "0.171.0", "latest": "0.175.0"},
                "pi": {"id": "pi", "pinned": "1.5.0", "latest": "1.6.0"},
            }

            def fake_batch(_url, payload):
                self.assertEqual(len(payload["queries"]), 2)
                return {"results": [{"vulns": [{"id": "GHSA-1111-2222-3333"}]}, {"vulns": [{"id": "GHSA-4444-5555-6666"}]}]}

            def fake_vuln(vid):
                if vid == "GHSA-1111-2222-3333":
                    return {
                        "id": vid,
                        "aliases": ["CVE-2026-9999"],
                        "database_specific": {"severity": "CRITICAL"},
                        "summary": "Remote command execution in sandbox wrapper",
                        "affected": [{
                            "package": {"ecosystem": "npm", "name": "@openai/codex"},
                            "ranges": [{"events": [{"introduced": "0"}, {"fixed": "0.175.0"}]}],
                        }],
                    }
                return {
                    "id": vid,
                    "database_specific": {"severity": "MODERATE"},
                    "summary": "Minor formatting bug",
                    "affected": [{
                        "package": {"ecosystem": "npm", "name": "@earendil-works/pi-coding-agent"},
                        "ranges": [{"events": [{"introduced": "0"}, {"fixed": "1.6.0"}]}],
                    }],
                }

            mandatory, findings = mod["evaluate"](root, report_by_id=report, batch_fn=fake_batch, vuln_fn=fake_vuln)
            self.assertEqual(len(findings), 2)
            self.assertEqual(list(mandatory.keys()), ["codex"])
            self.assertEqual(mandatory["codex"], {
                "mandatory": True,
                "minVersion": "0.175.0",
                "severity": "critical",
                "advisoryId": "CVE-2026-9999",
                "summary": "Remote command execution in sandbox wrapper",
            })

            # If the staged version is still below the fixed version, do not mark mandatory.
            (codex_dir / "manifest.json").write_text(json.dumps({
                "id": "codex",
                "install": {"type": "npm", "package": "@openai/codex", "version": "0.174.0"},
                "verified": {"status": "verified", "version": "0.171.0", "reverify": True},
            }), encoding="utf-8")
            mandatory2, _ = mod["evaluate"](root, report_by_id=report, batch_fn=fake_batch, vuln_fn=fake_vuln)
            self.assertEqual(mandatory2, {})


if __name__ == "__main__":
    unittest.main()

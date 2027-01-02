#!/usr/bin/env python3
# Copyright (c) 2026 Ryan Ven
# SPDX-License-Identifier: Apache-2.0

"""Query OSV for known vulnerabilities affecting ezbx's pinned harness packages."""
import argparse
import json
from pathlib import Path
import re
import sys
from urllib.parse import quote
from urllib.request import HTTPRedirectHandler, Request, build_opener

OSV_BATCH_URL = "https://api.osv.dev/v1/querybatch"
OSV_VULN_URL = "https://api.osv.dev/v1/vulns/"
MAX_RESPONSE_BYTES = 2 * 1024 * 1024
STABLE_RE = re.compile(r"[0-9]{1,8}(?:\.[0-9]{1,8}){1,5}\Z")
PIP_PIN_RE = re.compile(r"^\s*([A-Za-z0-9][A-Za-z0-9._-]*)==([0-9]+(?:\.[0-9]+){1,5})\b")
ADVISORY_ID_RE = re.compile(r"(?:CVE-\d{4}-\d{4,7}|GHSA-[0-9a-z]{4}-[0-9a-z]{4}-[0-9a-z]{4}|[A-Z0-9-]{4,40})\Z")
SEVERITY_RANK = {"low": 1, "moderate": 2, "high": 3, "critical": 4}


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def parse_version(value):
    if not isinstance(value, str) or not STABLE_RE.fullmatch(value):
        return None
    parts = [int(p) for p in value.split(".")]
    while len(parts) < 6:
        parts.append(0)
    return tuple(parts)


def classify_severity(vuln):
    """Map an OSV vulnerability object to critical, high, moderate, or low."""
    db_sev = str((vuln.get("database_specific") or {}).get("severity", "")).strip().upper()
    if db_sev == "CRITICAL":
        return "critical"
    if db_sev == "HIGH":
        return "high"
    if db_sev in {"MODERATE", "MEDIUM"}:
        return "moderate"
    if db_sev == "LOW":
        return "low"

    # Fall back to ecosystem_specific severity or numeric CVSS score if present.
    for aff in vuln.get("affected") or []:
        eco_sev = str((aff.get("ecosystem_specific") or {}).get("severity", "")).strip().upper()
        if eco_sev == "CRITICAL":
            return "critical"
        if eco_sev == "HIGH":
            return "high"
        if eco_sev in {"MODERATE", "MEDIUM"}:
            return "moderate"
        if eco_sev == "LOW":
            return "low"

    for entry in vuln.get("severity") or []:
        score = str(entry.get("score", "")).strip()
        try:
            num = float(score)
        except ValueError:
            continue
        if num >= 9.0:
            return "critical"
        if num >= 7.0:
            return "high"
        if num >= 4.0:
            return "moderate"
        return "low"
    return "moderate"


def preferred_advisory_id(vuln):
    aliases = [str(a).strip() for a in (vuln.get("aliases") or []) if isinstance(a, str)]
    for prefix in ("CVE-", "GHSA-"):
        for alias in sorted(aliases):
            if alias.startswith(prefix) and ADVISORY_ID_RE.fullmatch(alias):
                return alias
    vid = str(vuln.get("id", "")).strip()
    if ADVISORY_ID_RE.fullmatch(vid):
        return vid
    return ""


def lowest_fixed_version(vuln, ecosystem, package, pinned):
    cur = parse_version(pinned)
    if cur is None:
        return None
    best = None
    best_str = None
    for aff in vuln.get("affected") or []:
        pkg = aff.get("package") or {}
        if pkg.get("ecosystem") != ecosystem:
            continue
        if str(pkg.get("name", "")).lower() != package.lower():
            continue
        for rng in aff.get("ranges") or []:
            for ev in rng.get("events") or []:
                fixed = ev.get("fixed")
                fv = parse_version(fixed)
                if fv is not None and fv > cur and (best is None or fv < best):
                    best = fv
                    best_str = fixed
    return best_str


def collect_queries(root, report_by_id=None):
    """Collect (harness_id, ecosystem, package, version, is_root) tuples."""
    queries = []
    for manifest_path in sorted((root / "harnesses").glob("*/manifest.json")):
        manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
        if manifest.get("verified", {}).get("status") != "verified":
            continue
        hid = manifest["id"]
        install = manifest["install"]
        itype = install.get("type")
        pinned = install.get("version", "")
        if report_by_id and hid in report_by_id:
            pinned = report_by_id[hid]["pinned"]

        if itype == "npm":
            queries.append((hid, "npm", install["package"], pinned, True))
            pkg_json = manifest_path.parent / "package.json"
            if pkg_json.is_file() and not report_by_id:
                pkg = json.loads(pkg_json.read_text(encoding="utf-8"))
                for sec in ("dependencies", "optionalDependencies"):
                    for name, ver in sorted((pkg.get(sec) or {}).items()):
                        if ver == install.get("version") and name == install.get("package"):
                            continue
                        if isinstance(ver, str) and ver.startswith("npm:"):
                            rest = ver[4:]
                            if "@" in rest:
                                name, ver = rest.rsplit("@", 1)
                        if isinstance(ver, str) and STABLE_RE.fullmatch(ver):
                            queries.append((hid, "npm", name, ver, False))
        elif itype == "pip":
            req_path = manifest_path.parent / install.get("lockfile", "requirements.lock")
            if req_path.is_file():
                seen = set()
                for line in req_path.read_text(encoding="utf-8").splitlines():
                    m = PIP_PIN_RE.match(line)
                    if not m:
                        continue
                    pkg_name, ver = m.group(1), m.group(2)
                    key = (pkg_name.lower(), ver)
                    if key in seen:
                        continue
                    seen.add(key)
                    is_root = pkg_name.lower() == install.get("package", "").lower()
                    queries.append((hid, "PyPI", pkg_name, ver, is_root))
    return queries


def post_json(url, payload):
    data = json.dumps(payload).encode("utf-8")
    req = Request(
        url,
        data=data,
        method="POST",
        headers={"Content-Type": "application/json", "Accept": "application/json", "User-Agent": "ezbx-security-audit"},
    )
    with build_opener(NoRedirect).open(req, timeout=15) as resp:
        raw = resp.read(MAX_RESPONSE_BYTES + 1)
    if len(raw) > MAX_RESPONSE_BYTES:
        raise ValueError("oversized OSV batch response")
    return json.loads(raw)


def get_json(url):
    req = Request(url, headers={"Accept": "application/json", "User-Agent": "ezbx-security-audit"})
    with build_opener(NoRedirect).open(req, timeout=15) as resp:
        raw = resp.read(MAX_RESPONSE_BYTES + 1)
    if len(raw) > MAX_RESPONSE_BYTES:
        raise ValueError("oversized OSV vulnerability response")
    return json.loads(raw)


def summarize_text(vuln):
    raw = str(vuln.get("summary") or vuln.get("details") or "").strip()
    one_line = " ".join(raw.split())
    if len(one_line) > 160:
        one_line = one_line[:157].rstrip() + "..."
    return one_line


def evaluate(root, report_by_id=None, batch_fn=post_json, vuln_fn=None):
    if vuln_fn is None:
        vuln_fn = lambda vid: get_json(OSV_VULN_URL + quote(vid, safe=""))

    queries = collect_queries(root, report_by_id)
    if not queries:
        return {}, []

    payload = {
        "queries": [
            {"package": {"ecosystem": eco, "name": pkg}, "version": ver}
            for _, eco, pkg, ver, _ in queries
        ]
    }
    resp = batch_fn(OSV_BATCH_URL, payload)
    results = resp.get("results") or []
    if len(results) != len(queries):
        raise ValueError("OSV batch response length mismatch")

    staged_versions = {}
    for manifest_path in sorted((root / "harnesses").glob("*/manifest.json")):
        m = json.loads(manifest_path.read_text(encoding="utf-8"))
        staged_versions[m["id"]] = m["install"]["version"]

    vuln_cache = {}
    findings = []
    mandatory = {}

    for (hid, eco, pkg, ver, is_root), result in zip(queries, results):
        for stub in result.get("vulns") or []:
            vid = stub.get("id")
            if not isinstance(vid, str) or not vid:
                continue
            if vid not in vuln_cache:
                vuln_cache[vid] = vuln_fn(vid)
            vuln = vuln_cache[vid]
            sev = classify_severity(vuln)
            adv_id = preferred_advisory_id(vuln)
            fixed = lowest_fixed_version(vuln, eco, pkg, ver)
            summary = summarize_text(vuln)
            finding = {
                "harness": hid,
                "ecosystem": eco,
                "package": pkg,
                "version": ver,
                "severity": sev,
                "advisoryId": adv_id,
                "fixedVersion": fixed or "",
                "summary": summary,
            }
            findings.append(finding)

            if sev not in {"high", "critical"}:
                continue

            # When evaluating staged candidates (--report), emit mandatory=true
            # only if the staged version for that harness resolves the advisory.
            if report_by_id is not None:
                if not is_root:
                    continue
                staged = staged_versions.get(hid, "")
                sv = parse_version(staged)
                pv = parse_version(ver)
                fv = parse_version(fixed) if fixed else None
                if sv is None or pv is None or sv <= pv:
                    continue
                if fv is not None and sv < fv:
                    continue
                min_ver = fixed if (fv is not None and fv <= sv) else staged
                existing = mandatory.get(hid)
                if existing is None or SEVERITY_RANK[sev] > SEVERITY_RANK[existing["severity"]]:
                    mandatory[hid] = {
                        "mandatory": True,
                        "minVersion": min_ver,
                        "severity": sev,
                        "advisoryId": adv_id,
                        "summary": summary,
                    }

    return mandatory, findings


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", type=Path, default=Path(__file__).resolve().parents[1], help="repository root")
    parser.add_argument("--report", type=Path, help="optional JSON report from ezbx harness updates --json")
    parser.add_argument("--out", type=Path, required=True, help="output JSON path")
    parser.add_argument("--fail-on-high", action="store_true", help="exit 1 if any high or critical finding exists")
    args = parser.parse_args()

    report_by_id = None
    if args.report:
        rows = json.loads(args.report.read_text(encoding="utf-8"))
        report_by_id = {row["id"]: row for row in rows if isinstance(row, dict) and "id" in row}

    try:
        mandatory, findings = evaluate(args.root, report_by_id=report_by_id)
    except Exception as exc:
        print(f"check-harness-advisories: {exc}", file=sys.stderr)
        return 1

    args.out.parent.mkdir(parents=True, exist_ok=True)
    if report_by_id is not None:
        args.out.write_text(json.dumps(mandatory, indent=2) + "\n", encoding="utf-8")
        print(f"checked advisories: {len(findings)} finding(s), {len(mandatory)} mandatory staged fix(es)")
    else:
        args.out.write_text(json.dumps({"findings": findings}, indent=2) + "\n", encoding="utf-8")
        print(f"checked advisories: {len(findings)} finding(s)")

    if args.fail_on_high and any(f["severity"] in {"high", "critical"} for f in findings):
        for f in findings:
            if f["severity"] in {"high", "critical"}:
                print(
                    f"  [{f['severity'].upper()}] {f['harness']} ({f['package']}=={f['version']}): "
                    f"{f['advisoryId']} fixed={f['fixedVersion'] or 'unknown'} {f['summary']}",
                    file=sys.stderr,
                )
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

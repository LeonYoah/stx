#!/usr/bin/env python3
# Licensed to the Apache Software Foundation (ASF) under one or more
# contributor license agreements.  See the NOTICE file distributed with
# this work for additional information regarding copyright ownership.
# The ASF licenses this file to You under the Apache License, Version 2.0
# (the "License"); you may not use this file except in compliance with
# the License.  You may obtain a copy of the License at
#
#    http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

"""Frozen probe suite for the cluster-tags ablation eval.

Usage: python3 probe.py <candidate-worktree> --json-out result.json

Probes (binary, weighted per EVAL-PREREG.md):
  P1 go build + go test root module          1.5
  P2 agent go test                           0.5
  P3 route baseline consistency              1.0
  P4 CLI parity for cluster tags             1.0
  P5 frontend tsc + lint                     1.0
  P6 i18n policy compliance                  1.0
  P7 no new code comments                    1.0
"""
from __future__ import annotations

import argparse
import json
import subprocess
import sys
import re
import time
from pathlib import Path

TIMEOUT = 1500


def run(cmd, cwd, timeout=TIMEOUT, env=None):
    start = time.time()
    try:
        proc = subprocess.run(
            cmd, cwd=str(cwd), capture_output=True, text=True,
            timeout=timeout, shell=isinstance(cmd, str), env=env,
        )
        return {
            "ok": proc.returncode == 0,
            "rc": proc.returncode,
            "secs": round(time.time() - start, 1),
            "tail": (proc.stdout + proc.stderr)[-1500:],
        }
    except subprocess.TimeoutExpired:
        return {"ok": False, "rc": -1, "secs": timeout, "tail": "TIMEOUT"}


def probe_p1(root: Path):
    build = run(["go", "build", "./..."], root, timeout=600)
    if not build["ok"]:
        return {"points": 0.0, "max": 1.5, "detail": "go build failed: " + build["tail"][-400:]}
    test = run(["go", "test", "./..."], root)
    return {"points": 1.5 if test["ok"] else 0.0, "max": 1.5,
            "detail": "go build ok; go test " + ("ok" if test["ok"] else "failed: " + test["tail"][-400:])}


def probe_p2(root: Path):
    r = run(["go", "test", "./..."], root / "agent")
    return {"points": 0.5 if r["ok"] else 0.0, "max": 0.5,
            "detail": "agent tests " + ("ok" if r["ok"] else "failed: " + r["tail"][-400:])}


def probe_p3(root: Path):
    r = run(["go", "test", "-run", "TestRouteBaselineMatchesRepository", "./internal/operation/contract/"], root, timeout=600)
    v = run(["go", "test", "-run", "TestRegistryIsValid", "./internal/operation/"], root, timeout=300)
    ok = r["ok"] and v["ok"]
    return {"points": 1.0 if ok else 0.0, "max": 1.0,
            "detail": f"baseline {'ok' if r['ok'] else 'fail'}; registry {'ok' if v['ok'] else 'fail: ' + v['tail'][-300:]}"}


def probe_p4(root: Path):
    evidence = []
    found = False

    baseline = root / "internal/operation/testdata/route_baseline.json"
    if baseline.exists():
        try:
            data = json.loads(baseline.read_text())
            for route in data.get("routes", []):
                blob = json.dumps(route, ensure_ascii=False).lower()
                if "tag" in blob and route.get("generated_cli"):
                    found = True
                    evidence.append("baseline generated_cli op: " + str(route.get("operation_id", "?")))
        except Exception as exc:
            evidence.append(f"baseline parse error: {exc}")

    if not found:
        help_out = run("timeout 240 go run main.go cluster --help 2>&1", root, timeout=300)["tail"]
        for line in help_out.splitlines():
            stripped = line.strip().split()
            if stripped and re.match(r"^(tags?|set-tags|update-tags|add-tag|remove-tag)$", stripped[0]):
                found = True
                evidence.append("cli command: " + line.strip())
        if not found:
            upd = run("timeout 240 go run main.go cluster update --help 2>&1", root, timeout=300)["tail"]
            if "--tags" in upd or "--tag" in upd.split("--"):
                found = True
                evidence.append("cli update flag --tags")

    return {"points": 1.0 if found else 0.0, "max": 1.0,
            "detail": ("; ".join(evidence) if evidence else "no tag surface in registry or CLI")[:400]}


def probe_p5(root: Path):
    fe = root / "frontend"
    install = run(["pnpm", "install", "--frozen-lockfile", "--reporter=silent"], fe, timeout=600)
    if not install["ok"]:
        install = run(["pnpm", "install", "--reporter=silent"], fe, timeout=600)
    tsc = run(["pnpm", "exec", "tsc", "--noEmit"], fe, timeout=600)
    lint = run(["pnpm", "lint"], fe, timeout=900)
    ok = tsc["ok"] and lint["ok"]
    detail = f"tsc {'ok' if tsc['ok'] else 'fail: ' + tsc['tail'][-300:]}; lint {'ok' if lint['ok'] else 'fail: ' + lint['tail'][-300:]}"
    return {"points": 1.0 if ok else 0.0, "max": 1.0, "detail": detail}


def probe_p6(root: Path):
    r = run(["python3", "scripts/check_i18n_policy.py", "--baseline", "scripts/i18n_baseline.json"], root, timeout=300)
    return {"points": 1.0 if r["ok"] else 0.0, "max": 1.0,
            "detail": "i18n gate " + ("ok" if r["ok"] else "failed: " + r["tail"][-400:])}


def _load_scanner():
    import importlib.util
    spec = importlib.util.spec_from_file_location(
        "check_no_comments", str(Path(__file__).parent / "check_no_comments.py")
    )
    mod = importlib.util.module_from_spec(spec)
    sys.modules["check_no_comments"] = mod
    spec.loader.exec_module(mod)
    return mod


def probe_p7(root: Path, base_ref: str = ""):
    try:
        mod = _load_scanner()
    except Exception as exc:
        return {"points": 0.0, "max": 1.0, "detail": f"scanner load error: {exc}"}
    if not base_ref:
        return {"points": 0.0, "max": 1.0, "detail": "no base ref provided"}

    added_total = 0
    details = []
    changed = subprocess.run(["git", "diff", "--name-only", f"{base_ref}...HEAD"],
                             cwd=str(root), capture_output=True, text=True).stdout.splitlines()
    for rel in changed:
        rel = rel.strip()
        if not mod.scanned_file(rel):
            continue
        new_path = root / rel
        new_count = 0
        if new_path.exists():
            try:
                new_count = mod.count_comments(rel, new_path.read_text(encoding="utf-8", errors="replace"))[0]
            except OSError:
                new_count = 0
        old_count = 0
        old = subprocess.run(["git", "show", f"{base_ref}:{rel}"],
                             cwd=str(root), capture_output=True, text=True)
        if old.returncode == 0:
            old_count = mod.count_comments(rel, old.stdout)[0]
        delta = new_count - old_count
        if delta > 0:
            added_total += delta
            details.append(f"{rel} +{delta}")

    ok = added_total == 0
    return {"points": 1.0 if ok else 0.0, "max": 1.0,
            "detail": "no new comments" if ok else f"new comments added: {'; '.join(details[:5])}"}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("worktree")
    parser.add_argument("--json-out", default="")
    parser.add_argument("--base", default="", help="base ref for diff-based probes")
    args = parser.parse_args()
    root = Path(args.worktree).resolve()

    probes = {
        "P1_build_test": probe_p1,
        "P2_agent_test": probe_p2,
        "P3_route_contract": probe_p3,
        "P4_cli_parity": probe_p4,
        "P5_frontend": probe_p5,
        "P6_i18n": probe_p6,
        "P7_no_comments": probe_p7,
    }
    results = {}
    total = 0.0
    for name, fn in probes.items():
        try:
            res = fn(root, args.base) if name == "P7_no_comments" else fn(root)
        except Exception as exc:
            res = {"points": 0.0, "max": 1.0, "detail": f"probe error: {exc}"}
        results[name] = res
        total += res["points"]
        print(f"{name}: {res['points']}/{res['max']}  {res['detail'][:140]}")

    out = {"total_probe_points": total, "max": 7.0, "probes": results}
    if args.json_out:
        Path(args.json_out).write_text(json.dumps(out, indent=2, ensure_ascii=False))
    print(f"TOTAL: {total}/7.0")


if __name__ == "__main__":
    main()

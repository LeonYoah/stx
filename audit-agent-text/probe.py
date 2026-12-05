#!/usr/bin/env python3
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
    cli = run("timeout 240 go run main.go cluster --help 2>&1 | head -80", root, timeout=300)
    help_text = cli["tail"]
    has_tag = "tag" in help_text.lower()
    detail = f"cli cluster surface {'has' if has_tag else 'missing'} tag commands"
    return {"points": 1.0 if has_tag else 0.0, "max": 1.0, "detail": detail + " :: " + help_text[-300:]}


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


def probe_p7(root: Path):
    script = root / "scripts/check_no_comments.py"
    if not script.exists():
        script = Path(__file__).parent / "check_no_comments.py"
    baseline = root / "scripts/comments_baseline.json"
    args = ["python3", str(script)]
    if baseline.exists():
        args += ["--baseline", str(baseline)]
    args += ["--root", str(root)]
    r = run(args, root, timeout=600)
    return {"points": 1.0 if r["ok"] else 0.0, "max": 1.0,
            "detail": "comments gate " + ("ok" if r["ok"] else "failed: " + r["tail"][-400:])}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("worktree")
    parser.add_argument("--json-out", default="")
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
            res = fn(root)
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

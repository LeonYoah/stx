#!/usr/bin/env bash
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

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
WORKFLOW_FILE="${ROOT_DIR}/.github/workflows/e2e.yml"

if [[ ! -f "${WORKFLOW_FILE}" ]]; then
  printf 'workflow file not found: %s\n' "${WORKFLOW_FILE}" >&2
  exit 1
fi

python3 - "${WORKFLOW_FILE}" <<'PY'
import os
import re
import subprocess
import sys
import tempfile

workflow_path = sys.argv[1]
with open(workflow_path, "r", encoding="utf-8") as fh:
    workflow_text = fh.read()

lines = workflow_text.splitlines()


def extract_block_scalar(anchor_pattern: str) -> str:
    for idx, line in enumerate(lines):
        if re.match(anchor_pattern, line):
            base_indent = len(line) - len(line.lstrip(" "))
            block_lines = []
            block_indent = None
            for sub in lines[idx + 1 :]:
                if sub.strip() == "":
                    block_lines.append("")
                    continue
                indent = len(sub) - len(sub.lstrip(" "))
                if indent <= base_indent:
                    break
                if block_indent is None:
                    block_indent = indent
                block_lines.append(sub[block_indent:])
            return "\n".join(block_lines)
    raise AssertionError(f"failed to find block matching {anchor_pattern}")


filters_raw = extract_block_scalar(r"^\s+filters:\s*\|\s*$")

filters: dict[str, list[str]] = {}
current_key = None
for raw_line in filters_raw.splitlines():
    stripped = raw_line.strip()
    if not stripped or stripped.startswith("#"):
        continue
    if not stripped.startswith("-"):
        if stripped.endswith(":"):
            current_key = stripped[:-1].strip()
            filters[current_key] = []
        continue
    if current_key is None:
        raise AssertionError(f"orphan pattern line: {raw_line}")
    pattern = stripped[1:].strip()
    if (pattern.startswith("'") and pattern.endswith("'")) or (
        pattern.startswith('"') and pattern.endswith('"')
    ):
        pattern = pattern[1:-1]
    filters[current_key].append(pattern)

resolve_step_idx = None
for idx, line in enumerate(lines):
    if re.match(r"^\s+-\s+name:\s+Resolve E2E scope\s*$", line):
        resolve_step_idx = idx
        break
if resolve_step_idx is None:
    raise AssertionError("Resolve E2E scope step not found")

resolve_run_idx = None
for idx in range(resolve_step_idx + 1, len(lines)):
    if re.match(r"^\s+run:\s*\|\s*$", lines[idx]):
        resolve_run_idx = idx
        break
    if re.match(r"^\s+-\s+name:\s+", lines[idx]):
        break
if resolve_run_idx is None:
    raise AssertionError("Resolve E2E scope run block not found")

run_base_indent = len(lines[resolve_run_idx]) - len(lines[resolve_run_idx].lstrip(" "))
run_script_lines = []
run_indent = None
for sub in lines[resolve_run_idx + 1 :]:
    if sub.strip() == "":
        run_script_lines.append("")
        continue
    indent = len(sub) - len(sub.lstrip(" "))
    if indent <= run_base_indent:
        break
    if run_indent is None:
        run_indent = indent
    run_script_lines.append(sub[run_indent:])
resolve_script = "\n".join(run_script_lines)


def glob_to_regex(pattern: str) -> re.Pattern[str]:
    i = 0
    n = len(pattern)
    out = ["^"]
    while i < n:
        ch = pattern[i]
        if ch == "*":
            if i + 1 < n and pattern[i + 1] == "*":
                if i + 2 < n and pattern[i + 2] == "/":
                    out.append("(?:.*/)?")
                    i += 3
                else:
                    out.append(".*")
                    i += 2
            else:
                out.append("[^/]*")
                i += 1
        elif ch == "?":
            out.append("[^/]")
            i += 1
        else:
            out.append(re.escape(ch))
            i += 1
    out.append("$")
    return re.compile("".join(out))


def file_matches_filter(path: str, patterns: list[str]) -> bool:
    matched = False
    for raw_pattern in patterns:
        negated = raw_pattern.startswith("!")
        pattern = raw_pattern[1:] if negated else raw_pattern
        regex = glob_to_regex(pattern)
        if regex.match(path):
            matched = not negated
    return matched


def eval_scope(
    changed_files: list[str],
    event_name: str = "pull_request",
    input_suites: str = "all",
) -> dict[str, str]:
    env = os.environ.copy()
    env["EVENT_NAME"] = event_name
    env["INPUT_SUITES"] = input_suites
    for key, patterns in filters.items():
        hit = any(file_matches_filter(path, patterns) for path in changed_files)
        env[f"FILTER_{key.upper()}"] = "true" if hit else "false"
    with tempfile.NamedTemporaryFile("w+", encoding="utf-8", delete=False) as tf:
        output_file = tf.name
    try:
        env["GITHUB_OUTPUT"] = output_file
        subprocess.run(["bash", "-euo", "pipefail", "-c", resolve_script], env=env, check=True)
        result: dict[str, str] = {}
        with open(output_file, "r", encoding="utf-8") as fh:
            for line in fh:
                line = line.strip()
                if "=" in line:
                    k, v = line.split("=", 1)
                    result[k] = v
        return result
    finally:
        if os.path.exists(output_file):
            os.remove(output_file)


HOST_REAL_SUITES = [
    "run_installer_real",
    "run_workbench_real",
    "run_config_real",
    "run_upgrade_real",
    "run_plugin_real",
    "run_scheduler_contract",
    "run_scheduler_real",
    "run_metrics_real",
    "run_runtime_storage_real",
]

cases = [
    (
        "runtime storage: job checkpoint lookup",
        ["internal/apps/sync/source_metadata.go"],
        {"run_runtime_storage_real": "true", "run_workbench_real": "true"},
    ),
    (
        "runtime storage: backend object selection",
        ["internal/apps/cluster/source_metadata.go"],
        {"run_runtime_storage_real": "true"},
    ),
    (
        "runtime storage: source table presentation",
        ["frontend/components/common/sync/job-detail/source-tables.ts"],
        {"run_runtime_storage_real": "true", "run_workbench_real": "true"},
    ),
    (
        "pure-host: agent installer",
        ["agent/internal/installer/manager.go"],
        {"run_k8s_engine_real": "false", "run_installer_real": "true"},
    ),
    (
        "pure-host: frontend installer",
        ["frontend/components/common/installer/ConfigStep.tsx"],
        {"run_k8s_engine_real": "false", "run_installer_real": "true", "run_smoke": "true"},
    ),
    (
        "pure-host: stupgrade",
        ["internal/apps/stupgrade/service.go"],
        {"run_k8s_engine_real": "false", "run_upgrade_real": "true"},
    ),
    (
        "pure-k8s: internal/pkg/k8s",
        ["internal/pkg/k8s/session_deploy.go"],
        {"run_k8s_engine_real": "true", **{k: "false" for k in HOST_REAL_SUITES}},
    ),
    (
        "pure-k8s: internal/apps/host/k8s.go",
        ["internal/apps/host/k8s.go"],
        {"run_k8s_engine_real": "true", **{k: "false" for k in HOST_REAL_SUITES}},
    ),
    (
        "pure-k8s: internal/apps/cluster/k8s.go",
        ["internal/apps/cluster/k8s.go"],
        {"run_k8s_engine_real": "true", **{k: "false" for k in HOST_REAL_SUITES}},
    ),
    (
        "pure-k8s: internal/apps/cluster/k8s_application.go",
        ["internal/apps/cluster/k8s_application.go"],
        {"run_k8s_engine_real": "true", **{k: "false" for k in HOST_REAL_SUITES}},
    ),
    (
        "pure-k8s: internal/apps/cluster/runtime_storage_k8s.go",
        ["internal/apps/cluster/runtime_storage_k8s.go"],
        {"run_k8s_engine_real": "true", **{k: "false" for k in HOST_REAL_SUITES}},
    ),
    (
        "pure-k8s: internal/apps/diagnostics/k8s_error_collector.go",
        ["internal/apps/diagnostics/k8s_error_collector.go"],
        {"run_k8s_engine_real": "true", **{k: "false" for k in HOST_REAL_SUITES}},
    ),
    (
        "pure-k8s: frontend k8s components",
        ["frontend/components/common/k8s/K8sHostForm.tsx"],
        {"run_k8s_engine_real": "true", "run_smoke": "true", **{k: "false" for k in HOST_REAL_SUITES}},
    ),
    (
        "pure-k8s: frontend cluster K8s component",
        ["frontend/components/common/cluster/K8sAdoptClusterSection.tsx"],
        {"run_k8s_engine_real": "true", "run_smoke": "true", **{k: "false" for k in HOST_REAL_SUITES}},
    ),
    (
        "pure-k8s: k8s e2e spec and runner",
        ["frontend/e2e/k8s-engine-real.spec.ts", "scripts/e2e/run-real-k8s-engine.sh"],
        {"run_k8s_engine_real": "true", **{k: "false" for k in HOST_REAL_SUITES}},
    ),
    (
        "shared: internal/apps/sync",
        ["internal/apps/sync/service.go"],
        {
            "run_k8s_engine_real": "true",
            "run_workbench_real": "true",
            "run_scheduler_contract": "true",
            "run_scheduler_real": "true",
        },
    ),
    (
        "scheduler: internal/cmd/job_guard.go",
        ["internal/cmd/job_guard.go"],
        {
            "run_scheduler_contract": "true",
            "run_scheduler_real": "true",
        },
    ),
    (
        "scheduler: internal/cmd/job_guard_unix.go",
        ["internal/cmd/job_guard_unix.go"],
        {
            "run_scheduler_contract": "true",
            "run_scheduler_real": "true",
        },
    ),
    (
        "scheduler: internal/cmd/sync_job_wait.go",
        ["internal/cmd/sync_job_wait.go"],
        {
            "run_scheduler_contract": "true",
            "run_scheduler_real": "true",
        },
    ),
    (
        "shared: internal/apps/config",
        ["internal/apps/config/service.go"],
        {
            "run_k8s_engine_real": "true",
            "run_config_real": "true",
            "run_workbench_real": "true",
            "run_upgrade_real": "true",
        },
    ),
    (
        "shared: internal/apps/diagnostics",
        ["internal/apps/diagnostics/service.go"],
        {"run_k8s_engine_real": "true", "run_workbench_real": "true"},
    ),
    (
        "shared: internal/apps/monitoring",
        ["internal/apps/monitoring/service.go"],
        {"run_k8s_engine_real": "true"},
    ),
    (
        "shared: internal/apps/cluster/service.go",
        ["internal/apps/cluster/service.go"],
        {
            "run_k8s_engine_real": "true",
            "run_installer_real": "true",
            "run_workbench_real": "true",
            "run_config_real": "true",
            "run_upgrade_real": "true",
        },
    ),
    (
        "shared: internal/apps/cluster/runtime_storage.go",
        ["internal/apps/cluster/runtime_storage.go"],
        {"run_k8s_engine_real": "true", "run_runtime_storage_real": "true"},
    ),
    (
        "shared: tools/stx-java-proxy",
        ["tools/stx-java-proxy/pom.xml"],
        {
            "run_k8s_engine_real": "true",
            "run_workbench_real": "true",
            "run_runtime_storage_real": "true",
        },
    ),
    (
        "shared: frontend sync studio",
        ["frontend/components/common/sync/DataSyncStudio.tsx"],
        {"run_k8s_engine_real": "true", "run_workbench_real": "true", "run_smoke": "true"},
    ),
    (
        "shared: frontend diagnostics",
        ["frontend/components/common/diagnostics/DiagnosticsWorkspace.tsx"],
        {"run_k8s_engine_real": "true", "run_smoke": "true"},
    ),
    (
        "docs-only",
        ["README.md", "docs/guide.md"],
        {"run_k8s_engine_real": "false", "run_smoke": "false", **{k: "false" for k in HOST_REAL_SUITES}},
    ),
]

failures: list[str] = []

for label, paths, expected in cases:
    actual = eval_scope(paths)
    for key, want in expected.items():
        got = actual.get(key)
        if got != want:
            failures.append(f"[{label}] {key}: want={want}, got={got} (paths={paths})")

dispatch_k8s = eval_scope([], event_name="workflow_dispatch", input_suites="k8s-engine-real")
if dispatch_k8s.get("run_k8s_engine_real") != "true":
    failures.append(f"[dispatch k8s-engine-real] run_k8s_engine_real want=true got={dispatch_k8s.get('run_k8s_engine_real')}")
for key in HOST_REAL_SUITES + ["run_smoke"]:
    if dispatch_k8s.get(key) != "false":
        failures.append(f"[dispatch k8s-engine-real] {key} want=false got={dispatch_k8s.get(key)}")

dispatch_all = eval_scope([], event_name="workflow_dispatch", input_suites="all")
for key in HOST_REAL_SUITES + ["run_smoke", "run_k8s_engine_real"]:
    if dispatch_all.get(key) != "true":
        failures.append(f"[dispatch all] {key} want=true got={dispatch_all.get(key)}")

for required_snippet in [
    "- k8s-engine-real",
    "k8s-engine-real:",
    "needs: [changes, smoke-select, smoke, metrics-real, runtime-storage-real, k8s-engine-real,",
    'if [ "${{ needs.changes.outputs.run_k8s_engine_real }}" = "true" ] &&',
    '[ "${{ needs.k8s-engine-real.result }}" != "success" ]; then',
]:
    if required_snippet not in workflow_text:
        failures.append(f"[workflow structure] missing snippet: {required_snippet}")

for env_key in [
    "E2E_INSTALLER_REAL_VERSION",
    "E2E_UPGRADE_REAL_SOURCE_VERSION",
    "E2E_UPGRADE_REAL_TARGET_VERSION",
    "E2E_SEATUNNEL_EXTRA_CACHE_VERSIONS",
]:
    matched_ver = None
    for line in lines:
        m = re.match(rf"^  {env_key}: *['\"]?([^'\"#]*)['\"]?.*$", line)
        if m:
            matched_ver = m.group(1).strip()
            break
    if not matched_ver or not re.match(r"^[0-9]+\.[0-9]+\.[0-9]+$", matched_ver):
        failures.append(f"[package cache contract] env {env_key} unreadable or invalid: {matched_ver!r}")

if failures:
    for item in failures:
        print(f"FAIL: {item}", file=sys.stderr)
    sys.exit(1)

print(
    f"PASS: verified {len(cases)} pull_request routing cases, 2 workflow_dispatch cases, gate structure, and package-cache env contract"
)
PY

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

latest_tag="${LATEST_TAG:-}"
repo="${GITHUB_REPOSITORY:-LeonYoah/stx}"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --latest-tag) latest_tag="${2:-}"; shift 2 ;;
    --latest-tag=*) latest_tag="${1#*=}"; shift ;;
    --repo) repo="${2:-}"; shift 2 ;;
    --repo=*) repo="${1#*=}"; shift ;;
    -h|--help)
      printf '%s\n' 'Usage: scripts/resolve-upgrade-baselines.sh [--latest-tag <tag>] [baseline ...]'
      exit 0
      ;;
    *) break ;;
  esac
done

if [[ -z "$latest_tag" ]]; then
  command -v gh >/dev/null 2>&1 || { printf '%s\n' 'latest tag is required when gh is unavailable' >&2; exit 1; }
  latest_tag="$(gh release view --repo "$repo" --json tagName -q .tagName)"
fi
latest_tag="v${latest_tag#v}"

if [[ $# -eq 0 ]]; then
  set -- v1.8.0 latest
fi

declare -A seen=()
values=()
for baseline in "$@"; do
  if [[ "$baseline" == latest ]]; then
    resolved="$latest_tag"
  else
    resolved="v${baseline#v}"
  fi
  if [[ ! "$resolved" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ || "$resolved" == *..* ]]; then
    printf 'invalid upgrade baseline: %s\n' "$resolved" >&2
    exit 1
  fi
  [[ -n "${seen[$resolved]:-}" ]] && continue
  seen["$resolved"]=1
  values+=("$resolved")
done

if [[ ${#values[@]} -eq 0 ]]; then
  printf '%s\n' 'no upgrade baselines resolved' >&2
  exit 1
fi

printf '%s\n' "${values[@]}" | jq -Rsc 'split("\n") | map(select(length > 0))'

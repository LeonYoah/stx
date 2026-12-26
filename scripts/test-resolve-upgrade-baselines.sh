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

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
resolver="$ROOT_DIR/scripts/resolve-upgrade-baselines.sh"

same="$("$resolver" --latest-tag v1.8.0 v1.8.0 latest)"
[[ "$same" == '["v1.8.0"]' ]] || { printf 'same tag expansion failed: %s\n' "$same" >&2; exit 1; }

different="$("$resolver" --latest-tag v1.9.0 v1.8.0 latest)"
[[ "$different" == '["v1.8.0","v1.9.0"]' ]] || { printf 'different tag expansion failed: %s\n' "$different" >&2; exit 1; }

if "$resolver" --latest-tag 'v1.9.0/invalid' latest >/dev/null 2>&1; then
  printf '%s\n' 'invalid tag was accepted' >&2
  exit 1
fi

printf '%s\n' 'upgrade baseline expansion tests passed'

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

import argparse
import re
import sys

CJK_RE = re.compile(r"[一-鿿]")


def main() -> int:
    parser = argparse.ArgumentParser(description="Require Chinese in PR titles (squash-merge commit message policy).")
    parser.add_argument("--title", required=True)
    args = parser.parse_args()
    if CJK_RE.search(args.title):
        return 0
    print(f"[PR_TITLE_LANGUAGE] PR 标题需包含中文（提交信息使用中文）: {args.title!r}", file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())

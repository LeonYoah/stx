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

import subprocess
import tempfile
import textwrap
import unittest
from pathlib import Path

import scripts.check_no_plain_comments as comment_lint


class ScanTextTest(unittest.TestCase):
    def test_go_license_and_machine_directives_are_allowed(self):
        source = textwrap.dedent(
            '''
            // Licensed to the Apache Software Foundation (ASF) under one or more
            // contributor license agreements. Apache License, Version 2.0

            package demo

            //go:generate tool
            // @Router /api/v1/demo [get]
            func demo() {}
            '''
        ).lstrip()
        self.assertEqual(comment_lint.scan_text("internal/demo/demo.go", source), [])

    def test_go_plain_and_trailing_comments_are_detected(self):
        source = "package demo\n\n// plain\nfunc demo() {} // trailing\n"
        violations = comment_lint.scan_text("internal/demo/demo.go", source)
        self.assertEqual([v.line for v in violations], [3, 4])

    def test_tsx_comments_are_detected_but_eslint_directive_is_allowed(self):
        source = textwrap.dedent(
            '''
            export function Demo() {
              // eslint-disable-next-line no-alert
              alert('x')
              return <div>{/* plain */}</div>
            }
            '''
        ).lstrip()
        violations = comment_lint.scan_text("frontend/components/demo.tsx", source)
        self.assertEqual([v.line for v in violations], [4])

    def test_ts_regex_literals_with_slashes_and_quotes_do_not_false_positive(self):
        source = textwrap.dedent(
            r'''
            const lineComment = /\/\//;
            const urlStrip = value.replace(/^\/+|\/+$/g, '');
            const quotes = /["']/g;
            const clean = 'https://example.com';
            const flagged = 1; // plain
            '''
        ).lstrip()
        violations = comment_lint.scan_text("frontend/lib/demo.ts", source)
        self.assertEqual([v.line for v in violations], [5])

    def test_ts_template_interpolation_and_escaped_backticks(self):
        source = textwrap.dedent(
            r'''
            const escaped = `a\`b https://example.com`;
            const nested = `${ok ? `x` : 'y'}`;
            const bad = `${/* plain */ value}`;
            '''
        ).lstrip()
        violations = comment_lint.scan_text("frontend/lib/demo.ts", source)
        self.assertEqual([v.line for v in violations], [3])

    def test_tsx_apostrophe_and_url_in_jsx_text_do_not_corrupt_scanner(self):
        source = textwrap.dedent(
            '''
            export function Demo<T>(props: {items: T[]}) {
              return (
                <div>
                  Don't visit https://example.com directly
                  <span>{props.items.length}</span>
                  {/* plain */}
                </div>
              );
            }
            '''
        ).lstrip()
        violations = comment_lint.scan_text("frontend/components/demo.tsx", source)
        self.assertEqual([v.line for v in violations], [6])

    def test_css_url_is_not_treated_as_line_comment(self):
        source = textwrap.dedent(
            '''
            .hero {
              background-image: url(https://example.com/bg.png);
            }
            /* plain */
            '''
        ).lstrip()
        violations = comment_lint.scan_text("frontend/app/demo.css", source)
        self.assertEqual([v.line for v in violations], [4])

    def test_same_line_plain_and_directive_comment_is_still_detected(self):
        source = textwrap.dedent(
            '''
            /* eslint-disable
               no-console */
            /* plain */ const x = 1; // eslint-disable-line no-unused-vars
            '''
        ).lstrip()
        violations = comment_lint.scan_text("frontend/lib/demo.ts", source)
        self.assertEqual([v.line for v in violations], [3])

    def test_python_type_directive_is_allowed_and_plain_type_comment_detected(self):
        source = "#!/usr/bin/env python3\n# type: ignore\n# content-type: json\nvalue = 1  # plain\n"
        violations = comment_lint.scan_text("scripts/demo.py", source)
        self.assertEqual([v.line for v in violations], [3, 4])

    def test_shellcheck_directive_and_heredoc_are_allowed(self):
        source = textwrap.dedent(
            '''
            #!/bin/sh
            # shellcheck shell=bash
            cat <<'EOF'
            # not a shell comment
            EOF
            echo ok  # plain
            '''
        ).lstrip()
        violations = comment_lint.scan_text("scripts/demo.sh", source)
        self.assertEqual([v.line for v in violations], [6])

    def test_yaml_block_scalar_hash_is_allowed_and_yaml_comment_detected(self):
        source = textwrap.dedent(
            '''
            description: |
              # markdown heading inside yaml scalar
              line two
            name: demo # plain
            '''
        ).lstrip()
        violations = comment_lint.scan_text("charts/demo.yaml", source)
        self.assertEqual([v.line for v in violations], [4])

    def test_generated_header_comment_skips_file_but_code_literal_does_not(self):
        generated = "// Code generated by protoc-gen-go. DO NOT EDIT.\n// plain\npackage demo\n"
        self.assertEqual(comment_lint.scan_text("internal/proto/agent/agent.pb.go", generated), [])

        normal_with_literal = 'const marker = "do not edit or auto-generated";\n// plain\n'
        violations = comment_lint.scan_text("frontend/lib/demo.ts", normal_with_literal)
        self.assertEqual([v.line for v in violations], [2])

    def test_makefile_plain_comment_is_detected(self):
        source = "target:\n\techo ok  # plain\n"
        violations = comment_lint.scan_text("Makefile", source)
        self.assertEqual([v.line for v in violations], [2])


class ParseDiffAndScanTest(unittest.TestCase):
    def test_zero_sha_detection(self):
        self.assertTrue(comment_lint.is_zero_sha("0000000000000000000000000000000000000000"))
        self.assertFalse(comment_lint.is_zero_sha("0123456789abcdef0123456789abcdef01234567"))
        self.assertFalse(comment_lint.is_zero_sha(""))

    def test_parse_diff_tracks_added_line_numbers(self):
        diff = textwrap.dedent(
            '''
            diff --git a/a.go b/a.go
            --- a/a.go
            +++ b/a.go
            @@ -2,0 +3,2 @@
            +first
            +second
            @@ -8,0 +10 @@
            +third
            '''
        ).lstrip()
        self.assertEqual(comment_lint.parse_diff(diff), {"a.go": {3, 4, 10}})

    def test_cached_scan_reads_staged_blob_instead_of_working_tree(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            subprocess.run(["git", "init", "-q"], cwd=repo, check=True)
            subprocess.run(["git", "config", "user.email", "test@example.com"], cwd=repo, check=True)
            subprocess.run(["git", "config", "user.name", "Test"], cwd=repo, check=True)
            target = repo / "demo.go"
            target.write_text("package demo\n")
            subprocess.run(["git", "add", "demo.go"], cwd=repo, check=True)
            subprocess.run(["git", "commit", "-q", "-m", "init"], cwd=repo, check=True)

            target.write_text("package demo\n\n// staged comment\nfunc a() {}\n")
            subprocess.run(["git", "add", "demo.go"], cwd=repo, check=True)
            target.write_text("package demo\n\nfunc a() {}\n")

            args = comment_lint.parse_args([])
            violations = comment_lint.scan(repo, args)
            self.assertEqual([v.line for v in violations], [3])


if __name__ == "__main__":
    unittest.main()

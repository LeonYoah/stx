/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package k8s

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestRBACTemplatesParityWithFrontendTS(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("failed to locate test file path")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "../../.."))
	tsPath := filepath.Join(repoRoot, "frontend/lib/k8s-rbac-templates.ts")
	rawBytes, err := os.ReadFile(tsPath)
	if err != nil {
		t.Fatalf("read frontend RBAC templates %s: %v", tsPath, err)
	}
	tsSource := string(rawBytes)

	extractTSFunc := func(name string) string {
		marker := "function " + name + "("
		start := strings.Index(tsSource, marker)
		if start < 0 {
			t.Fatalf("TS function %s not found in %s", name, tsPath)
		}
		next := strings.Index(tsSource[start+len(marker):], "\nexport function ")
		if next < 0 {
			return tsSource[start:]
		}
		return tsSource[start : start+len(marker)+next]
	}

	backtickRe := regexp.MustCompile("(?s)`([^`]*)`")
	extractBackticks := func(body string) []string {
		matches := backtickRe.FindAllStringSubmatch(body, -1)
		out := make([]string, 0, len(matches))
		for _, m := range matches {
			out = append(out, m[1])
		}
		return out
	}

	rulesLiterals := extractBackticks(extractTSFunc("managerRoleRules"))
	if len(rulesLiterals) != 4 {
		t.Fatalf("unexpected backtick literal count in managerRoleRules: got %d, want 4", len(rulesLiterals))
	}
	tsCoreRules, tsDeleteBlock, tsSecretBlock, tsAppBlock := rulesLiterals[0], rulesLiterals[1], rulesLiterals[2], rulesLiterals[3]

	cpLiterals := extractBackticks(extractTSFunc("renderControlPlaneK8sRbacYaml"))
	if len(cpLiterals) != 1 {
		t.Fatalf("unexpected backtick literal count in renderControlPlaneK8sRbacYaml: got %d, want 1", len(cpLiterals))
	}
	tsMainTpl := cpLiterals[0]

	renderTSControlPlane := func(ns, mgr string, opts MinimalRBACOptions) string {
		rules := tsCoreRules
		if opts.IncludeDeleteRules {
			rules += tsDeleteBlock
		}
		if opts.IncludeSecretRules {
			rules += tsSecretBlock
		}
		if opts.IncludeAppSubmitRules {
			rules += tsAppBlock
		}
		out := strings.ReplaceAll(tsMainTpl, "${manager}", mgr)
		out = strings.ReplaceAll(out, "${ns}", ns)
		out = strings.ReplaceAll(out, "${managerRoleRules(options)}", rules)
		return strings.TrimSpace(out)
	}

	for _, del := range []bool{false, true} {
		for _, sec := range []bool{false, true} {
			for _, app := range []bool{false, true} {
				opts := MinimalRBACOptions{
					IncludeDeleteRules:    del,
					IncludeSecretRules:    sec,
					IncludeAppSubmitRules: app,
				}
				goYAML := strings.TrimSpace(RenderMinimalRBACYAMLWithOptions("seatunnel-parity", "stx-mgr", opts))
				tsYAML := renderTSControlPlane("seatunnel-parity", "stx-mgr", opts)
				if goYAML != tsYAML {
					t.Fatalf("Control-plane RBAC YAML drift for opts=%+v\n--- Go ---\n%s\n--- TS ---\n%s", opts, goYAML, tsYAML)
				}
			}
		}
	}

	runnerLiterals := extractBackticks(extractTSFunc("renderSeaTunnelRunnerK8sRbacYaml"))
	if len(runnerLiterals) != 1 {
		t.Fatalf("unexpected backtick literal count in renderSeaTunnelRunnerK8sRbacYaml: got %d, want 1", len(runnerLiterals))
	}
	tsRunnerYAML := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(runnerLiterals[0], "${runner}", "runner-x"), "${ns}", "seatunnel-parity"))
	goRunnerYAML := strings.TrimSpace(RenderSeaTunnelRunnerRBACYAML("seatunnel-parity", "runner-x"))
	if goRunnerYAML != tsRunnerYAML {
		t.Fatalf("Session runner RBAC YAML drift\n--- Go ---\n%s\n--- TS ---\n%s", goRunnerYAML, tsRunnerYAML)
	}

	appRunnerLiterals := extractBackticks(extractTSFunc("renderSeaTunnelAppRunnerK8sRbacYaml"))
	if len(appRunnerLiterals) != 1 {
		t.Fatalf("unexpected backtick literal count in renderSeaTunnelAppRunnerK8sRbacYaml: got %d, want 1", len(appRunnerLiterals))
	}
	tsAppRunnerYAML := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(appRunnerLiterals[0], "${appSA}", "app-sa-x"), "${ns}", "seatunnel-parity"))
	goAppRunnerYAML := strings.TrimSpace(RenderSeaTunnelAppRunnerRBACYAML("seatunnel-parity", "app-sa-x"))
	if goAppRunnerYAML != tsAppRunnerYAML {
		t.Fatalf("Application runner RBAC YAML drift\n--- Go ---\n%s\n--- TS ---\n%s", goAppRunnerYAML, tsAppRunnerYAML)
	}
}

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

// TestRBACTemplatesParityWithFrontendTS 确保 Go 控制面与前端 TS 渲染的 K8s RBAC YAML 模板逐字节对齐，
// 防止未来仅修改一侧导致用户从页面复制的授权清单与后端校验/提交权限漂移。
// TestRBACTemplatesParityWithFrontendTS enforces byte-for-byte parity between Go RBAC templates and
// frontend/lib/k8s-rbac-templates.ts so UI-copied manifests never drift from backend RBAC checks.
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
		marker := "export function " + name + "("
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

	// 1. Control-plane YAML across all 8 combinations of (delete, secret, appSubmit)
	cpBody := extractTSFunc("renderControlPlaneK8sRbacYaml")
	cpLiterals := extractBackticks(cpBody)
	// Expected backtick literals in renderControlPlaneK8sRbacYaml:
	// [0] delete block, [1] secret block, [2] appSubmit block, [3] optionalYaml wrapper, [4] main YAML template
	if len(cpLiterals) != 5 {
		t.Fatalf("unexpected backtick literal count in renderControlPlaneK8sRbacYaml: got %d, want 5", len(cpLiterals))
	}
	tsDeleteBlock, tsSecretBlock, tsAppBlock, tsMainTpl := cpLiterals[0], cpLiterals[1], cpLiterals[2], cpLiterals[4]

	renderTSControlPlane := func(ns, mgr string, opts MinimalRBACOptions) string {
		var blocks []string
		if opts.IncludeDeleteRules {
			blocks = append(blocks, tsDeleteBlock)
		}
		if opts.IncludeSecretRules {
			blocks = append(blocks, tsSecretBlock)
		}
		if opts.IncludeAppSubmitRules {
			blocks = append(blocks, tsAppBlock)
		}
		optionalYaml := ""
		if len(blocks) > 0 {
			optionalYaml = "\n" + strings.Join(blocks, "\n")
		}
		out := strings.ReplaceAll(tsMainTpl, "${manager}", mgr)
		out = strings.ReplaceAll(out, "${ns}", ns)
		out = strings.ReplaceAll(out, "${optionalYaml}", optionalYaml)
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

	// 2. Session Runner RBAC YAML
	runnerLiterals := extractBackticks(extractTSFunc("renderSeaTunnelRunnerK8sRbacYaml"))
	if len(runnerLiterals) != 1 {
		t.Fatalf("unexpected backtick literal count in renderSeaTunnelRunnerK8sRbacYaml: got %d, want 1", len(runnerLiterals))
	}
	tsRunnerYAML := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(runnerLiterals[0], "${runner}", "runner-x"), "${ns}", "seatunnel-parity"))
	goRunnerYAML := strings.TrimSpace(RenderSeaTunnelRunnerRBACYAML("seatunnel-parity", "runner-x"))
	if goRunnerYAML != tsRunnerYAML {
		t.Fatalf("Session runner RBAC YAML drift\n--- Go ---\n%s\n--- TS ---\n%s", goRunnerYAML, tsRunnerYAML)
	}

	// 3. Application Runner RBAC YAML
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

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

package config

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestExternalURLDirectReadsStayWithinAllowlist(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("failed to resolve caller path")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
	internalDir := filepath.Join(repoRoot, "internal")

	allowlist := map[string]bool{
		"internal/config/config.go":              true,
		"internal/router/router.go":              true,
		"internal/tlsbootstrap/bootstrap.go":     true,
		"internal/apps/cluster/k8s_precheck.go":  true,
		"internal/apps/sync/engine_events.go":    true,
		"internal/apps/sync/service.go":          true,
	}

	var violations []string
	fset := token.NewFileSet()
	err := filepath.WalkDir(internalDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, relErr := filepath.Rel(repoRoot, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if allowlist[rel] {
			return nil
		}

		fileAST, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return parseErr
		}
		ast.Inspect(fileAST, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if sel.Sel != nil && sel.Sel.Name == "GetExternalURL" {
				pos := fset.Position(sel.Pos())
				violations = append(violations, rel+":"+itoa(pos.Line)+" calls GetExternalURL directly")
			}
			if sel.Sel != nil && sel.Sel.Name == "ExternalURL" {
				if sub, ok := sel.X.(*ast.SelectorExpr); ok && sub.Sel != nil && sub.Sel.Name == "App" {
					pos := fset.Position(sel.Pos())
					violations = append(violations, rel+":"+itoa(pos.Line)+" reads App.ExternalURL directly")
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk internal dir: %v", err)
	}
	if len(violations) > 0 {
		t.Fatalf("direct reads of config.GetExternalURL/App.ExternalURL outside allowlist:\n%s\nUse host.Service endpoint resolvers (ResolveAgentEndpoint, ResolveAgentAssetBaseURL, ResolveVMCallbackBaseURL) or wire through router.go.", strings.Join(violations, "\n"))
	}
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

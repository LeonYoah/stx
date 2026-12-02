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

package audit

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var auditRecordFuncs = map[string]struct{}{"RecordFromGin": {}, "RecordFromGinNoUser": {}}

var auditLabelFields = map[string]string{"action": "actions", "resourceType": "resourceTypes"}

func keyName(key *ast.Ident, ok bool) string {
	if !ok {
		return ""
	}
	return key.Name
}

type auditLabelUse struct {
	group string
	value string
	pos   string
}

func TestAuditActionAndResourceTypeLabelsExist(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	uses := collectAuditLabelUses(t, filepath.Join(root, "internal"))
	if len(uses) == 0 {
		t.Fatal("no audit record calls found; the scanner is broken")
	}
	for _, locale := range []string{"zh", "en"} {
		labels := loadAuditLabels(t, filepath.Join(root, "frontend", "lib", "i18n", "locales", locale+".json"))
		var missing []string
		seen := map[string]struct{}{}
		for _, use := range uses {
			key := use.group + "." + strings.ReplaceAll(use.value, ".", "_")
			if _, ok := labels[key]; ok {
				continue
			}
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			missing = append(missing, "audit."+key+" ("+use.pos+")")
		}
		sort.Strings(missing)
		if len(missing) > 0 {
			t.Errorf("%s.json is missing audit labels:\n  %s", locale, strings.Join(missing, "\n  "))
		}
	}
}

func loadAuditLabels(t *testing.T, path string) map[string]struct{} {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc struct {
		Audit map[string]json.RawMessage `json:"audit"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	labels := map[string]struct{}{}
	for _, group := range []string{"actions", "resourceTypes"} {
		var values map[string]string
		if err := json.Unmarshal(doc.Audit[group], &values); err != nil {
			t.Fatalf("parse audit.%s in %s: %v", group, path, err)
		}
		for key, value := range values {
			if strings.TrimSpace(value) != "" {
				labels[group+"."+key] = struct{}{}
			}
		}
	}
	return labels
}

func collectAuditLabelUses(t *testing.T, dir string) []auditLabelUse {
	t.Helper()
	var uses []auditLabelUse
	packages := map[string][]*ast.File{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return parseErr
		}
		packages[filepath.Dir(path)] = append(packages[filepath.Dir(path)], file)
		return nil
	})
	if err != nil {
		t.Fatalf("scan %s: %v", dir, err)
	}
	for _, files := range packages {
		consts := packageStringConsts(files)
		for _, file := range files {
			ast.Inspect(file, func(node ast.Node) bool {
				if kv, ok := node.(*ast.KeyValueExpr); ok {
					key, isIdent := kv.Key.(*ast.Ident)
					group, tracked := auditLabelFields[keyName(key, isIdent)]
					if tracked {
						if value, ok := stringValue(kv.Value, consts); ok && value != "" {
							pos := fset.Position(kv.Pos())
							uses = append(uses, auditLabelUse{group: group, value: value, pos: filepath.Base(pos.Filename) + ":" + strconv.Itoa(pos.Line)})
						}
					}
					return true
				}
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				name := calleeName(call.Fun)
				if _, ok := auditRecordFuncs[name]; !ok {
					return true
				}
				const offset = 4
				if len(call.Args) < offset+2 {
					return true
				}
				pos := fset.Position(call.Pos())
				where := filepath.Base(pos.Filename) + ":" + strconv.Itoa(pos.Line)
				if value, ok := stringValue(call.Args[offset], consts); ok && value != "" {
					uses = append(uses, auditLabelUse{group: "actions", value: value, pos: where})
				}
				if value, ok := stringValue(call.Args[offset+1], consts); ok && value != "" {
					uses = append(uses, auditLabelUse{group: "resourceTypes", value: value, pos: where})
				}
				return true
			})
		}
	}
	return uses
}

func calleeName(expr ast.Expr) string {
	switch fn := expr.(type) {
	case *ast.SelectorExpr:
		return fn.Sel.Name
	case *ast.Ident:
		return fn.Name
	}
	return ""
}

func packageStringConsts(files []*ast.File) map[string]string {
	consts := map[string]string{}
	for _, file := range files {
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				value, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, ident := range value.Names {
					if i >= len(value.Values) {
						continue
					}
					if lit, ok := value.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						if unquoted, err := strconv.Unquote(lit.Value); err == nil {
							consts[ident.Name] = unquoted
						}
					}
				}
			}
		}
	}
	return consts
}

func stringValue(expr ast.Expr, consts map[string]string) (string, bool) {
	switch value := expr.(type) {
	case *ast.BasicLit:
		if value.Kind != token.STRING {
			return "", false
		}
		unquoted, err := strconv.Unquote(value.Value)
		return unquoted, err == nil
	case *ast.Ident:
		resolved, ok := consts[value.Name]
		return resolved, ok
	}
	return "", false
}

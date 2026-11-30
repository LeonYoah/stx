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

package cmd

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type cmdFuncSummary struct {
	name       string
	file       string
	registered map[string]struct{}
	checked    map[string]string
	callees    map[string]struct{}
	callers    map[string]struct{}
}

func TestNoFlagNameDriftInCmdPackage(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	funcs := map[string]*cmdFuncSummary{}

	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, parseErr := parser.ParseFile(fset, file, nil, 0)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", file, parseErr)
		}
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || fn.Recv != nil {
				continue
			}
			summary := &cmdFuncSummary{
				name:       fn.Name.Name,
				file:       file,
				registered: map[string]struct{}{},
				checked:    map[string]string{},
				callees:    map[string]struct{}{},
				callers:    map[string]struct{}{},
			}
			inspectCmdFuncBody(fset, fn.Body, summary)
			funcs[summary.name] = summary
		}
	}

	for _, fn := range funcs {
		for callee := range fn.callees {
			if target, exists := funcs[callee]; exists {
				target.callers[fn.name] = struct{}{}
			}
		}
	}

	transitiveRegistered := func(start string) map[string]struct{} {
		out := map[string]struct{}{}
		visited := map[string]bool{}
		var walk func(name string)
		walk = func(name string) {
			if visited[name] {
				return
			}
			visited[name] = true
			node, ok := funcs[name]
			if !ok {
				return
			}
			for flag := range node.registered {
				out[flag] = struct{}{}
			}
			for callee := range node.callees {
				walk(callee)
			}
		}
		walk(start)
		return out
	}

	transitiveChecked := func(start string) map[string]string {
		out := map[string]string{}
		visited := map[string]bool{}
		var walk func(name string)
		walk = func(name string) {
			if visited[name] {
				return
			}
			visited[name] = true
			node, ok := funcs[name]
			if !ok {
				return
			}
			for flag, loc := range node.checked {
				if _, exists := out[flag]; !exists {
					out[flag] = loc
				}
			}
			for callee := range node.callees {
				walk(callee)
			}
		}
		walk(start)
		return out
	}

	for name, fn := range funcs {
		if len(fn.callers) > 0 && len(fn.registered) == 0 {
			continue
		}
		reg := transitiveRegistered(name)
		checked := transitiveChecked(name)
		for flag, loc := range checked {
			if _, exists := reg[flag]; !exists {
				t.Errorf("flag %q checked at %s in %s is not registered on the command", flag, loc, name)
			}
		}
	}
}

func inspectCmdFuncBody(fset *token.FileSet, body *ast.BlockStmt, summary *cmdFuncSummary) {
	ast.Inspect(body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		if ident, ok := call.Fun.(*ast.Ident); ok {
			summary.callees[ident.Name] = struct{}{}
			switch ident.Name {
			case "setChangedString", "setChangedInt", "setChangedBool":
				if len(call.Args) >= 3 {
					if name, ok := unquoteStringLit(call.Args[2]); ok {
						summary.checked[name] = fset.Position(call.Pos()).String()
					}
				}
			case "mustGetStringFlag", "resolveFileReferenceFlag":
				if len(call.Args) >= 2 {
					if name, ok := unquoteStringLit(call.Args[1]); ok {
						summary.checked[name] = fset.Position(call.Pos()).String()
					}
				}
			}
			return true
		}

		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		method := sel.Sel.Name
		switch method {
		case "bindString", "bindCSV", "bindInt", "bindInt64", "bindBool":
			if len(call.Args) >= 3 {
				if name, ok := unquoteStringLit(call.Args[2]); ok {
					summary.registered[name] = struct{}{}
				}
			}
		case "bindIntAliases":
			if len(call.Args) >= 4 {
				if name, ok := unquoteStringLit(call.Args[2]); ok {
					summary.registered[name] = struct{}{}
				}
				if comp, ok := call.Args[3].(*ast.CompositeLit); ok {
					for _, elt := range comp.Elts {
						if alias, ok := unquoteStringLit(elt); ok {
							summary.registered[alias] = struct{}{}
						}
					}
				}
			}
		}

		if !isFlagSetSelector(sel.X) {
			return true
		}
		if method == "Changed" {
			if len(call.Args) >= 1 {
				if name, ok := unquoteStringLit(call.Args[0]); ok {
					summary.checked[name] = fset.Position(call.Pos()).String()
				}
			}
			return true
		}
		if strings.HasSuffix(method, "Var") || strings.HasSuffix(method, "VarP") {
			if len(call.Args) >= 2 {
				if name, ok := unquoteStringLit(call.Args[1]); ok {
					summary.registered[name] = struct{}{}
				}
			}
			return true
		}
		switch method {
		case "String", "Bool", "Int", "Int64", "Uint", "Uint64", "Duration", "StringSlice", "UintSlice", "StringArray":
			if len(call.Args) >= 1 {
				if name, ok := unquoteStringLit(call.Args[0]); ok {
					summary.registered[name] = struct{}{}
				}
			}
		}
		return true
	})
}

func isFlagSetSelector(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	return sel.Sel.Name == "Flags" || sel.Sel.Name == "PersistentFlags"
}

func unquoteStringLit(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return value, true
}

func TestClusterK8sAppCobraTreeFlagsAndHelp(t *testing.T) {
	root := newRootCommand(func() error { return nil })

	symmetricFlags := []string{
		"name", "description", "cluster-code", "host-id", "k8s-namespace",
		"image", "version", "service-account", "access-mode",
		"external-base-url", "stx-callback-url", "enable-event-channel", "enable-hazelcast-rest-v1", "expose-master-node-port",
		"image-pull-policy", "image-pull-strategy", "image-pull-secrets", "checkpoint-pvc", "secret-ref",
		"startup-timeout-millis",
		"master-cpu", "master-memory", "master-port", "master-http-port",
		"worker-count", "worker-cpu", "worker-memory", "worker-slots",
		"ephemeral-retention-hours", "java-proxy-mode", "java-proxy-port", "java-proxy-node-port",
		"request-file",
	}
	for _, sub := range []string{"k8s-app-template-create", "k8s-app-template-update"} {
		cmd, remaining, err := root.Find([]string{"cluster", sub})
		if err != nil || len(remaining) != 0 {
			t.Fatalf("missing command cluster %s: err=%v remaining=%v", sub, err, remaining)
		}
		for _, flag := range symmetricFlags {
			if cmd.Flags().Lookup(flag) == nil {
				t.Errorf("command %s missing expected flag --%s", cmd.CommandPath(), flag)
			}
		}
	}

	cleanupCmd, remaining, err := root.Find([]string{"cluster", "k8s-ephemeral-cleanup"})
	if err != nil || len(remaining) != 0 {
		t.Fatalf("missing k8s-ephemeral-cleanup: err=%v remaining=%v", err, remaining)
	}
	for _, flag := range []string{"parent-cluster-id", "cluster-id", "older-than-hours", "only-expired", "all", "delete-k8s-jobs", "request-file"} {
		if cleanupCmd.Flags().Lookup(flag) == nil {
			t.Errorf("k8s-ephemeral-cleanup missing flag --%s", flag)
		}
	}

	var helpBuf bytes.Buffer
	cleanupCmd.SetOut(&helpBuf)
	if err := cleanupCmd.Help(); err != nil {
		t.Fatalf("cleanup help failed: %v", err)
	}
	helpText := helpBuf.String()
	for _, snippet := range []string{"--parent-cluster-id", "--older-than-hours", "--all", "only_expired=true"} {
		if !strings.Contains(helpText, snippet) {
			t.Fatalf("k8s-ephemeral-cleanup help missing %q:\n%s", snippet, helpText)
		}
	}

	resetCmd, remaining, err := root.Find([]string{"cluster", "k8s-app-config-reset"})
	if err != nil || len(remaining) != 0 {
		t.Fatalf("missing k8s-app-config-reset: err=%v remaining=%v", err, remaining)
	}
	for _, flag := range []string{"file-name", "request-file", "confirm", "idempotency-key", "confirmation-id"} {
		if resetCmd.Flags().Lookup(flag) == nil {
			t.Errorf("k8s-app-config-reset missing flag --%s", flag)
		}
	}
}

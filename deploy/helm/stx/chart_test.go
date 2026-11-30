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

package stx

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"gopkg.in/yaml.v3"
)

type chartRule struct {
	APIGroups []string `yaml:"apiGroups"`
	Resources []string `yaml:"resources"`
	Verbs     []string `yaml:"verbs"`
}

type chartDoc struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Rules    []chartRule `yaml:"rules"`
	Subjects []struct {
		Kind      string `yaml:"kind"`
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"subjects"`
}

func renderChart(t *testing.T, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm binary not available")
	}
	base := []string{"template", "stx", ".", "-n", "stx"}
	out, err := exec.Command("helm", append(base, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	return string(out)
}

func parseDocs(t *testing.T, body string) []chartDoc {
	t.Helper()
	var docs []chartDoc
	for _, part := range strings.Split(body, "\n---") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		var d chartDoc
		if err := yaml.Unmarshal([]byte(part), &d); err != nil {
			t.Fatalf("unmarshal doc: %v\n%s", err, part)
		}
		docs = append(docs, d)
	}
	return docs
}

func expectedRules(t *testing.T, opts k8s.MinimalRBACOptions) []chartRule {
	t.Helper()
	rendered := k8s.RenderMinimalRBACYAMLWithOptions("ns-target", "stx-sa", opts)
	for _, d := range parseDocs(t, rendered) {
		if d.Kind == "Role" {
			return d.Rules
		}
	}
	t.Fatal("no Role doc in RenderMinimalRBACYAMLWithOptions output")
	return nil
}

func rolesOf(docs []chartDoc) []chartDoc {
	var out []chartDoc
	for _, d := range docs {
		if d.Kind == "Role" {
			out = append(out, d)
		}
	}
	return out
}

func bindingsOf(docs []chartDoc) []chartDoc {
	var out []chartDoc
	for _, d := range docs {
		if d.Kind == "RoleBinding" {
			out = append(out, d)
		}
	}
	return out
}

func TestChartRBACMatchesGoMinimalRules(t *testing.T) {
	out := renderChart(t, "--set", "rbac.targetNamespaces={seatunnel-e2e-session,stx-team}")
	if strings.Contains(out, "pods/proxy") || strings.Contains(out, "services/proxy") {
		t.Fatal("rendered chart must not contain proxy subresources")
	}
	docs := parseDocs(t, out)
	roles := rolesOf(docs)
	if len(roles) != 2 {
		t.Fatalf("expected 2 Roles, got %d", len(roles))
	}
	want := expectedRules(t, k8s.MinimalRBACOptions{})
	nss := map[string]bool{}
	for _, r := range roles {
		nss[r.Metadata.Namespace] = true
		if !reflect.DeepEqual(r.Rules, want) {
			t.Fatalf("role %s/%s rules mismatch with RenderMinimalRBACYAMLWithOptions defaults", r.Metadata.Namespace, r.Metadata.Name)
		}
	}
	if !nss["seatunnel-e2e-session"] || !nss["stx-team"] {
		t.Fatalf("expected roles in both target namespaces, got %v", nss)
	}
	for _, b := range bindingsOf(docs) {
		if len(b.Subjects) != 1 || b.Subjects[0].Kind != "ServiceAccount" || b.Subjects[0].Namespace != "stx" {
			t.Fatalf("RoleBinding subject must be the release-namespace ServiceAccount: %+v", b.Subjects)
		}
	}
}

func TestChartRBACOptionalBlocks(t *testing.T) {
	out := renderChart(t,
		"--set", "rbac.allowDelete=true",
		"--set", "rbac.allowSecrets=true",
		"--set", "rbac.allowApplication=true",
	)
	if strings.Contains(out, "pods/proxy") || strings.Contains(out, "services/proxy") {
		t.Fatal("rendered chart must not contain proxy subresources")
	}
	roles := rolesOf(parseDocs(t, out))
	if len(roles) != 1 {
		t.Fatalf("expected 1 Role for release namespace, got %d", len(roles))
	}
	want := expectedRules(t, k8s.MinimalRBACOptions{
		IncludeDeleteRules:    true,
		IncludeSecretRules:    true,
		IncludeAppSubmitRules: true,
	})
	if !reflect.DeepEqual(roles[0].Rules, want) {
		t.Fatal("role rules mismatch with RenderMinimalRBACYAMLWithOptions full options")
	}
}

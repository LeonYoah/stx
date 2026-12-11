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
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

type parsedYAMLDoc struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Rules []struct {
		APIGroups []string `yaml:"apiGroups"`
		Resources []string `yaml:"resources"`
		Verbs     []string `yaml:"verbs"`
	} `yaml:"rules"`
	RoleRef struct {
		Kind string `yaml:"kind"`
		Name string `yaml:"name"`
	} `yaml:"roleRef"`
	Subjects []struct {
		Kind      string `yaml:"kind"`
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"subjects"`
}

func decodeYAMLDocs(t *testing.T, content string) []parsedYAMLDoc {
	t.Helper()
	dec := yaml.NewDecoder(bytes.NewBufferString(content))
	var docs []parsedYAMLDoc
	for {
		var doc parsedYAMLDoc
		err := dec.Decode(&doc)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("decode yaml failed: %v", err)
		}
		if doc.Kind != "" {
			docs = append(docs, doc)
		}
	}
	return docs
}

func docCoversRule(doc parsedYAMLDoc, group, resource string, verb string) bool {
	for _, r := range doc.Rules {
		hasGroup := false
		for _, g := range r.APIGroups {
			if g == group {
				hasGroup = true
				break
			}
		}
		if !hasGroup {
			continue
		}
		hasResource := false
		for _, res := range r.Resources {
			if res == resource {
				hasResource = true
				break
			}
		}
		if !hasResource {
			continue
		}
		for _, v := range r.Verbs {
			if v == verb {
				return true
			}
		}
	}
	return false
}

func TestRenderMinimalRBACYAML(t *testing.T) {
	raw := RenderMinimalRBACYAML("seatunnel-prod", "stx-manager")
	docs := decodeYAMLDocs(t, raw)
	var managerRole parsedYAMLDoc
	foundManagerSA := false
	for _, doc := range docs {
		if doc.Kind == "ClusterRole" || doc.Kind == "ClusterRoleBinding" {
			t.Fatalf("control-plane template must not contain %s", doc.Kind)
		}
		if doc.Kind == "ServiceAccount" && doc.Metadata.Name == DefaultSTXManagerServiceAccount {
			foundManagerSA = true
			if doc.Metadata.Namespace != "seatunnel-prod" {
				t.Fatalf("manager SA namespace=%q want seatunnel-prod", doc.Metadata.Namespace)
			}
		}
		if doc.Kind == "ServiceAccount" && doc.Metadata.Name == DefaultSeaTunnelRunnerServiceAccount {
			t.Fatalf("control-plane template must not bundle %s", DefaultSeaTunnelRunnerServiceAccount)
		}
		if doc.Kind == "Role" && doc.Metadata.Name == "stx-manager-role" {
			managerRole = doc
		}
	}
	if !foundManagerSA {
		t.Fatalf("expected %s ServiceAccount", DefaultSTXManagerServiceAccount)
	}
	for _, rule := range RBACRequiredRules {
		res := rule.Resource
		if rule.Subresource != "" {
			res = rule.Resource + "/" + rule.Subresource
		}
		if !docCoversRule(managerRole, rule.Group, res, rule.Verb) {
			t.Fatalf("control-plane role missing required rule group=%q resource=%q verb=%q", rule.Group, res, rule.Verb)
		}
	}

	if docCoversRule(managerRole, "batch", "jobs", "delete") || docCoversRule(managerRole, "", "events", "list") || docCoversRule(managerRole, "", "pods", "create") {
		t.Fatalf("control-plane role must not contain unused batch/jobs, events, or pods create rules")
	}
	for _, grpRes := range [][2]string{{"apps", "statefulsets"}, {"apps", "deployments"}, {"", "services"}, {"", "configmaps"}, {"", "pods"}, {"", "secrets"}} {
		if docCoversRule(managerRole, grpRes[0], grpRes[1], "delete") {
			t.Fatalf("default control-plane role must not require delete on %s", grpRes[1])
		}
	}
	if docCoversRule(managerRole, "", "secrets", "get") || docCoversRule(managerRole, "", "services/proxy", "get") || docCoversRule(managerRole, "", "pods/proxy", "get") {
		t.Fatalf("default control-plane role must not include secrets or proxy subresources")
	}
	if cmd := RenderTokenCommand("seatunnel-prod"); cmd != "kubectl -n seatunnel-prod create token stx-manager --duration=87600h" {
		t.Fatalf("unexpected token command: %q", cmd)
	}

	bare := RenderMinimalRBACYAMLWithOptions("seatunnel-prod", "stx-manager", MinimalRBACOptions{})
	if strings.Contains(bare, DefaultSeaTunnelRunnerServiceAccount) || strings.Contains(bare, "services/proxy") || strings.Contains(bare, "pods/proxy") || strings.Contains(bare, `resources: ["secrets"]`) || strings.Contains(bare, `"delete"`) {
		t.Fatalf("expected bare control-plane YAML without optional blocks, got:\n%s", bare)
	}
	fullOpt := RenderMinimalRBACYAMLWithOptions("seatunnel-prod", "ops-stx", MinimalRBACOptions{
		IncludeDeleteRules: true,
		IncludeSecretRules: true,
	})
	if strings.Contains(fullOpt, DefaultSeaTunnelRunnerServiceAccount) {
		t.Fatalf("control-plane YAML must never include %s", DefaultSeaTunnelRunnerServiceAccount)
	}
	var optRole parsedYAMLDoc
	for _, doc := range decodeYAMLDocs(t, fullOpt) {
		if doc.Kind == "Role" && doc.Metadata.Name == "ops-stx-role" {
			optRole = doc
		}
	}
	if !docCoversRule(optRole, "apps", "statefulsets", "delete") || !docCoversRule(optRole, "", "secrets", "create") || !docCoversRule(optRole, "", "pods", "delete") {
		t.Fatalf("expected delete and secrets rules when enabled via options")
	}
	if docCoversRule(optRole, "", "services/proxy", "get") || docCoversRule(optRole, "", "pods/proxy", "get") {
		t.Fatalf("control-plane YAML must never include services/proxy or pods/proxy")
	}
	if kcCmd := RenderKubeconfigCommand("seatunnel-prod", "ops-stx"); !strings.Contains(kcCmd, "create token ops-stx --duration=87600h") || !strings.Contains(kcCmd, "certificate-authority-data") || !strings.Contains(kcCmd, "cat <<EOF > stx-kubeconfig.yaml") {
		t.Fatalf("unexpected kubeconfig cmd: %q", kcCmd)
	}
}

func TestRenderSeaTunnelRunnerRBACYAML(t *testing.T) {
	raw := RenderSeaTunnelRunnerRBACYAML("seatunnel-prod", "st-runner")
	if strings.Contains(raw, DefaultSTXManagerServiceAccount) || strings.Contains(raw, "ClusterRole") {
		t.Fatalf("runner template must not reference %s or ClusterRole", DefaultSTXManagerServiceAccount)
	}
	docs := decodeYAMLDocs(t, raw)
	var runnerRole parsedYAMLDoc
	foundSA, foundBinding := false, false
	for _, doc := range docs {
		if doc.Kind == "ServiceAccount" && doc.Metadata.Name == "st-runner" && doc.Metadata.Namespace == "seatunnel-prod" {
			foundSA = true
		}
		if doc.Kind == "Role" && doc.Metadata.Name == "st-runner-role" {
			runnerRole = doc
		}
		if doc.Kind == "RoleBinding" && doc.Metadata.Name == "st-runner-binding" {
			if doc.RoleRef.Name != "st-runner-role" || len(doc.Subjects) != 1 || doc.Subjects[0].Name != "st-runner" {
				t.Fatalf("unexpected runner binding: %+v", doc)
			}
			foundBinding = true
		}
	}
	if !foundSA || !foundBinding || runnerRole.Kind == "" {
		t.Fatalf("expected standalone runner SA/Role/RoleBinding")
	}
	for _, readRes := range []string{"endpoints", "pods", "services"} {
		for _, verb := range []string{"get", "list", "watch"} {
			if !docCoversRule(runnerRole, "", readRes, verb) {
				t.Fatalf("runner role missing %s %s", readRes, verb)
			}
		}
	}
	for _, forbidden := range []string{"secrets", "statefulsets", "deployments", "roles", "rolebindings"} {
		for _, v := range []string{"get", "list", "create", "update", "delete"} {
			if docCoversRule(runnerRole, "", forbidden, v) || docCoversRule(runnerRole, "apps", forbidden, v) {
				t.Fatalf("runner role must not grant %s %s", forbidden, v)
			}
		}
	}
}

func TestParseBearerTokenServiceAccountAndErrorClassification(t *testing.T) {

	jwt := "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJzeXN0ZW06c2VydmljZWFjY291bnQ6c2VhdHVubmVsLWZ1bGw6c3R4LW1hbmFnZXItZnVsbCJ9.sig"
	ns, sa := ParseBearerTokenServiceAccount(jwt)
	if ns != "seatunnel-full" || sa != "stx-manager-full" {
		t.Fatalf("got (%q, %q), want (seatunnel-full, stx-manager-full)", ns, sa)
	}
	if ns2, sa2 := ParseBearerTokenServiceAccount("truncated-only-one-segment"); ns2 != "" || sa2 != "" {
		t.Fatalf("expected empty for truncated token, got (%q, %q)", ns2, sa2)
	}
	if got := ClassifyK8sError(context.DeadlineExceeded); got != "timeout" {
		t.Fatalf("DeadlineExceeded -> %q, want timeout", got)
	}
	if got := ClassifyK8sError(apierrors.NewUnauthorized("the server has asked for the client to provide credentials")); got != "unauthorized" {
		t.Fatalf("Unauthorized -> %q, want unauthorized", got)
	}
}

func TestDeployAndUninstall_SingleNamespaceMinimalRBAC(t *testing.T) {
	client := fake.NewSimpleClientset(&corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: DefaultSeaTunnelRunnerServiceAccount, Namespace: "ns-min"},
	})
	client.PrependReactor("get", "namespaces", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "namespaces"}, "ns-min", nil)
	})
	for _, res := range []string{"roles", "rolebindings", "serviceaccounts"} {
		resourceName := res
		client.PrependReactor("create", resourceName, func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: resourceName}, "forbidden", nil)
		})
	}
	client.PrependReactor("get", "roles", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: rbacv1.GroupName, Resource: "roles"}, "forbidden", nil)
	})
	client.PrependReactor("get", "rolebindings", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: rbacv1.GroupName, Resource: "rolebindings"}, "forbidden", nil)
	})

	mgr := newTestManager(client)
	sm := NewSessionManager(mgr)
	cfg := testSessionConfig()
	cfg.Namespace = "ns-min"
	cfg.ServiceAccount = DefaultSeaTunnelRunnerServiceAccount

	if _, err := sm.Deploy(context.Background(), &DeployOptions{
		Config:      cfg,
		ClusterCode: "min",
		ClusterID:   9,
		CreateRBAC:  false,
	}); err != nil {
		t.Fatalf("deploy under single-namespace minimal RBAC failed: %v", err)
	}

	masterSTS, err := client.AppsV1().StatefulSets("ns-min").Get(context.Background(), "min-master", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get master sts: %v", err)
	}
	if masterSTS.Spec.Template.Spec.ServiceAccountName != DefaultSeaTunnelRunnerServiceAccount {
		t.Fatalf("master SA=%q want %q", masterSTS.Spec.Template.Spec.ServiceAccountName, DefaultSeaTunnelRunnerServiceAccount)
	}
	if masterSTS.Spec.Template.Spec.AutomountServiceAccountToken != nil {
		t.Fatalf("custom SA should leave AutomountServiceAccountToken nil, got %v", *masterSTS.Spec.Template.Spec.AutomountServiceAccountToken)
	}

	if err := sm.Uninstall(context.Background(), cfg, "min"); err != nil {
		t.Fatalf("uninstall under single-namespace minimal RBAC failed: %v", err)
	}
	if _, err := client.AppsV1().StatefulSets("ns-min").Get(context.Background(), "min-master", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected master statefulset to be deleted, got %v", err)
	}
	if _, err := client.CoreV1().ServiceAccounts("ns-min").Get(context.Background(), DefaultSeaTunnelRunnerServiceAccount, metav1.GetOptions{}); err != nil {
		t.Fatalf("runner SA must remain intact after uninstall: %v", err)
	}

	cfgEmptySA := testSessionConfig()
	cfgEmptySA.Namespace = "ns-min"
	cfgEmptySA.ServiceAccount = ""
	if _, err := sm.Deploy(context.Background(), &DeployOptions{
		Config:      cfgEmptySA,
		ClusterCode: "min2",
		ClusterID:   10,
		CreateRBAC:  false,
	}); err != nil {
		t.Fatalf("deploy with empty SA and CreateRBAC=false failed: %v", err)
	}
	sts2, err := client.AppsV1().StatefulSets("ns-min").Get(context.Background(), "min2-master", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get sts2: %v", err)
	}
	if strings.TrimSpace(sts2.Spec.Template.Spec.ServiceAccountName) != "" {
		t.Fatalf("expected empty ServiceAccountName when CreateRBAC=false and SA unset, got %q", sts2.Spec.Template.Spec.ServiceAccountName)
	}
	if sts2.Spec.Template.Spec.AutomountServiceAccountToken == nil || *sts2.Spec.Template.Spec.AutomountServiceAccountToken {
		t.Fatalf("expected AutomountServiceAccountToken=false when SA unset, got %v", sts2.Spec.Template.Spec.AutomountServiceAccountToken)
	}
}

func TestRenderAppSubmitAndAppRunnerRBACYAML(t *testing.T) {
	controlPlaneYAML := RenderMinimalRBACYAMLWithOptions("ns-app", "stx-manager", MinimalRBACOptions{
		IncludeAppSubmitRules: true,
	})
	docs := decodeYAMLDocs(t, controlPlaneYAML)
	var managerRole parsedYAMLDoc
	for _, doc := range docs {
		if doc.Kind == "Role" && doc.Metadata.Name == "stx-manager-role" {
			managerRole = doc
		}
	}
	for _, want := range []struct{ group, res, verb string }{
		{"", "services", "patch"},
		{"", "services", "delete"},
		{"", "configmaps", "patch"},
		{"apps", "replicasets", "get"},
		{"batch", "jobs", "get"},
		{"batch", "jobs", "list"},
		{"batch", "jobs", "create"},
		{"batch", "jobs", "patch"},
		{"batch", "jobs", "delete"},
		{"", "pods", "delete"},
		{"", "pods", "deletecollection"},
		{"", "events", "list"},
		{"", "secrets", "get"},
		{"", "secrets", "create"},
		{"", "secrets", "delete"},
	} {
		if !docCoversRule(managerRole, want.group, want.res, want.verb) {
			t.Fatalf("app-submit control-plane role missing %s/%s:%s", want.group, want.res, want.verb)
		}
	}
	for _, forbidden := range []struct{ group, res, verb string }{
		{"", "persistentvolumeclaims", "get"},
		{"", "pods/proxy", "get"},
		{"", "services/proxy", "get"},
		{"apps", "statefulsets", "delete"},
		{"apps", "deployments", "delete"},
		{"", "configmaps", "delete"},
		{"", "secrets", "list"},
		{"", "secrets", "update"},
	} {
		if docCoversRule(managerRole, forbidden.group, forbidden.res, forbidden.verb) {
			t.Fatalf("app-submit role must not include %s/%s:%s", forbidden.group, forbidden.res, forbidden.verb)
		}
	}

	withDeleteYAML := RenderMinimalRBACYAMLWithOptions("ns-app", "stx-manager", MinimalRBACOptions{
		IncludeDeleteRules:    true,
		IncludeAppSubmitRules: true,
	})
	var delRole parsedYAMLDoc
	for _, doc := range decodeYAMLDocs(t, withDeleteYAML) {
		if doc.Kind == "Role" && doc.Metadata.Name == "stx-manager-role" {
			delRole = doc
		}
	}
	for _, want := range []struct{ group, res, verb string }{
		{"batch", "jobs", "delete"},
		{"", "pods", "delete"},
		{"", "pods", "deletecollection"},
		{"", "services", "delete"},
		{"", "configmaps", "delete"},
	} {
		if !docCoversRule(delRole, want.group, want.res, want.verb) {
			t.Fatalf("delete-enabled control-plane role missing %s/%s:%s", want.group, want.res, want.verb)
		}
	}

	appRunnerYAML := RenderSeaTunnelAppRunnerRBACYAML("ns-app", "seatunnel-application")
	appDocs := decodeYAMLDocs(t, appRunnerYAML)
	var appRole parsedYAMLDoc
	foundSA := false
	for _, doc := range appDocs {
		if doc.Kind == "ServiceAccount" && doc.Metadata.Name == "seatunnel-application" && doc.Metadata.Namespace == "ns-app" {
			foundSA = true
		}
		if doc.Kind == "Role" && doc.Metadata.Name == "seatunnel-application-role" {
			appRole = doc
		}
	}
	if !foundSA {
		t.Fatalf("expected seatunnel-application ServiceAccount in ns-app")
	}
	for _, want := range []struct{ group, res, verb string }{
		{"", "pods", "get"},
		{"", "pods", "create"},
		{"", "pods", "list"},
		{"", "pods", "watch"},
		{"", "pods", "delete"},
		{"", "pods", "deletecollection"},
		{"batch", "jobs", "get"},
	} {
		if !docCoversRule(appRole, want.group, want.res, want.verb) {
			t.Fatalf("app runner role missing %s/%s:%s", want.group, want.res, want.verb)
		}
	}
	if docCoversRule(appRole, "", "services", "patch") {
		t.Fatalf("app runner role must not include services:patch")
	}
}

func TestRenderNamespaceGrantYAML(t *testing.T) {
	content := RenderNamespaceGrantYAML("seatunnel-prod", "stx-system", "stx", MinimalRBACOptions{
		IncludeDeleteRules:    true,
		IncludeSecretRules:    true,
		IncludeAppSubmitRules: true,
	})
	if strings.Contains(content, "pods/proxy") || strings.Contains(content, "services/proxy") {
		t.Fatalf("namespace grant must not include proxy subresources")
	}
	docs := decodeYAMLDocs(t, content)
	if len(docs) != 2 {
		t.Fatalf("expected exactly Role+RoleBinding docs, got %d", len(docs))
	}
	var role, binding parsedYAMLDoc
	for _, doc := range docs {
		if doc.Kind == "ServiceAccount" {
			t.Fatalf("namespace grant must not emit a ServiceAccount document")
		}
		switch doc.Kind {
		case "Role":
			role = doc
		case "RoleBinding":
			binding = doc
		default:
			t.Fatalf("unexpected doc kind %q", doc.Kind)
		}
	}
	if role.Metadata.Name != "stx-role" || role.Metadata.Namespace != "seatunnel-prod" {
		t.Fatalf("unexpected role meta: %+v", role.Metadata)
	}
	if !docCoversRule(role, "", "pods", "list") || !docCoversRule(role, "apps", "statefulsets", "patch") {
		t.Fatalf("role must include core manager rules")
	}
	if !docCoversRule(role, "apps", "statefulsets", "delete") || !docCoversRule(role, "", "secrets", "create") || !docCoversRule(role, "batch", "jobs", "create") {
		t.Fatalf("role must include optional rule blocks")
	}
	if binding.Metadata.Name != "stx-binding" || binding.Metadata.Namespace != "seatunnel-prod" {
		t.Fatalf("unexpected binding meta: %+v", binding.Metadata)
	}
	if len(binding.Subjects) != 1 || binding.Subjects[0].Kind != "ServiceAccount" || binding.Subjects[0].Name != "stx" || binding.Subjects[0].Namespace != "stx-system" {
		t.Fatalf("subject must point at the release namespace serviceaccount: %+v", binding.Subjects)
	}
	if binding.RoleRef.Name != "stx-role" {
		t.Fatalf("roleRef must reference the role: %+v", binding.RoleRef)
	}

	minimal := RenderNamespaceGrantYAML("seatunnel-prod", "stx-system", "stx", MinimalRBACOptions{})
	minimalDocs := decodeYAMLDocs(t, minimal)
	for _, doc := range minimalDocs {
		if doc.Kind == "Role" {
			if docCoversRule(doc, "", "secrets", "create") || docCoversRule(doc, "batch", "jobs", "create") {
				t.Fatalf("minimal grant must not include optional rules")
			}
		}
	}
}

func TestRenderNamespaceGrantYAMLFixedSnapshot(t *testing.T) {
	const expected = `apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: stx-role
  namespace: seatunnel-prod
rules:
  # --- Core runtime and deployment permissions ---
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["get", "list"]
  - apiGroups: ["metrics.k8s.io"]
    resources: ["pods"]
    verbs: ["get", "list"]
  - apiGroups: [""]
    resources: ["pods/log"]
    verbs: ["get"]
  - apiGroups: [""]
    resources: ["services", "configmaps"]
    verbs: ["get", "list", "create", "update", "patch"]
  - apiGroups: [""]
    resources: ["serviceaccounts"]
    verbs: ["get", "list"]
  - apiGroups: ["apps"]
    resources: ["statefulsets", "deployments"]
    verbs: ["get", "list", "create", "update", "patch"]
  - apiGroups: ["apps"]
    resources: ["replicasets"]
    verbs: ["get", "list"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: stx-binding
  namespace: seatunnel-prod
subjects:
  - kind: ServiceAccount
    name: stx
    namespace: stx-system
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: stx-role
`
	if got := RenderNamespaceGrantYAML("seatunnel-prod", "stx-system", "stx", MinimalRBACOptions{}); got != expected {
		t.Fatalf("namespace grant snapshot mismatch:\n%s", got)
	}
}

func TestRenderNodeMetricsClusterRoleYAML(t *testing.T) {
	out := RenderNodeMetricsClusterRoleYAML("stx-manager", "seatunnel")
	for _, want := range []string{
		"kind: ClusterRole",
		`resources: ["nodes", "nodes/proxy"]`,
		`verbs: ["get", "list"]`,
		"kind: ClusterRoleBinding",
		"namespace: seatunnel",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in output:\n%s", want, out)
		}
	}
}

func TestMinimalRBACIncludesMetricsGroup(t *testing.T) {
	out := RenderMinimalRBACYAML("seatunnel")
	if !strings.Contains(out, `apiGroups: ["metrics.k8s.io"]`) {
		t.Errorf("minimal rbac missing metrics.k8s.io group:\n%s", out)
	}
}

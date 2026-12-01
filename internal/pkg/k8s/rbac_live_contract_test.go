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
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	authenticationv1 "k8s.io/api/authentication/v1"
	authv1 "k8s.io/api/authorization/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8syaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/clientcmd"
)

type rbacRuleExpectation struct {
	group    string
	resource string
	verb     string
}

func decodeTypedRBACObjects(t *testing.T, content string) ([]*corev1.ServiceAccount, []*rbacv1.Role, []*rbacv1.RoleBinding) {
	t.Helper()
	dec := yaml.NewDecoder(bytes.NewBufferString(content))
	deserializer := scheme.Codecs.UniversalDeserializer()
	var (
		sas      []*corev1.ServiceAccount
		roles    []*rbacv1.Role
		bindings []*rbacv1.RoleBinding
	)
	for {
		var raw map[string]any
		err := dec.Decode(&raw)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("decode rbac yaml: %v", err)
		}
		if len(raw) == 0 {
			continue
		}
		docYAML, err := yaml.Marshal(raw)
		if err != nil {
			t.Fatalf("marshal rbac doc: %v", err)
		}
		docJSON, err := k8syaml.ToJSON(docYAML)
		if err != nil {
			t.Fatalf("convert rbac doc to json: %v", err)
		}
		obj, _, err := deserializer.Decode(docJSON, nil, nil)
		if err != nil {
			t.Fatalf("decode typed rbac object: %v", err)
		}
		switch typed := obj.(type) {
		case *corev1.ServiceAccount:
			sas = append(sas, typed)
		case *rbacv1.Role:
			roles = append(roles, typed)
		case *rbacv1.RoleBinding:
			bindings = append(bindings, typed)
		default:
			t.Fatalf("unexpected rbac template object type %T", obj)
		}
	}
	return sas, roles, bindings
}

func expectedOptionalRBACAllowed(opts MinimalRBACOptions, group, resource, verb string) bool {
	switch {
	case group == "" && resource == "secrets" && (verb == "get" || verb == "create" || verb == "delete"):
		return opts.IncludeSecretRules || opts.IncludeAppSubmitRules
	case group == "" && resource == "secrets" && (verb == "list" || verb == "update"):
		return opts.IncludeSecretRules
	case group == "apps" && (resource == "statefulsets" || resource == "deployments") && verb == "delete":
		return opts.IncludeDeleteRules
	case group == "" && resource == "configmaps" && verb == "delete":
		return opts.IncludeDeleteRules
	case group == "" && resource == "services" && verb == "delete":
		return opts.IncludeDeleteRules || opts.IncludeAppSubmitRules
	case group == "" && resource == "pods" && (verb == "delete" || verb == "deletecollection"):
		return opts.IncludeDeleteRules || opts.IncludeAppSubmitRules
	case group == "batch" && resource == "jobs" && verb == "delete":
		return opts.IncludeDeleteRules || opts.IncludeAppSubmitRules
	case group == "batch" && resource == "jobs" && (verb == "get" || verb == "list" || verb == "create" || verb == "patch"):
		return opts.IncludeAppSubmitRules
	case group == "" && resource == "events" && verb == "list":
		return opts.IncludeAppSubmitRules
	default:
		return false
	}
}

func newRoleBackedSSARManager(rules []rbacv1.PolicyRule, namespace string) *ClientManager {
	cs := fake.NewSimpleClientset()
	cs.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		review := action.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview).DeepCopy()
		ra := review.Spec.ResourceAttributes
		if ra != nil && ra.Namespace == namespace {
			res := ra.Resource
			if ra.Subresource != "" {
				res = ra.Resource + "/" + ra.Subresource
			}
			review.Status.Allowed = policyRulesCover(rules, ra.Group, res, ra.Verb)
		}
		return true, review, nil
	})
	return NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*Credentials, error) {
			return &Credentials{AuthMode: AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "static-rbac-check"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return cs, nil
		},
	)
}

func assertNoWildcardsOrProxySubresources(t *testing.T, label, rawYAML string, role *rbacv1.Role) {
	t.Helper()
	if strings.Contains(rawYAML, "pods/proxy") || strings.Contains(rawYAML, "services/proxy") {
		t.Fatalf("%s must not reference pods/proxy or services/proxy", label)
	}
	if strings.Contains(rawYAML, "ClusterRole") {
		t.Fatalf("%s must not reference ClusterRole or ClusterRoleBinding", label)
	}
	for _, r := range role.Rules {
		for _, g := range r.APIGroups {
			if g == "*" {
				t.Fatalf("%s role must not contain wildcard apiGroup", label)
			}
		}
		for _, res := range r.Resources {
			if res == "*" || res == "pods/proxy" || res == "services/proxy" {
				t.Fatalf("%s role contains forbidden resource %q", label, res)
			}
		}
		for _, v := range r.Verbs {
			if v == "*" {
				t.Fatalf("%s role must not contain wildcard verb", label)
			}
		}
	}
}

func TestMinimalRBACCoversClientOperations(t *testing.T) {
	ctx := context.Background()
	const ns = "seatunnel-rbac-matrix"

	companionProxyCoreOps := []rbacRuleExpectation{
		{"", "configmaps", "get"},
		{"", "configmaps", "create"},
		{"", "configmaps", "update"},
		{"apps", "deployments", "get"},
		{"apps", "deployments", "create"},
		{"apps", "deployments", "update"},
		{"apps", "deployments", "patch"},
		{"", "services", "get"},
		{"", "services", "create"},
		{"", "services", "update"},
		{"", "pods", "list"},
		{"", "pods/log", "get"},
	}
	sessionCoreOps := []rbacRuleExpectation{
		{"apps", "statefulsets", "get"},
		{"apps", "statefulsets", "list"},
		{"apps", "statefulsets", "create"},
		{"apps", "statefulsets", "update"},
		{"apps", "statefulsets", "patch"},
		{"apps", "replicasets", "get"},
		{"apps", "replicasets", "list"},
		{"", "pods", "get"},
		{"", "pods", "list"},
		{"", "pods/log", "get"},
		{"", "services", "patch"},
		{"", "configmaps", "patch"},
		{"", "serviceaccounts", "get"},
		{"", "serviceaccounts", "list"},
	}
	appSubmitOps := []rbacRuleExpectation{
		{"batch", "jobs", "get"},
		{"batch", "jobs", "list"},
		{"batch", "jobs", "create"},
		{"batch", "jobs", "patch"},
		{"batch", "jobs", "delete"},
		{"", "secrets", "get"},
		{"", "secrets", "create"},
		{"", "secrets", "delete"},
		{"", "events", "list"},
		{"", "pods", "delete"},
		{"", "pods", "deletecollection"},
		{"", "services", "delete"},
	}
	deleteOps := []rbacRuleExpectation{
		{"apps", "statefulsets", "delete"},
		{"apps", "deployments", "delete"},
		{"batch", "jobs", "delete"},
		{"", "services", "delete"},
		{"", "configmaps", "delete"},
		{"", "pods", "delete"},
		{"", "pods", "deletecollection"},
	}
	secretOps := []rbacRuleExpectation{
		{"", "secrets", "get"},
		{"", "secrets", "list"},
		{"", "secrets", "create"},
		{"", "secrets", "update"},
		{"", "secrets", "delete"},
	}

	boolVals := []bool{false, true}
	comboCount := 0
	for _, includeDelete := range boolVals {
		for _, includeSecret := range boolVals {
			for _, includeApp := range boolVals {
				comboCount++
				opts := MinimalRBACOptions{
					IncludeDeleteRules:    includeDelete,
					IncludeSecretRules:    includeSecret,
					IncludeAppSubmitRules: includeApp,
				}
				name := fmt.Sprintf("del=%t_sec=%t_app=%t", includeDelete, includeSecret, includeApp)
				t.Run(name, func(t *testing.T) {
					minimalYAML := RenderMinimalRBACYAMLWithOptions(ns, DefaultSTXManagerServiceAccount, opts)
					sas, roles, bindings := decodeTypedRBACObjects(t, minimalYAML)
					if len(sas) != 1 || len(roles) != 1 || len(bindings) != 1 {
						t.Fatalf("expected 1 SA, 1 Role, 1 RoleBinding, got %d/%d/%d", len(sas), len(roles), len(bindings))
					}
					role := roles[0]
					assertNoWildcardsOrProxySubresources(t, name, minimalYAML, role)

					grantYAML := RenderNamespaceGrantYAML(ns, "stx", DefaultSTXManagerServiceAccount, opts)
					grantSAs, grantRoles, grantBindings := decodeTypedRBACObjects(t, grantYAML)
					if len(grantSAs) != 0 || len(grantRoles) != 1 || len(grantBindings) != 1 {
						t.Fatalf("namespace grant expected 0 SA, 1 Role, 1 RoleBinding, got %d/%d/%d", len(grantSAs), len(grantRoles), len(grantBindings))
					}
					assertNoWildcardsOrProxySubresources(t, name+"-grant", grantYAML, grantRoles[0])
					if len(grantRoles[0].Rules) != len(role.Rules) {
						t.Fatalf("namespace grant rule count %d != minimal template rule count %d", len(grantRoles[0].Rules), len(role.Rules))
					}

					mgr := newRoleBackedSSARManager(role.Rules, ns)
					items, err := mgr.PrecheckRBAC(ctx, 1, ns)
					if err != nil {
						t.Fatalf("PrecheckRBAC failed: %v", err)
					}
					if !AllRequiredRBACAllowed(items) {
						t.Fatalf("AllRequiredRBACAllowed must be true for %s", name)
					}
					if gotMode := EvaluatePermissionMode(items); gotMode != PermissionModeMinimal {
						t.Fatalf("EvaluatePermissionMode = %q, want %q", gotMode, PermissionModeMinimal)
					}
					if got := CanManageSecrets(items); got != opts.IncludeSecretRules {
						t.Fatalf("CanManageSecrets = %v, want %v", got, opts.IncludeSecretRules)
					}
					if got := CanDeleteWorkloads(items); got != opts.IncludeDeleteRules {
						t.Fatalf("CanDeleteWorkloads = %v, want %v", got, opts.IncludeDeleteRules)
					}
					if got := CanDeletePods(items); got != (opts.IncludeDeleteRules || opts.IncludeAppSubmitRules) {
						t.Fatalf("CanDeletePods = %v, want %v", got, opts.IncludeDeleteRules || opts.IncludeAppSubmitRules)
					}
					if got := CanSubmitApplications(items); got != opts.IncludeAppSubmitRules {
						t.Fatalf("CanSubmitApplications = %v, want %v", got, opts.IncludeAppSubmitRules)
					}
					if got := CanDeleteApplications(items); got != (opts.IncludeDeleteRules || opts.IncludeAppSubmitRules) {
						t.Fatalf("CanDeleteApplications = %v, want %v", got, opts.IncludeDeleteRules || opts.IncludeAppSubmitRules)
					}
					if got := CanDeleteServices(items); got != (opts.IncludeDeleteRules || opts.IncludeAppSubmitRules) {
						t.Fatalf("CanDeleteServices = %v, want %v", got, opts.IncludeDeleteRules || opts.IncludeAppSubmitRules)
					}

					for _, reqRule := range RBACRequiredRules {
						res := reqRule.Resource
						if reqRule.Subresource != "" {
							res = reqRule.Resource + "/" + reqRule.Subresource
						}
						if !policyRulesCover(role.Rules, reqRule.Group, res, reqRule.Verb) {
							t.Fatalf("role missing required rule %s/%s:%s", reqRule.Group, res, reqRule.Verb)
						}
						if !rbacRuleAllowed(items, res, reqRule.Verb) {
							t.Fatalf("PrecheckRBAC item not allowed for required rule %s:%s", res, reqRule.Verb)
						}
					}

					for _, optRule := range RBACOptionalRules {
						res := optRule.Resource
						if optRule.Subresource != "" {
							res = optRule.Resource + "/" + optRule.Subresource
						}
						wantAllowed := expectedOptionalRBACAllowed(opts, optRule.Group, res, optRule.Verb)
						gotRule := policyRulesCover(role.Rules, optRule.Group, res, optRule.Verb)
						gotCheck := rbacRuleAllowed(items, res, optRule.Verb)
						if gotRule != wantAllowed || gotCheck != wantAllowed {
							t.Fatalf("optional rule %s/%s:%s mismatch: want=%v role=%v precheck=%v",
								optRule.Group, res, optRule.Verb, wantAllowed, gotRule, gotCheck)
						}
					}

					for _, op := range append(append([]rbacRuleExpectation{}, companionProxyCoreOps...), sessionCoreOps...) {
						if !policyRulesCover(role.Rules, op.group, op.resource, op.verb) {
							t.Fatalf("core operation %s/%s:%s not covered", op.group, op.resource, op.verb)
						}
					}
					if opts.IncludeDeleteRules {
						for _, op := range deleteOps {
							if !policyRulesCover(role.Rules, op.group, op.resource, op.verb) {
								t.Fatalf("delete operation %s/%s:%s not covered", op.group, op.resource, op.verb)
							}
						}
					}
					if opts.IncludeSecretRules {
						for _, op := range secretOps {
							if !policyRulesCover(role.Rules, op.group, op.resource, op.verb) {
								t.Fatalf("secret operation %s/%s:%s not covered", op.group, op.resource, op.verb)
							}
						}
					}
					if opts.IncludeAppSubmitRules {
						for _, op := range appSubmitOps {
							if !policyRulesCover(role.Rules, op.group, op.resource, op.verb) {
								t.Fatalf("app submit operation %s/%s:%s not covered", op.group, op.resource, op.verb)
							}
						}
					}
				})
			}
		}
	}
	if comboCount != 8 {
		t.Fatalf("expected 8 option combinations, got %d", comboCount)
	}

	t.Run("app_runner_rbac_vs_control_plane_isolation", func(t *testing.T) {
		appRunnerYAML := RenderSeaTunnelAppRunnerRBACYAML(ns, DefaultSeaTunnelAppServiceAccount)
		sas, roles, bindings := decodeTypedRBACObjects(t, appRunnerYAML)
		if len(sas) != 1 || len(roles) != 1 || len(bindings) != 1 {
			t.Fatalf("expected 1 SA, 1 Role, 1 RoleBinding for app runner, got %d/%d/%d", len(sas), len(roles), len(bindings))
		}
		assertNoWildcardsOrProxySubresources(t, "app-runner", appRunnerYAML, roles[0])

		for _, req := range ApplicationEngineRequiredRules {
			if !policyRulesCover(roles[0].Rules, req.Group, req.Resource, req.Verb) {
				t.Fatalf("app runner role missing required rule %s/%s:%s", req.Group, req.Resource, req.Verb)
			}
		}

		controlFullYAML := RenderMinimalRBACYAMLWithOptions(ns, DefaultSTXManagerServiceAccount, MinimalRBACOptions{
			IncludeDeleteRules:    true,
			IncludeSecretRules:    true,
			IncludeAppSubmitRules: true,
		})
		_, mgrRoles, _ := decodeTypedRBACObjects(t, controlFullYAML)
		if policyRulesCover(mgrRoles[0].Rules, "", "pods", "create") {
			t.Fatalf("control-plane stx-manager role must never grant pods:create")
		}
	})
}

func randomRBACTestNamespace(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("generate random suffix: %v", err)
	}
	return "stx-rbac-live-" + hex.EncodeToString(buf)
}

func applyRBACYAMLToLiveCluster(t *testing.T, ctx context.Context, admin kubernetes.Interface, ns, rawYAML string) {
	t.Helper()
	sas, roles, bindings := decodeTypedRBACObjects(t, rawYAML)
	for _, sa := range sas {
		if _, err := admin.CoreV1().ServiceAccounts(ns).Create(ctx, sa, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
			t.Fatalf("create serviceaccount %s/%s: %v", ns, sa.Name, err)
		}
	}
	for _, role := range roles {
		existing, err := admin.RbacV1().Roles(ns).Get(ctx, role.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			if _, createErr := admin.RbacV1().Roles(ns).Create(ctx, role, metav1.CreateOptions{}); createErr != nil {
				t.Fatalf("create role %s/%s: %v", ns, role.Name, createErr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("get role %s/%s: %v", ns, role.Name, err)
		}
		existing.Rules = role.Rules
		if _, updateErr := admin.RbacV1().Roles(ns).Update(ctx, existing, metav1.UpdateOptions{}); updateErr != nil {
			t.Fatalf("update role %s/%s: %v", ns, role.Name, updateErr)
		}
	}
	for _, rb := range bindings {
		existing, err := admin.RbacV1().RoleBindings(ns).Get(ctx, rb.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			if _, createErr := admin.RbacV1().RoleBindings(ns).Create(ctx, rb, metav1.CreateOptions{}); createErr != nil {
				t.Fatalf("create rolebinding %s/%s: %v", ns, rb.Name, createErr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("get rolebinding %s/%s: %v", ns, rb.Name, err)
		}
		existing.Subjects = rb.Subjects
		existing.RoleRef = rb.RoleRef
		if _, updateErr := admin.RbacV1().RoleBindings(ns).Update(ctx, existing, metav1.UpdateOptions{}); updateErr != nil {
			t.Fatalf("update rolebinding %s/%s: %v", ns, rb.Name, updateErr)
		}
	}
}

func buildRestrictedLiveClientManager(t *testing.T, ctx context.Context, adminCfg *rest.Config, admin kubernetes.Interface, ns, saName string) *ClientManager {
	t.Helper()
	exp := int64(3600)
	tokResp, err := admin.CoreV1().ServiceAccounts(ns).CreateToken(ctx, saName, &authenticationv1.TokenRequest{
		Spec: authenticationv1.TokenRequestSpec{ExpirationSeconds: &exp},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create serviceaccount token for %s/%s: %v", ns, saName, err)
	}
	if strings.TrimSpace(tokResp.Status.Token) == "" {
		t.Fatalf("empty token returned for %s/%s", ns, saName)
	}

	caCert := string(adminCfg.TLSClientConfig.CAData)
	if strings.TrimSpace(caCert) == "" && strings.TrimSpace(adminCfg.TLSClientConfig.CAFile) != "" {
		rawCA, readErr := os.ReadFile(adminCfg.TLSClientConfig.CAFile)
		if readErr != nil {
			t.Fatalf("read admin kubeconfig ca file %q: %v", adminCfg.TLSClientConfig.CAFile, readErr)
		}
		caCert = string(rawCA)
	}
	cred := &Credentials{
		AuthMode:        AuthModeToken,
		APIURL:          adminCfg.Host,
		Namespace:       ns,
		Token:           tokResp.Status.Token,
		CACert:          caCert,
		InsecureSkipTLS: adminCfg.TLSClientConfig.Insecure,
	}
	return NewClientManager(func(context.Context, uint) (*Credentials, error) {
		return cred, nil
	})
}

func assertSSARDenied(t *testing.T, ctx context.Context, client kubernetes.Interface, ns, group, resource, subresource, verb string) {
	t.Helper()
	resp, err := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authv1.SelfSubjectAccessReview{
		Spec: authv1.SelfSubjectAccessReviewSpec{
			ResourceAttributes: &authv1.ResourceAttributes{
				Namespace:   ns,
				Group:       group,
				Resource:    resource,
				Subresource: subresource,
				Verb:        verb,
			},
		},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("ssar %s/%s/%s:%s failed: %v", group, resource, subresource, verb, err)
	}
	if resp.Status.Allowed {
		t.Fatalf("expected %s/%s/%s:%s to be denied by RBAC", group, resource, subresource, verb)
	}
}

func TestMinimalRBACLiveAPIServer(t *testing.T) {
	kubeconfigPath := strings.TrimSpace(os.Getenv("STX_REAL_KUBECONFIG"))
	if kubeconfigPath == "" {
		if strings.TrimSpace(os.Getenv("STX_REQUIRE_REAL_K8S_RBAC")) == "1" {
			t.Fatalf("STX_REAL_KUBECONFIG is empty while STX_REQUIRE_REAL_K8S_RBAC=1")
		}
		t.Skip("STX_REAL_KUBECONFIG is not set; skipping live APIServer RBAC contract test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	adminCfg, err := clientcmd.BuildConfigFromFlags("", kubeconfigPath)
	if err != nil {
		t.Fatalf("load STX_REAL_KUBECONFIG %q: %v", kubeconfigPath, err)
	}
	adminClient, err := kubernetes.NewForConfig(adminCfg)
	if err != nil {
		t.Fatalf("build admin clientset: %v", err)
	}

	ns := randomRBACTestNamespace(t)
	if _, err := adminClient.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: ns},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create test namespace %q: %v", ns, err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		bg := metav1.DeletePropagationBackground
		_ = adminClient.CoreV1().Namespaces().Delete(cleanupCtx, ns, metav1.DeleteOptions{PropagationPolicy: &bg})
	})

	applyRBACYAMLToLiveCluster(t, ctx, adminClient, ns, RenderMinimalRBACYAMLWithOptions(ns, DefaultSTXManagerServiceAccount, MinimalRBACOptions{}))
	applyRBACYAMLToLiveCluster(t, ctx, adminClient, ns, RenderSeaTunnelRunnerRBACYAML(ns, DefaultSeaTunnelRunnerServiceAccount))
	applyRBACYAMLToLiveCluster(t, ctx, adminClient, ns, RenderSeaTunnelAppRunnerRBACYAML(ns, DefaultSeaTunnelAppServiceAccount))

	mgr := buildRestrictedLiveClientManager(t, ctx, adminCfg, adminClient, ns, DefaultSTXManagerServiceAccount)
	restrictedClient, err := mgr.Clientset(ctx, 1)
	if err != nil {
		t.Fatalf("build restricted clientset: %v", err)
	}

	itemsMinimal, err := mgr.PrecheckRBAC(ctx, 1, ns)
	if err != nil {
		t.Fatalf("minimal PrecheckRBAC failed: %v", err)
	}
	if !AllRequiredRBACAllowed(itemsMinimal) {
		t.Fatalf("expected AllRequiredRBACAllowed=true on default minimal RBAC, items=%+v", itemsMinimal)
	}
	if got := EvaluatePermissionMode(itemsMinimal); got != PermissionModeMinimal {
		t.Fatalf("EvaluatePermissionMode = %q, want %q", got, PermissionModeMinimal)
	}
	if CanManageSecrets(itemsMinimal) || CanDeleteWorkloads(itemsMinimal) || CanSubmitApplications(itemsMinimal) {
		t.Fatalf("optional capabilities must be false on default minimal RBAC")
	}
	assertSSARDenied(t, ctx, restrictedClient, ns, "", "pods", "proxy", "get")
	assertSSARDenied(t, ctx, restrictedClient, ns, "", "services", "proxy", "get")

	const clusterCode = "stlive"
	sessionCfg := &SessionConfig{
		HostID:             1,
		Namespace:          ns,
		ManagementSource:   ManagementSourceSTXDeployed,
		AccessMode:         AccessModeInCluster,
		Version:            "3.1.0",
		Image:              "registry.k8s.io/pause:3.9",
		ImagePullPolicy:    "Never",
		ServiceAccount:     DefaultSeaTunnelRunnerServiceAccount,
		DeploymentMode:     "separated",
		MasterWorkloadKind: "StatefulSet",
		MasterWorkloadName: clusterCode + "-master",
		MasterReplicas:     1,
		WorkerWorkloadKind: "StatefulSet",
		WorkerWorkloadName: clusterCode + "-worker",
		WorkerReplicas:     1,
		MasterHTTPPort:     8080,
		HazelcastPort:      5801,
		ConfigMapName:      ResourceNamesFor(clusterCode).ConfigMap,
		JavaProxy: JavaProxyConfig{
			Mode:    JavaProxyModeManaged,
			Port:    18080,
			JVMOpts: "-Xms64m -Xmx256m",
		},
	}
	sessionCfg.ApplyDefaults()
	sessionMgr := NewSessionManager(mgr)
	if _, err := sessionMgr.Deploy(ctx, &DeployOptions{
		Config:      sessionCfg,
		ClusterCode: clusterCode,
		ClusterID:   1,
		CreateRBAC:  false,
	}); err != nil {
		t.Fatalf("minimal RBAC SessionManager.Deploy failed: %v", err)
	}
	if err := sessionMgr.WriteConfigMapFile(ctx, sessionCfg, "custom.txt", "updated-under-minimal-rbac", false); err != nil {
		t.Fatalf("minimal RBAC WriteConfigMapFile failed: %v", err)
	}
	if err := sessionMgr.Scale(ctx, sessionCfg, "master", 0); err != nil {
		t.Fatalf("minimal RBAC Scale master=0 failed: %v", err)
	}
	if err := sessionMgr.Scale(ctx, sessionCfg, "worker", 0); err != nil {
		t.Fatalf("minimal RBAC Scale worker=0 failed: %v", err)
	}

	binaryPayload := bytes.Repeat([]byte("STXJAR"), 10240)
	proxyMgr := NewJavaProxyManager(mgr, func(string) ([]byte, error) { return binaryPayload, nil })
	if _, err := proxyMgr.EnsureProxy(ctx, sessionCfg, clusterCode, 1, "v3"); err != nil {
		t.Fatalf("minimal RBAC JavaProxyManager.EnsureProxy create failed: %v", err)
	}
	binaryPayloadV2 := bytes.Repeat([]byte("STXJV2"), 10240)
	proxyMgrV2 := NewJavaProxyManager(mgr, func(string) ([]byte, error) { return binaryPayloadV2, nil })
	if _, err := proxyMgrV2.EnsureProxy(ctx, sessionCfg, clusterCode, 1, "v3"); err != nil {
		t.Fatalf("minimal RBAC JavaProxyManager.EnsureProxy update failed: %v", err)
	}
	if _, err := restrictedClient.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{}); err != nil {
		t.Fatalf("minimal RBAC pods list failed: %v", err)
	}
	if _, err := restrictedClient.AppsV1().ReplicaSets(ns).List(ctx, metav1.ListOptions{}); err != nil {
		t.Fatalf("minimal RBAC replicasets list failed: %v", err)
	}
	if _, err := restrictedClient.CoreV1().ServiceAccounts(ns).List(ctx, metav1.ListOptions{}); err != nil {
		t.Fatalf("minimal RBAC serviceaccounts list failed: %v", err)
	}

	_, eventsErr := restrictedClient.CoreV1().Events(ns).List(ctx, metav1.ListOptions{})
	if !apierrors.IsForbidden(eventsErr) {
		t.Fatalf("expected events list 403 under default minimal RBAC, got %v", eventsErr)
	}
	if rbacRuleAllowed(itemsMinimal, "events", "list") {
		t.Fatalf("PrecheckRBAC reported events:list allowed while live API returned 403")
	}

	delSTSErr := restrictedClient.AppsV1().StatefulSets(ns).Delete(ctx, clusterCode+"-master", metav1.DeleteOptions{})
	if !apierrors.IsForbidden(delSTSErr) {
		t.Fatalf("expected statefulset delete 403 under default minimal RBAC, got %v", delSTSErr)
	}
	if rbacRuleAllowed(itemsMinimal, "statefulsets", "delete") {
		t.Fatalf("PrecheckRBAC reported statefulsets:delete allowed while live API returned 403")
	}

	proxyDepName, proxySvcName, _ := ProxyResourceNames(clusterCode)
	delDepErr := restrictedClient.AppsV1().Deployments(ns).Delete(ctx, proxyDepName, metav1.DeleteOptions{})
	if !apierrors.IsForbidden(delDepErr) {
		t.Fatalf("expected deployment delete 403 under default minimal RBAC, got %v", delDepErr)
	}
	if rbacRuleAllowed(itemsMinimal, "deployments", "delete") {
		t.Fatalf("PrecheckRBAC reported deployments:delete allowed while live API returned 403")
	}

	delSvcErr := restrictedClient.CoreV1().Services(ns).Delete(ctx, proxySvcName, metav1.DeleteOptions{})
	if !apierrors.IsForbidden(delSvcErr) {
		t.Fatalf("expected service delete 403 under default minimal RBAC, got %v", delSvcErr)
	}
	if rbacRuleAllowed(itemsMinimal, "services", "delete") {
		t.Fatalf("PrecheckRBAC reported services:delete allowed while live API returned 403")
	}

	delCMErr := restrictedClient.CoreV1().ConfigMaps(ns).Delete(ctx, sessionCfg.ConfigMapName, metav1.DeleteOptions{})
	if !apierrors.IsForbidden(delCMErr) {
		t.Fatalf("expected configmap delete 403 under default minimal RBAC, got %v", delCMErr)
	}
	if rbacRuleAllowed(itemsMinimal, "configmaps", "delete") {
		t.Fatalf("PrecheckRBAC reported configmaps:delete allowed while live API returned 403")
	}

	_, createSecretErr := restrictedClient.CoreV1().Secrets(ns).Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "blocked-secret", Namespace: ns},
		StringData: map[string]string{"k": "v"},
	}, metav1.CreateOptions{})
	if !apierrors.IsForbidden(createSecretErr) {
		t.Fatalf("expected secret create 403 under default minimal RBAC, got %v", createSecretErr)
	}
	if rbacRuleAllowed(itemsMinimal, "secrets", "create") {
		t.Fatalf("PrecheckRBAC reported secrets:create allowed while live API returned 403")
	}

	suspendTrue := true
	_, createJobErr := restrictedClient.BatchV1().Jobs(ns).Create(ctx, &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: "blocked-job", Namespace: ns},
		Spec: batchv1.JobSpec{
			Suspend: &suspendTrue,
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					RestartPolicy: corev1.RestartPolicyNever,
					Containers: []corev1.Container{
						{Name: "probe", Image: "registry.k8s.io/pause:3.9", ImagePullPolicy: corev1.PullNever},
					},
				},
			},
		},
	}, metav1.CreateOptions{})
	if !apierrors.IsForbidden(createJobErr) {
		t.Fatalf("expected batch/v1 job create 403 under default minimal RBAC, got %v", createJobErr)
	}
	if rbacRuleAllowed(itemsMinimal, "jobs", "create") {
		t.Fatalf("PrecheckRBAC reported jobs:create allowed while live API returned 403")
	}

	applyRBACYAMLToLiveCluster(t, ctx, adminClient, ns, RenderMinimalRBACYAMLWithOptions(ns, DefaultSTXManagerServiceAccount, MinimalRBACOptions{
		IncludeDeleteRules:    true,
		IncludeSecretRules:    true,
		IncludeAppSubmitRules: true,
	}))
	mgr.Invalidate(1)
	restrictedClient, err = mgr.Clientset(ctx, 1)
	if err != nil {
		t.Fatalf("rebuild restricted clientset after RBAC upgrade: %v", err)
	}

	itemsFull, err := mgr.PrecheckRBAC(ctx, 1, ns)
	if err != nil {
		t.Fatalf("full-option PrecheckRBAC failed: %v", err)
	}
	if !AllRequiredRBACAllowed(itemsFull) || !CanManageSecrets(itemsFull) || !CanDeleteWorkloads(itemsFull) ||
		!CanDeletePods(itemsFull) || !CanSubmitApplications(itemsFull) || !CanDeleteApplications(itemsFull) ||
		!CanDeleteServices(itemsFull) || !rbacRuleAllowed(itemsFull, "events", "list") {
		t.Fatalf("expected all optional capabilities allowed after RBAC upgrade, items=%+v", itemsFull)
	}
	assertSSARDenied(t, ctx, restrictedClient, ns, "", "pods", "proxy", "get")
	assertSSARDenied(t, ctx, restrictedClient, ns, "", "services", "proxy", "get")

	secretName, err := EnsureRegistryCredentialSecret(ctx, restrictedClient, ns, clusterCode, "registry.example.com", "ci-user", "ci-pass")
	if err != nil {
		t.Fatalf("full-option EnsureRegistryCredentialSecret create failed: %v", err)
	}
	if _, err := EnsureRegistryCredentialSecret(ctx, restrictedClient, ns, clusterCode, "registry.example.com", "ci-user", "ci-pass-v2"); err != nil {
		t.Fatalf("full-option EnsureRegistryCredentialSecret update failed: %v", err)
	}
	if _, err := restrictedClient.CoreV1().Secrets(ns).List(ctx, metav1.ListOptions{}); err != nil {
		t.Fatalf("full-option secrets list failed: %v", err)
	}
	if _, err := restrictedClient.CoreV1().Events(ns).List(ctx, metav1.ListOptions{}); err != nil {
		t.Fatalf("full-option events list failed: %v", err)
	}

	appMgr := NewApplicationManager(mgr)
	appTplCfg := &ApplicationTemplateConfig{
		HostID:           1,
		Namespace:        ns,
		AccessMode:       AccessModeInCluster,
		Version:          "3.1.0",
		Image:            "registry.k8s.io/pause:3.9",
		ImagePullPolicy:  "Never",
		ServiceAccount:   DefaultSeaTunnelAppServiceAccount,
		MasterMemoryMB:   512,
		MasterCPUCores:   1,
		MasterPort:       5801,
		WorkerCount:      1,
		WorkerMemoryMB:   512,
		WorkerCPUCores:   1,
		WorkerSlots:      1,
		RetentionSeconds: 600,
	}
	appTplCfg.ApplyDefaults()
	submitRes, err := appMgr.SubmitApplication(ctx, &ApplicationSubmitRequest{
		Template:            appTplCfg,
		ApplicationID:       "stlive-app-01",
		ApplicationName:     "stlive-app",
		JobID:               88001,
		JobConfig:           "env { job.mode = BATCH }\nsource { FakeSource {} }\nsink { Console {} }\n",
		TemplateClusterID:   10,
		TemplateClusterCode: "stliveapp",
		SyncJobInstanceID:   20,
	})
	if err != nil {
		t.Fatalf("full-option ApplicationManager.SubmitApplication failed: %v", err)
	}
	jobObj, err := restrictedClient.BatchV1().Jobs(ns).Get(ctx, submitRes.ApplicationID, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get submitted application job: %v", err)
	}
	if jobObj.Spec.Suspend == nil || *jobObj.Spec.Suspend {
		t.Fatalf("expected submitted job to be patched suspend=false, got %+v", jobObj.Spec.Suspend)
	}
	if err := appMgr.CancelApplication(ctx, 1, ns, submitRes.ApplicationID); err != nil {
		t.Fatalf("full-option ApplicationManager.CancelApplication failed: %v", err)
	}
	if err := restrictedClient.CoreV1().Pods(ns).DeleteCollection(ctx, metav1.DeleteOptions{}, metav1.ListOptions{
		LabelSelector: AppLabelApplicationID + "=" + submitRes.ApplicationID,
	}); err != nil {
		t.Fatalf("full-option pods deletecollection failed: %v", err)
	}
	if err := restrictedClient.CoreV1().Secrets(ns).Delete(ctx, secretName, metav1.DeleteOptions{}); err != nil {
		t.Fatalf("full-option secret delete failed: %v", err)
	}
	if err := sessionMgr.Uninstall(ctx, sessionCfg, clusterCode); err != nil {
		t.Fatalf("full-option SessionManager.Uninstall failed: %v", err)
	}
}

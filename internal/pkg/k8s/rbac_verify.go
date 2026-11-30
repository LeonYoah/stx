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
	"context"
	"fmt"
	"strings"

	authv1 "k8s.io/api/authorization/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

type EngineSARBACStatus string

const (
	EngineSARBACAllowed    EngineSARBACStatus = "allowed"
	EngineSARBACDenied     EngineSARBACStatus = "denied"
	EngineSARBACUnverified EngineSARBACStatus = "unverified"
)

type EngineSARBACRule struct {
	Group    string
	Resource string
	Verb     string
}

var ApplicationEngineRequiredRules = []EngineSARBACRule{
	{Group: "", Resource: "pods", Verb: "get"},
	{Group: "", Resource: "pods", Verb: "list"},
	{Group: "", Resource: "pods", Verb: "watch"},
	{Group: "", Resource: "pods", Verb: "create"},
	{Group: "", Resource: "pods", Verb: "delete"},
	{Group: "batch", Resource: "jobs", Verb: "get"},
}

type EngineSARBACResult struct {
	Status             EngineSARBACStatus
	Method             string
	MissingRules       []string
	IsControlPlaneSelf bool
	Reason             string
}

func (m *ClientManager) VerifyApplicationEngineServiceAccountRBAC(ctx context.Context, hostID uint, namespace, serviceAccount string) (*EngineSARBACResult, error) {
	if m == nil {
		return nil, fmt.Errorf("k8s: client manager is unavailable")
	}
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = "default"
	}
	sa := strings.TrimSpace(serviceAccount)
	if sa == "" {
		return &EngineSARBACResult{
			Status:       EngineSARBACDenied,
			Method:       "validation",
			MissingRules: formatEngineRequiredRules(ApplicationEngineRequiredRules),
			Reason:       "service account is empty",
		}, nil
	}
	clientset, err := m.Clientset(ctx, hostID)
	if err != nil {
		return nil, err
	}

	selfNS, selfSA := m.WhoAmIServiceAccountRef(ctx, hostID)
	isSelf := selfSA != "" && selfSA == sa && (selfNS == "" || selfNS == ns)
	if isSelf {
		res, selfErr := verifyEngineSARulesViaSelfSAR(ctx, clientset, ns)
		if selfErr == nil && res != nil {
			res.IsControlPlaneSelf = true
			return res, nil
		}
	}

	sarRes, sarUnavailable, sarErr := verifyEngineSARulesViaSAR(ctx, clientset, ns, sa)
	if sarErr != nil {
		return nil, sarErr
	}
	if !sarUnavailable && sarRes != nil {
		sarRes.IsControlPlaneSelf = isSelf
		return sarRes, nil
	}

	bindingRes, bindingErr := verifyEngineSARulesViaBindings(ctx, clientset, ns, sa)
	if bindingErr != nil {
		return nil, bindingErr
	}
	bindingRes.IsControlPlaneSelf = isSelf
	return bindingRes, nil
}

func verifyEngineSARulesViaSelfSAR(ctx context.Context, clientset kubernetes.Interface, namespace string) (*EngineSARBACResult, error) {
	missing := make([]EngineSARBACRule, 0)
	for _, rule := range ApplicationEngineRequiredRules {
		review := &authv1.SelfSubjectAccessReview{
			Spec: authv1.SelfSubjectAccessReviewSpec{
				ResourceAttributes: &authv1.ResourceAttributes{
					Namespace: namespace,
					Group:     rule.Group,
					Resource:  rule.Resource,
					Verb:      rule.Verb,
				},
			},
		}
		resp, err := clientset.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, review, metav1.CreateOptions{})
		if err != nil {
			return nil, err
		}
		if !resp.Status.Allowed {
			missing = append(missing, rule)
		}
	}
	if len(missing) == 0 {
		return &EngineSARBACResult{
			Status: EngineSARBACAllowed,
			Method: "self_subject_access_review",
		}, nil
	}
	return &EngineSARBACResult{
		Status:       EngineSARBACDenied,
		Method:       "self_subject_access_review",
		MissingRules: formatEngineRequiredRules(missing),
	}, nil
}

func verifyEngineSARulesViaSAR(ctx context.Context, clientset kubernetes.Interface, namespace, sa string) (*EngineSARBACResult, bool, error) {
	user := fmt.Sprintf("system:serviceaccount:%s:%s", namespace, sa)
	groups := []string{
		"system:serviceaccounts",
		"system:serviceaccounts:" + namespace,
		"system:authenticated",
	}
	missing := make([]EngineSARBACRule, 0)
	for _, rule := range ApplicationEngineRequiredRules {
		review := &authv1.SubjectAccessReview{
			Spec: authv1.SubjectAccessReviewSpec{
				User:   user,
				Groups: groups,
				ResourceAttributes: &authv1.ResourceAttributes{
					Namespace: namespace,
					Group:     rule.Group,
					Resource:  rule.Resource,
					Verb:      rule.Verb,
				},
			},
		}
		resp, err := clientset.AuthorizationV1().SubjectAccessReviews().Create(ctx, review, metav1.CreateOptions{})
		if err != nil {
			if apierrors.IsForbidden(err) || apierrors.IsMethodNotSupported(err) || apierrors.IsNotFound(err) {
				return nil, true, nil
			}
			return nil, false, fmt.Errorf("k8s: subject access review failed: %w", err)
		}
		if !resp.Status.Allowed {
			missing = append(missing, rule)
		}
	}
	if len(missing) == 0 {
		return &EngineSARBACResult{
			Status: EngineSARBACAllowed,
			Method: "subject_access_review",
		}, false, nil
	}
	return &EngineSARBACResult{
		Status:       EngineSARBACDenied,
		Method:       "subject_access_review",
		MissingRules: formatEngineRequiredRules(missing),
	}, false, nil
}

func verifyEngineSARulesViaBindings(ctx context.Context, clientset kubernetes.Interface, namespace, sa string) (*EngineSARBACResult, error) {
	rbList, err := clientset.RbacV1().RoleBindings(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		if apierrors.IsForbidden(err) {
			return &EngineSARBACResult{
				Status: EngineSARBACUnverified,
				Method: "rbac_unreadable",
				Reason: err.Error(),
			}, nil
		}
		return nil, fmt.Errorf("k8s: list rolebindings in namespace %q failed: %w", namespace, err)
	}

	collected := make([]rbacv1.PolicyRule, 0)
	unreadableRefs := make([]string, 0)
	roleCache := map[string]*rbacv1.Role{}
	clusterRoleCache := map[string]*rbacv1.ClusterRole{}

	loadRole := func(name string) (*rbacv1.Role, bool) {
		if cached, ok := roleCache[name]; ok {
			return cached, cached != nil
		}
		role, getErr := clientset.RbacV1().Roles(namespace).Get(ctx, name, metav1.GetOptions{})
		if getErr != nil {
			roleCache[name] = nil
			if apierrors.IsForbidden(getErr) {
				unreadableRefs = append(unreadableRefs, "Role/"+name)
			}
			return nil, false
		}
		roleCache[name] = role
		return role, true
	}

	loadClusterRole := func(name string) (*rbacv1.ClusterRole, bool) {
		if cached, ok := clusterRoleCache[name]; ok {
			return cached, cached != nil
		}
		role, getErr := clientset.RbacV1().ClusterRoles().Get(ctx, name, metav1.GetOptions{})
		if getErr != nil {
			clusterRoleCache[name] = nil
			if apierrors.IsForbidden(getErr) {
				unreadableRefs = append(unreadableRefs, "ClusterRole/"+name)
			}
			return nil, false
		}
		clusterRoleCache[name] = role
		return role, true
	}

	for i := range rbList.Items {
		rb := &rbList.Items[i]
		if !subjectsMatchServiceAccount(rb.Subjects, namespace, sa, false) {
			continue
		}
		switch rb.RoleRef.Kind {
		case "Role":
			if role, ok := loadRole(rb.RoleRef.Name); ok {
				collected = append(collected, role.Rules...)
			}
		case "ClusterRole":
			if cr, ok := loadClusterRole(rb.RoleRef.Name); ok {
				collected = append(collected, cr.Rules...)
			}
		}
	}

	if crbList, crbErr := clientset.RbacV1().ClusterRoleBindings().List(ctx, metav1.ListOptions{}); crbErr == nil && crbList != nil {
		for i := range crbList.Items {
			crb := &crbList.Items[i]
			if !subjectsMatchServiceAccount(crb.Subjects, namespace, sa, true) {
				continue
			}
			if crb.RoleRef.Kind == "ClusterRole" {
				if cr, ok := loadClusterRole(crb.RoleRef.Name); ok {
					collected = append(collected, cr.Rules...)
				}
			}
		}
	}

	missing := make([]EngineSARBACRule, 0)
	for _, rule := range ApplicationEngineRequiredRules {
		if !policyRulesCover(collected, rule.Group, rule.Resource, rule.Verb) {
			missing = append(missing, rule)
		}
	}
	if len(missing) == 0 {
		return &EngineSARBACResult{
			Status: EngineSARBACAllowed,
			Method: "rbac_bindings",
		}, nil
	}
	if len(unreadableRefs) > 0 {
		return &EngineSARBACResult{
			Status:       EngineSARBACUnverified,
			Method:       "rbac_partial",
			MissingRules: formatEngineRequiredRules(missing),
			Reason:       "unreadable RBAC refs: " + strings.Join(unreadableRefs, ", "),
		}, nil
	}
	return &EngineSARBACResult{
		Status:       EngineSARBACDenied,
		Method:       "rbac_bindings",
		MissingRules: formatEngineRequiredRules(missing),
	}, nil
}

func subjectsMatchServiceAccount(subjects []rbacv1.Subject, namespace, sa string, clusterScoped bool) bool {
	saUser := fmt.Sprintf("system:serviceaccount:%s:%s", namespace, sa)
	nsGroup := "system:serviceaccounts:" + namespace
	for _, sub := range subjects {
		switch sub.Kind {
		case rbacv1.ServiceAccountKind:
			if sub.Name != sa {
				continue
			}
			if clusterScoped {
				if sub.Namespace == namespace {
					return true
				}
			} else if sub.Namespace == "" || sub.Namespace == namespace {
				return true
			}
		case rbacv1.UserKind:
			if sub.Name == saUser {
				return true
			}
		case rbacv1.GroupKind:
			if sub.Name == "system:serviceaccounts" || sub.Name == nsGroup || sub.Name == "system:authenticated" {
				return true
			}
		}
	}
	return false
}

func policyRulesCover(rules []rbacv1.PolicyRule, group, resource, verb string) bool {
	for _, r := range rules {
		if len(r.ResourceNames) > 0 {
			continue
		}
		if !rbacSliceMatches(r.APIGroups, group) {
			continue
		}
		if !rbacSliceMatches(r.Resources, resource) {
			continue
		}
		if !rbacSliceMatches(r.Verbs, verb) {
			continue
		}
		return true
	}
	return false
}

func rbacSliceMatches(items []string, target string) bool {
	for _, item := range items {
		if item == rbacv1.APIGroupAll || item == target {
			return true
		}
	}
	return false
}

func formatEngineRequiredRules(rules []EngineSARBACRule) []string {
	if len(rules) == 0 {
		return nil
	}
	order := make([]string, 0)
	grouped := map[string][]string{}
	for _, r := range rules {
		key := r.Resource
		if r.Group != "" {
			key = r.Group + "/" + r.Resource
		}
		if _, exists := grouped[key]; !exists {
			order = append(order, key)
		}
		grouped[key] = append(grouped[key], r.Verb)
	}
	out := make([]string, 0, len(order))
	for _, key := range order {
		out = append(out, fmt.Sprintf("%s (%s)", key, strings.Join(grouped[key], "/")))
	}
	return out
}

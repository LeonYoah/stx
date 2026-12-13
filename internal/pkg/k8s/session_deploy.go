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
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

func ManualCleanupCommand(namespace, clusterCode string) string {
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = "default"
	}
	return fmt.Sprintf("kubectl delete statefulset,deployment,service,configmap,secret,serviceaccount,role,rolebinding -n %s -l %s=%s,%s=%s",
		ns, LabelManagedByKey, LabelManagedByValue, LabelClusterCodeKey, strings.TrimSpace(clusterCode))
}

const (
	LabelManagedByKey   = "app.kubernetes.io/managed-by"
	LabelManagedByValue = "stx"
	LabelClusterCodeKey = "stx.seatunnel.apache.org/cluster-code"

	LabelEngineMemberKey = "stx.seatunnel.apache.org/engine-member"
	LabelClusterIDKey    = "stx.seatunnel.apache.org/cluster-id"
	LabelComponentKey    = "app.kubernetes.io/component"
)

type SessionManager struct {
	manager *ClientManager
}

func NewSessionManager(manager *ClientManager) *SessionManager {
	return &SessionManager{manager: manager}
}

func sessionLabels(clusterCode string, clusterID uint, component string) map[string]string {
	labels := map[string]string{
		LabelManagedByKey:   LabelManagedByValue,
		LabelClusterCodeKey: clusterCode,
		LabelComponentKey:   component,
	}
	if clusterID > 0 {
		labels[LabelClusterIDKey] = fmt.Sprintf("%d", clusterID)
	}
	return labels
}

func isOwnedByCluster(labels map[string]string, clusterCode string) bool {
	if labels == nil {
		return false
	}
	return labels[LabelManagedByKey] == LabelManagedByValue && labels[LabelClusterCodeKey] == clusterCode
}

func errResourceConflict(kind, name string) error {
	return fmt.Errorf("k8s: %s %q already exists and is not owned by this cluster; refusing to overwrite", kind, name)
}

func masterServiceComponent(cfg *SessionConfig) string {
	if cfg.IsHybrid() {
		return "hybrid"
	}
	return "master"
}

func podSelectorLabels(clusterCode, component string) map[string]string {
	return map[string]string{
		LabelClusterCodeKey:  clusterCode,
		LabelComponentKey:    component,
		LabelEngineMemberKey: "true",
	}
}

type SessionResourceNames struct {
	ConfigMap      string
	ClusterSvc     string
	MasterSvc      string
	MasterSTS      string
	WorkerSTS      string
	ServiceAccount string
	Role           string
	RoleBinding    string

	RegistryCredentialSecret string
	StorageCredentialSecret  string
	PreviewSinkJarConfigMap  string
}

func ResourceNamesFor(clusterCode string) *SessionResourceNames {
	return &SessionResourceNames{
		ConfigMap:                clusterCode + "-configs",
		ClusterSvc:               clusterCode,
		MasterSvc:                clusterCode + "-master",
		MasterSTS:                clusterCode + "-master",
		WorkerSTS:                clusterCode + "-worker",
		ServiceAccount:           clusterCode,
		Role:                     clusterCode,
		RoleBinding:              clusterCode,
		RegistryCredentialSecret: "stx-regcred-" + clusterCode,
		StorageCredentialSecret:  clusterCode + "-storage-credentials",
		PreviewSinkJarConfigMap:  PreviewSinkConfigMapName(clusterCode),
	}
}

type DeployOptions struct {
	Config              *SessionConfig
	ClusterCode         string
	ClusterID           uint
	CreateRBAC          bool
	EventReport         *ApplicationEventReportConfig
	PreviewSinkJarBytes []byte
}

type DeployResult struct {
	CreatedResources []string `json:"created_resources"`
}

func (s *SessionManager) DeployConfigMap(ctx context.Context, opts *DeployOptions) (*DeployResult, error) {
	if opts == nil || opts.Config == nil {
		return nil, fmt.Errorf("k8s: deploy options are required")
	}
	cfg := opts.Config
	code := strings.TrimSpace(opts.ClusterCode)
	if code == "" {
		return nil, fmt.Errorf("k8s: cluster code is required")
	}
	names := ResourceNamesFor(code)
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return nil, err
	}
	ns := cfg.Namespace
	result := &DeployResult{CreatedResources: []string{}}
	track := func(kind, name string) {
		result.CreatedResources = append(result.CreatedResources, kind+"/"+name)
	}

	if err := ensureNamespace(ctx, clientset, ns); err != nil {
		return nil, err
	}
	if opts.CreateRBAC {
		if err := ensureRBAC(ctx, clientset, ns, names, code, opts.ClusterID); err != nil {
			return nil, err
		}
		track("serviceaccount", names.ServiceAccount)
	}

	if err := ensureSessionStorageCredentialSecret(ctx, clientset, cfg, names, code, opts.ClusterID); err != nil {
		return nil, err
	}
	if len(storageCredentialEnv(cfg, names.StorageCredentialSecret)) > 0 {
		track("secret", names.StorageCredentialSecret)
	}

	if err := ensureSessionConfigMap(ctx, clientset, cfg, names, code, opts.ClusterID, opts.EventReport); err != nil {
		return nil, err
	}
	track("configmap", names.ConfigMap)
	if len(opts.PreviewSinkJarBytes) > 0 {
		if _, err := ensurePreviewSinkJarConfigMap(ctx, clientset, ns, names.PreviewSinkJarConfigMap, code, opts.ClusterID, opts.PreviewSinkJarBytes); err != nil {
			return nil, err
		}
		track("configmap", names.PreviewSinkJarConfigMap)
	}
	return result, nil
}

func (s *SessionManager) DeployWorkloads(ctx context.Context, opts *DeployOptions) (*DeployResult, error) {
	if opts == nil || opts.Config == nil {
		return nil, fmt.Errorf("k8s: deploy options are required")
	}
	cfg := opts.Config
	code := strings.TrimSpace(opts.ClusterCode)
	if code == "" {
		return nil, fmt.Errorf("k8s: cluster code is required")
	}
	names := ResourceNamesFor(code)
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return nil, err
	}
	result := &DeployResult{CreatedResources: []string{}}
	track := func(kind, name string) {
		result.CreatedResources = append(result.CreatedResources, kind+"/"+name)
	}

	if err := ensureHeadlessServices(ctx, clientset, cfg, names, code, opts.ClusterID); err != nil {
		return nil, err
	}
	track("service", names.ClusterSvc)
	track("service", names.MasterSvc)

	mountPreviewSink := len(opts.PreviewSinkJarBytes) > 0
	if cfg.IsHybrid() {
		if err := ensureSessionStatefulSet(ctx, clientset, cfg, names, code, opts.ClusterID, "hybrid", opts.CreateRBAC, mountPreviewSink); err != nil {
			return nil, err
		}
		track("statefulset", names.MasterSTS+"-hybrid")
		return result, nil
	}
	if err := ensureSessionStatefulSet(ctx, clientset, cfg, names, code, opts.ClusterID, "master", opts.CreateRBAC, mountPreviewSink); err != nil {
		return nil, err
	}
	track("statefulset", names.MasterSTS)
	if err := ensureSessionStatefulSet(ctx, clientset, cfg, names, code, opts.ClusterID, "worker", opts.CreateRBAC, mountPreviewSink); err != nil {
		return nil, err
	}
	track("statefulset", names.WorkerSTS)
	return result, nil
}

func (s *SessionManager) Deploy(ctx context.Context, opts *DeployOptions) (*DeployResult, error) {
	cmRes, err := s.DeployConfigMap(ctx, opts)
	if err != nil {
		return nil, err
	}
	wlRes, err := s.DeployWorkloads(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &DeployResult{
		CreatedResources: append(cmRes.CreatedResources, wlRes.CreatedResources...),
	}, nil
}

func engineRoleArg(role string) string {
	if role == "hybrid" {
		return "master_and_worker"
	}
	return role
}

func EnsureNamespace(ctx context.Context, clientset kubernetes.Interface, ns string) error {
	return ensureNamespace(ctx, clientset, ns)
}

func ensureNamespace(ctx context.Context, clientset kubernetes.Interface, ns string) error {
	_, err := clientset.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{})
	if err == nil {
		return nil
	}
	if apierrors.IsForbidden(err) {

		return nil
	}
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("k8s: get namespace %q failed: %w", ns, err)
	}

	if _, err := clientset.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: ns, Labels: map[string]string{LabelManagedByKey: LabelManagedByValue}},
	}, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("k8s: create namespace %q failed: %w", ns, err)
	}
	return nil
}

func ensureRBAC(ctx context.Context, clientset kubernetes.Interface, ns string, names *SessionResourceNames, code string, clusterID uint) error {
	labels := sessionLabels(code, clusterID, "rbac")
	sa := &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: names.ServiceAccount, Namespace: ns, Labels: labels},
	}
	if _, err := clientset.CoreV1().ServiceAccounts(ns).Create(ctx, sa, metav1.CreateOptions{}); err != nil {
		if !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("k8s: create serviceaccount failed: %w", err)
		}
		existing, getErr := clientset.CoreV1().ServiceAccounts(ns).Get(ctx, names.ServiceAccount, metav1.GetOptions{})
		if getErr != nil {
			return fmt.Errorf("k8s: get serviceaccount failed: %w", getErr)
		}
		if !isOwnedByCluster(existing.Labels, code) {
			return errResourceConflict("serviceaccount", names.ServiceAccount)
		}
	}

	role := &rbacv1.Role{
		ObjectMeta: metav1.ObjectMeta{Name: names.Role, Namespace: ns, Labels: labels},
		Rules: []rbacv1.PolicyRule{
			{
				APIGroups: []string{""},
				Resources: []string{"endpoints", "pods", "services"},
				Verbs:     []string{"get", "list", "watch"},
			},
		},
	}
	if _, err := clientset.RbacV1().Roles(ns).Create(ctx, role, metav1.CreateOptions{}); err != nil {
		if !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("k8s: create role failed: %w", err)
		}
		existing, getErr := clientset.RbacV1().Roles(ns).Get(ctx, names.Role, metav1.GetOptions{})
		if getErr != nil {
			return fmt.Errorf("k8s: get role failed: %w", getErr)
		}
		if !isOwnedByCluster(existing.Labels, code) {
			return errResourceConflict("role", names.Role)
		}
	}

	binding := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: names.RoleBinding, Namespace: ns, Labels: labels},
		RoleRef: rbacv1.RoleRef{
			APIGroup: rbacv1.GroupName,
			Kind:     "Role",
			Name:     names.Role,
		},
		Subjects: []rbacv1.Subject{
			{Kind: rbacv1.ServiceAccountKind, Name: names.ServiceAccount, Namespace: ns},
		},
	}
	if _, err := clientset.RbacV1().RoleBindings(ns).Create(ctx, binding, metav1.CreateOptions{}); err != nil {
		if !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("k8s: create rolebinding failed: %w", err)
		}
		existing, getErr := clientset.RbacV1().RoleBindings(ns).Get(ctx, names.RoleBinding, metav1.GetOptions{})
		if getErr != nil {
			return fmt.Errorf("k8s: get rolebinding failed: %w", getErr)
		}
		if !isOwnedByCluster(existing.Labels, code) {
			return errResourceConflict("rolebinding", names.RoleBinding)
		}
	}
	return nil
}

func isStorageCredentialReference(value string) bool {
	trimmed := strings.TrimSpace(value)
	return strings.HasPrefix(trimmed, "${STX_") && strings.HasSuffix(trimmed, "}")
}

func storageCredentialEntries(cfg *SessionConfig) map[string]string {
	entries := map[string]string{}
	put := func(prefix string, spec *SessionStorageSpec) {
		if spec == nil || !spec.Enabled {
			return
		}
		if value := strings.TrimSpace(spec.AccessKey); value != "" && !isStorageCredentialReference(value) {
			entries[prefix+"_ACCESS_KEY"] = value
		}
		if value := strings.TrimSpace(spec.SecretKey); value != "" && !isStorageCredentialReference(value) {
			entries[prefix+"_SECRET_KEY"] = value
		}
	}
	put("STX_CHECKPOINT_STORAGE", cfg.Checkpoint)
	put("STX_IMAP_STORAGE", cfg.IMAP)
	return entries
}

func mergeExistingSecretEntries(existing map[string][]byte, desired map[string]string) map[string][]byte {
	merged := map[string][]byte{}
	for key, value := range existing {
		if len(value) > 0 {
			copied := make([]byte, len(value))
			copy(copied, value)
			merged[key] = copied
		}
	}
	for key, value := range desired {
		merged[key] = []byte(value)
	}
	return merged
}

func ensureSessionStorageCredentialSecret(ctx context.Context, clientset kubernetes.Interface, cfg *SessionConfig, names *SessionResourceNames, code string, clusterID uint) error {
	desired := storageCredentialEntries(cfg)
	if len(desired) == 0 && len(storageCredentialEnv(cfg, names.StorageCredentialSecret)) == 0 {
		return nil
	}
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		existing, getErr := clientset.CoreV1().Secrets(cfg.Namespace).Get(ctx, names.StorageCredentialSecret, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			if len(desired) == 0 {
				return nil
			}
			data := map[string][]byte{}
			for key, value := range desired {
				data[key] = []byte(value)
			}
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      names.StorageCredentialSecret,
					Namespace: cfg.Namespace,
					Labels:    sessionLabels(code, clusterID, "storage-credentials"),
				},
				Type: corev1.SecretTypeOpaque,
				Data: data,
			}
			if _, createErr := clientset.CoreV1().Secrets(cfg.Namespace).Create(ctx, secret, metav1.CreateOptions{}); createErr != nil {
				return fmt.Errorf("k8s: create storage credential secret failed: %w", createErr)
			}
			return nil
		}
		if getErr != nil {
			if len(desired) == 0 && apierrors.IsForbidden(getErr) {
				return nil
			}
			return fmt.Errorf("k8s: get storage credential secret failed: %w", getErr)
		}
		if !isOwnedByCluster(existing.Labels, code) {
			return errResourceConflict("secret", names.StorageCredentialSecret)
		}
		merged := mergeExistingSecretEntries(existing.Data, desired)
		if len(merged) == 0 && len(desired) == 0 {
			return nil
		}
		existing.Data = merged
		if existing.Labels == nil {
			existing.Labels = map[string]string{}
		}
		for k, v := range sessionLabels(code, clusterID, "storage-credentials") {
			existing.Labels[k] = v
		}
		_, updateErr := clientset.CoreV1().Secrets(cfg.Namespace).Update(ctx, existing, metav1.UpdateOptions{})
		return updateErr
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "k8s:") {
			return err
		}
		return fmt.Errorf("k8s: update storage credential secret failed: %w", err)
	}
	return nil
}

func storageCredentialEnv(cfg *SessionConfig, secretName string) []corev1.EnvVar {
	keySet := map[string]bool{}
	put := func(prefix string, spec *SessionStorageSpec) {
		if spec == nil || !spec.Enabled {
			return
		}
		if strings.TrimSpace(spec.AccessKey) != "" {
			keySet[prefix+"_ACCESS_KEY"] = true
		}
		if strings.TrimSpace(spec.SecretKey) != "" {
			keySet[prefix+"_SECRET_KEY"] = true
		}
	}
	put("STX_CHECKPOINT_STORAGE", cfg.Checkpoint)
	put("STX_IMAP_STORAGE", cfg.IMAP)
	if len(keySet) == 0 {
		return nil
	}
	keys := make([]string, 0, len(keySet))
	for key := range keySet {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	env := make([]corev1.EnvVar, 0, len(keys))
	for _, key := range keys {
		env = append(env, corev1.EnvVar{
			Name: key,
			ValueFrom: &corev1.EnvVarSource{
				SecretKeyRef: &corev1.SecretKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{Name: secretName},
					Key:                  key,
				},
			},
		})
	}
	return env
}

func contentMapHash(files map[string]string) string {
	keys := make([]string, 0, len(files))
	for key := range files {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	sum := sha256.New()
	for _, key := range keys {
		sum.Write([]byte(key))
		sum.Write([]byte{0})
		sum.Write([]byte(files[key]))
		sum.Write([]byte{0})
	}
	return fmt.Sprintf("%x", sum.Sum(nil))
}

func sessionConfigContentHash(cfg *SessionConfig, code string) string {
	return contentMapHash(sessionConfigFiles(cfg, code))
}

func deployedSessionConfigHash(ctx context.Context, clientset kubernetes.Interface, cfg *SessionConfig, names *SessionResourceNames, code string) string {
	cm, err := clientset.CoreV1().ConfigMaps(cfg.Namespace).Get(ctx, names.ConfigMap, metav1.GetOptions{})
	if err != nil || cm == nil {
		return sessionConfigContentHash(cfg, code)
	}
	return contentMapHash(cm.Data)
}

func storageCredentialSecretVersion(ctx context.Context, clientset kubernetes.Interface, namespace, secretName string) string {
	secret, err := clientset.CoreV1().Secrets(namespace).Get(ctx, secretName, metav1.GetOptions{})
	if err != nil || secret == nil {
		return ""
	}
	return secret.ResourceVersion
}

func ensureSessionConfigMap(ctx context.Context, clientset kubernetes.Interface, cfg *SessionConfig, names *SessionResourceNames, code string, clusterID uint, eventReport *ApplicationEventReportConfig) error {
	files := sessionConfigFiles(cfg, code)
	if eventReport != nil && strings.TrimSpace(eventReport.CallbackURL) != "" {
		patched, patchErr := patchSeatunnelYAMLEventReportConfig(files["seatunnel.yaml"], eventReport)
		if patchErr != nil {
			return fmt.Errorf("k8s: inject event-report-http into session seatunnel.yaml failed: %w", patchErr)
		}
		files["seatunnel.yaml"] = patched
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      names.ConfigMap,
			Namespace: cfg.Namespace,
			Labels:    sessionLabels(code, clusterID, "configs"),
		},
		Data: files,
	}
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		existing, getErr := clientset.CoreV1().ConfigMaps(cfg.Namespace).Get(ctx, names.ConfigMap, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			if _, createErr := clientset.CoreV1().ConfigMaps(cfg.Namespace).Create(ctx, cm, metav1.CreateOptions{}); createErr != nil {
				return fmt.Errorf("k8s: create configmap failed: %w", createErr)
			}
			return nil
		}
		if getErr != nil {
			return fmt.Errorf("k8s: get configmap failed: %w", getErr)
		}
		if !isOwnedByCluster(existing.Labels, code) {
			return errResourceConflict("configmap", names.ConfigMap)
		}
		existing.Data = files
		if existing.Labels == nil {
			existing.Labels = map[string]string{}
		}
		for k, v := range sessionLabels(code, clusterID, "configs") {
			existing.Labels[k] = v
		}
		_, updateErr := clientset.CoreV1().ConfigMaps(cfg.Namespace).Update(ctx, existing, metav1.UpdateOptions{})
		return updateErr
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "k8s:") {
			return err
		}
		return fmt.Errorf("k8s: update configmap failed: %w", err)
	}
	return nil
}

func ensureHeadlessServices(ctx context.Context, clientset kubernetes.Interface, cfg *SessionConfig, names *SessionResourceNames, code string, clusterID uint) error {
	clusterSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      names.ClusterSvc,
			Namespace: cfg.Namespace,
			Labels:    sessionLabels(code, clusterID, "cluster-service"),
		},
		Spec: corev1.ServiceSpec{
			ClusterIP: corev1.ClusterIPNone,

			PublishNotReadyAddresses: true,
			Selector:                 map[string]string{LabelClusterCodeKey: code, LabelEngineMemberKey: "true"},
			Ports: []corev1.ServicePort{
				{Name: "hazelcast-port", Port: int32(cfg.HazelcastPort), TargetPort: intstrPort(cfg.HazelcastPort)},
			},
		},
	}
	if err := upsertService(ctx, clientset, cfg.Namespace, clusterSvc); err != nil {
		return err
	}
	masterPortSpec := corev1.ServicePort{
		Name:       "http",
		Port:       int32(cfg.MasterHTTPPort),
		TargetPort: intstrPort(cfg.MasterHTTPPort),
	}
	masterSpec := corev1.ServiceSpec{

		Selector: podSelectorLabels(code, masterServiceComponent(cfg)),
		Ports:    []corev1.ServicePort{masterPortSpec},
	}
	if cfg.AccessMode == AccessModeExternal {

		masterSpec.Type = corev1.ServiceTypeNodePort
		if cfg.MasterNodePort >= 30000 && cfg.MasterNodePort <= 32767 {
			masterSpec.Ports[0].NodePort = int32(cfg.MasterNodePort)
		}
	} else {
		masterSpec.ClusterIP = corev1.ClusterIPNone
	}
	masterSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      names.MasterSvc,
			Namespace: cfg.Namespace,
			Labels:    sessionLabels(code, clusterID, "master-service"),
		},
		Spec: masterSpec,
	}
	return upsertService(ctx, clientset, cfg.Namespace, masterSvc)
}

func ResolveMasterBaseURL(ctx context.Context, mgr *ClientManager, cfg *SessionConfig, clusterCode string) (string, error) {
	if cfg == nil {
		return "", fmt.Errorf("k8s: session config is nil")
	}
	port := cfg.MasterHTTPPort
	if port <= 0 {
		port = 8080
	}
	ns := strings.TrimSpace(cfg.Namespace)
	if ns == "" {
		ns = "default"
	}
	serviceName := strings.TrimSpace(cfg.MasterServiceName)
	if serviceName == "" {
		serviceName = strings.TrimSpace(cfg.ClusterServiceName)
	}
	if serviceName == "" && strings.TrimSpace(clusterCode) != "" {
		serviceName = ResourceNamesFor(strings.TrimSpace(clusterCode)).MasterSvc
	}
	if cfg.AccessMode == AccessModeExternal {
		if ext := strings.TrimRight(strings.TrimSpace(cfg.ExternalBaseURL), "/"); ext != "" {
			return ext, nil
		}
		if mgr == nil {
			return "", fmt.Errorf("k8s: client manager is required to resolve external master NodePort")
		}
		nodePort := cfg.MasterNodePort
		clientset, err := mgr.Clientset(ctx, cfg.HostID)
		if err != nil {
			return "", err
		}
		if serviceName != "" {
			if svc, getErr := clientset.CoreV1().Services(ns).Get(ctx, serviceName, metav1.GetOptions{}); getErr == nil && svc != nil {
				for _, p := range svc.Spec.Ports {
					if p.NodePort > 0 {
						nodePort = int(p.NodePort)
						break
					}
				}
			} else if nodePort <= 0 {
				return "", fmt.Errorf("k8s: get master service %q failed: %w", serviceName, getErr)
			}
		}
		if nodePort <= 0 {
			return "", fmt.Errorf("k8s: master service %q has no allocated nodePort; configure external_base_url or redeploy in external mode", serviceName)
		}
		apiHost, hostErr := mgr.APIHost(ctx, cfg.HostID)
		if hostErr != nil {
			return "", hostErr
		}
		return "http://" + net.JoinHostPort(apiHost, strconv.Itoa(nodePort)), nil
	}
	if serviceName == "" {
		return "", fmt.Errorf("k8s: master service name is empty")
	}
	return fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", serviceName, ns, port), nil
}

func upsertService(ctx context.Context, clientset kubernetes.Interface, ns string, svc *corev1.Service) error {
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		existing, getErr := clientset.CoreV1().Services(ns).Get(ctx, svc.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			if _, createErr := clientset.CoreV1().Services(ns).Create(ctx, svc, metav1.CreateOptions{}); createErr != nil {
				return fmt.Errorf("k8s: create service %q failed: %w", svc.Name, createErr)
			}
			return nil
		}
		if getErr != nil {
			return fmt.Errorf("k8s: get service %q failed: %w", svc.Name, getErr)
		}
		if !isOwnedByCluster(existing.Labels, svc.Labels[LabelClusterCodeKey]) {
			return errResourceConflict("service", svc.Name)
		}
		desiredType := svc.Spec.Type
		if desiredType != "" {
			existing.Spec.Type = desiredType
		}
		ports := make([]corev1.ServicePort, len(svc.Spec.Ports))
		for i, p := range svc.Spec.Ports {
			if existing.Spec.Type == corev1.ServiceTypeNodePort && p.NodePort == 0 {
				for _, ep := range existing.Spec.Ports {
					if (p.Name != "" && ep.Name == p.Name) || ep.Port == p.Port {
						p.NodePort = ep.NodePort
						break
					}
				}
			} else if existing.Spec.Type == corev1.ServiceTypeClusterIP {
				p.NodePort = 0
			}
			ports[i] = p
		}
		existing.Spec.Ports = ports
		existing.Spec.Selector = svc.Spec.Selector
		existing.Spec.PublishNotReadyAddresses = svc.Spec.PublishNotReadyAddresses
		if existing.Labels == nil {
			existing.Labels = map[string]string{}
		}
		for k, v := range svc.Labels {
			existing.Labels[k] = v
		}
		_, updateErr := clientset.CoreV1().Services(ns).Update(ctx, existing, metav1.UpdateOptions{})
		return updateErr
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "k8s:") {
			return err
		}
		return fmt.Errorf("k8s: update service %q failed: %w", svc.Name, err)
	}
	return nil
}

func intstrPort(port int) intstr.IntOrString {
	return intstr.FromInt32(int32(port))
}

func sessionHazelcastConfigFile(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "hybrid":
		return "hazelcast.yaml"
	case "master":
		return "hazelcast-master.yaml"
	default:
		return "hazelcast-worker.yaml"
	}
}

func sessionContainerCommand(cfg *SessionConfig, role string) []string {
	direct := []string{"/opt/seatunnel/bin/seatunnel-cluster.sh", "-r", engineRoleArg(role)}
	if len(storageCredentialEnv(cfg, "storage-credentials")) == 0 {
		return direct
	}
	hazelcastFile := sessionHazelcastConfigFile(role)
	script := `set -eu
runtime_dir=/tmp/stx-runtime-config
rm -rf "$runtime_dir"
mkdir -p "$runtime_dir"
chmod 700 "$runtime_dir"
replace_var() {
  file=$1
  name=$2
  value=${!name-}
  [ -n "$value" ] || return 0
  yaml_value=$(printf '%s' "$value" | sed "s/'/''/g")
  escaped=$(printf '%s' "$yaml_value" | sed 's/[\\&|]/\\&/g')
  pattern='\${'"${name}"'}'
  sed -i "s|$pattern|$escaped|g" "$file"
}
materialize_config() {
  source_file=$1
  target_file="$runtime_dir/$(basename "$source_file")"
  cp "$source_file" "$target_file"
  chmod 600 "$target_file"
  for credential_name in STX_CHECKPOINT_STORAGE_ACCESS_KEY STX_CHECKPOINT_STORAGE_SECRET_KEY STX_IMAP_STORAGE_ACCESS_KEY STX_IMAP_STORAGE_SECRET_KEY; do
    replace_var "$target_file" "$credential_name"
  done
  printf '%s' "$target_file"
}
SEATUNNEL_CONFIG=$(materialize_config /opt/seatunnel/config/seatunnel.yaml)
export SEATUNNEL_CONFIG
HAZELCAST_CONFIG=$(materialize_config "/opt/seatunnel/config/` + hazelcastFile + `")
export HAZELCAST_CONFIG
exec /opt/seatunnel/bin/seatunnel-cluster.sh -r ` + engineRoleArg(role)
	return []string{"/bin/bash", "-c", script}
}

func ensureSessionStatefulSet(ctx context.Context, clientset kubernetes.Interface, cfg *SessionConfig, names *SessionResourceNames, code string, clusterID uint, role string, createRBAC bool, mountPreviewSink bool) error {
	var stsName string
	var replicas int
	var req ResourceRequirement
	switch role {
	case "master":
		stsName = names.MasterSTS
		replicas = cfg.MasterReplicas
		req = cfg.Resources.Master
	case "hybrid":

		stsName = names.MasterSTS + "-hybrid"
		if cfg.HybridWorkloadName != "" {
			stsName = cfg.HybridWorkloadName
		}
		replicas = cfg.HybridReplicas
		if replicas <= 0 {
			replicas = 2
		}
		if cfg.Resources.Hybrid != nil {
			req = *cfg.Resources.Hybrid
		}
	default:
		stsName = names.WorkerSTS
		replicas = cfg.WorkerReplicas
		req = cfg.Resources.Worker
	}

	selectorLabels := podSelectorLabels(code, role)

	podLabels := sessionLabels(code, clusterID, role)
	for k, v := range selectorLabels {
		podLabels[k] = v
	}

	volumeMounts := []corev1.VolumeMount{}
	for _, key := range sessionConfigMountKeys(cfg) {
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      "seatunnel-configs",
			MountPath: "/opt/seatunnel/config/" + key,
			SubPath:   key,
		})
	}
	volumes := []corev1.Volume{
		{
			Name: "seatunnel-configs",
			VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{Name: names.ConfigMap},
				},
			},
		},
	}
	if (role == "master" || role == "hybrid") && strings.TrimSpace(cfg.Storage.CheckpointPVC) != "" {
		volumes = append(volumes, corev1.Volume{
			Name: "checkpoint-data",
			VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
					ClaimName: strings.TrimSpace(cfg.Storage.CheckpointPVC),
				},
			},
		})
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      "checkpoint-data",
			MountPath: "/tmp/seatunnel",
		})
	}
	if mountPreviewSink {
		volumes = append(volumes, previewSinkVolume(names.PreviewSinkJarConfigMap))
		volumeMounts = append(volumeMounts, previewSinkVolumeMount())
	}

	volumeClaimTemplates := []corev1.PersistentVolumeClaim{}
	if dataSize := strings.TrimSpace(cfg.Storage.DataSize); dataSize != "" {
		quantity, err := resource.ParseQuantity(dataSize)
		if err != nil {
			return fmt.Errorf("k8s: invalid data storage size %q: %w", dataSize, err)
		}
		claim := corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "session-data", Labels: sessionLabels(code, clusterID, role+"-data")},
			Spec: corev1.PersistentVolumeClaimSpec{
				AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: quantity},
				},
			},
		}
		if storageClass := strings.TrimSpace(cfg.Storage.DataStorageClass); storageClass != "" {
			claim.Spec.StorageClassName = &storageClass
		}
		volumeClaimTemplates = append(volumeClaimTemplates, claim)
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      "session-data",
			MountPath: "/tmp/seatunnel/data",
		})
	}

	ports := []corev1.ContainerPort{
		{Name: "hazelcast-port", ContainerPort: int32(cfg.HazelcastPort)},
	}
	metricsPort := cfg.EffectiveMetricsPort()
	if role == "master" || role == "hybrid" {
		ports = append(ports, corev1.ContainerPort{Name: "http", ContainerPort: int32(cfg.MasterHTTPPort)})
		if metricsPort != cfg.MasterHTTPPort && metricsPort != cfg.HazelcastPort {
			ports = append(ports, corev1.ContainerPort{Name: "metrics", ContainerPort: int32(metricsPort)})
		}
	} else if metricsPort != cfg.HazelcastPort {
		ports = append(ports, corev1.ContainerPort{Name: "metrics", ContainerPort: int32(metricsPort)})
	}

	tcpHandler := func() corev1.ProbeHandler {
		return corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstrPort(cfg.HazelcastPort)}}
	}
	liveness := &corev1.Probe{
		ProbeHandler:        tcpHandler(),
		InitialDelaySeconds: 10,
		PeriodSeconds:       30,
		TimeoutSeconds:      5,
		FailureThreshold:    3,
		SuccessThreshold:    1,
	}
	readiness := &corev1.Probe{
		ProbeHandler:        tcpHandler(),
		InitialDelaySeconds: 10,
		PeriodSeconds:       10,
		TimeoutSeconds:      5,
		FailureThreshold:    3,
		SuccessThreshold:    1,
	}
	startupHandler := tcpHandler()
	if role == "master" || role == "hybrid" {
		readiness = &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{
					Path: "/overview",
					Port: intstrPort(cfg.MasterHTTPPort),
				},
			},
			InitialDelaySeconds: 10,
			PeriodSeconds:       10,
			TimeoutSeconds:      5,
			FailureThreshold:    3,
			SuccessThreshold:    1,
		}
		startupHandler = corev1.ProbeHandler{
			HTTPGet: &corev1.HTTPGetAction{
				Path: "/overview",
				Port: intstrPort(cfg.MasterHTTPPort),
			},
		}
	}
	startup := &corev1.Probe{
		ProbeHandler:     startupHandler,
		PeriodSeconds:    10,
		TimeoutSeconds:   5,
		FailureThreshold: 30,
		SuccessThreshold: 1,
	}

	allowPrivilegeEscalation := false
	container := corev1.Container{
		Name:            stsName,
		Image:           cfg.Image,
		ImagePullPolicy: corev1.PullPolicy(cfg.ImagePullPolicy),
		Command:         sessionContainerCommand(cfg, role),
		Ports:           ports,
		Env:             storageCredentialEnv(cfg, names.StorageCredentialSecret),
		VolumeMounts:    volumeMounts,
		LivenessProbe:   liveness,
		ReadinessProbe:  readiness,
		StartupProbe:    startup,
		Lifecycle: &corev1.Lifecycle{
			PreStop: &corev1.LifecycleHandler{
				Exec: &corev1.ExecAction{Command: []string{"/bin/sh", "-c", "kill -TERM 1 2>/dev/null || true; sleep 15"}},
			},
		},
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: &allowPrivilegeEscalation,
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
			},
		},
	}
	if req.CPU != "" || req.Memory != "" {
		resources := corev1.ResourceRequirements{
			Requests: corev1.ResourceList{},
			Limits:   corev1.ResourceList{},
		}
		if req.CPU != "" {
			q, err := resource.ParseQuantity(req.CPU)
			if err != nil {
				return fmt.Errorf("k8s: invalid %s cpu quantity %q: %w", role, req.CPU, err)
			}
			resources.Requests[corev1.ResourceCPU] = q
			resources.Limits[corev1.ResourceCPU] = q
		}
		if req.Memory != "" {
			q, err := resource.ParseQuantity(req.Memory)
			if err != nil {
				return fmt.Errorf("k8s: invalid %s memory quantity %q: %w", role, req.Memory, err)
			}
			resources.Requests[corev1.ResourceMemory] = q
			resources.Limits[corev1.ResourceMemory] = q
		}
		container.Resources = resources
	}

	pullSecrets := []corev1.LocalObjectReference{}
	for _, name := range cfg.ImagePullSecrets {
		if strings.TrimSpace(name) != "" {
			pullSecrets = append(pullSecrets, corev1.LocalObjectReference{Name: strings.TrimSpace(name)})
		}
	}

	serviceAccount := strings.TrimSpace(cfg.ServiceAccount)
	if serviceAccount == "" && createRBAC {
		serviceAccount = names.ServiceAccount
	}
	var automountSA *bool
	if serviceAccount == "" || serviceAccount == "default" {
		disabled := false
		automountSA = &disabled
	}

	gracePeriod := int64(120)
	nodeSelector := cfg.EffectiveNodeSelectorForRole(role)
	tolerations := cfg.EffectiveTolerationsForRole(role)
	podAnnotations := map[string]string{
		"stx.seatunnel.apache.org/config-sha256": deployedSessionConfigHash(ctx, clientset, cfg, names, code),
	}
	if credentialVersion := storageCredentialSecretVersion(ctx, clientset, cfg.Namespace, names.StorageCredentialSecret); credentialVersion != "" {
		podAnnotations["stx.seatunnel.apache.org/storage-credentials-version"] = credentialVersion
	}
	seccompProfile := corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      stsName,
			Namespace: cfg.Namespace,
			Labels:    sessionLabels(code, clusterID, role),
		},
		Spec: appsv1.StatefulSetSpec{
			ServiceName:         names.MasterSvc,
			Replicas:            int32ptr(int32(replicas)),
			PodManagementPolicy: appsv1.ParallelPodManagement,
			UpdateStrategy: appsv1.StatefulSetUpdateStrategy{
				Type: appsv1.RollingUpdateStatefulSetStrategyType,
			},
			Selector: &metav1.LabelSelector{MatchLabels: selectorLabels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: podLabels, Annotations: podAnnotations},
				Spec: corev1.PodSpec{
					SecurityContext:               &corev1.PodSecurityContext{SeccompProfile: &seccompProfile},
					ServiceAccountName:            serviceAccount,
					AutomountServiceAccountToken:  automountSA,
					TerminationGracePeriodSeconds: &gracePeriod,
					ImagePullSecrets:              pullSecrets,
					NodeSelector:                  nodeSelector,
					Tolerations:                   tolerations,
					Containers:                    []corev1.Container{container},
					Volumes:                       volumes,
				},
			},
		},
	}
	if len(volumeClaimTemplates) > 0 {
		sts.Spec.VolumeClaimTemplates = volumeClaimTemplates
	}
	if role == "worker" {
		sts.Spec.ServiceName = names.ClusterSvc
	}

	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		existing, getErr := clientset.AppsV1().StatefulSets(cfg.Namespace).Get(ctx, stsName, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			if _, createErr := clientset.AppsV1().StatefulSets(cfg.Namespace).Create(ctx, sts, metav1.CreateOptions{}); createErr != nil {
				return fmt.Errorf("k8s: create statefulset %q failed: %w", stsName, createErr)
			}
			return nil
		}
		if getErr != nil {
			return fmt.Errorf("k8s: get statefulset %q failed: %w", stsName, getErr)
		}
		if !isOwnedByCluster(existing.Labels, code) {
			return errResourceConflict("statefulset", stsName)
		}
		existing.Spec.Replicas = sts.Spec.Replicas
		existing.Spec.Template = sts.Spec.Template
		existing.Spec.ServiceName = sts.Spec.ServiceName
		if existing.Labels == nil {
			existing.Labels = map[string]string{}
		}
		for k, v := range sts.Labels {
			existing.Labels[k] = v
		}
		_, updateErr := clientset.AppsV1().StatefulSets(cfg.Namespace).Update(ctx, existing, metav1.UpdateOptions{})
		return updateErr
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "k8s:") {
			return err
		}
		return fmt.Errorf("k8s: update statefulset %q failed: %w", stsName, err)
	}
	return nil
}

func (s *SessionManager) Uninstall(ctx context.Context, cfg *SessionConfig, clusterCode string) error {
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return err
	}
	ns := cfg.Namespace
	names := ResourceNamesFor(clusterCode)
	var errs []string
	var forbidden []string
	scaleZeroPayload := []byte(`{"spec":{"replicas":0}}`)
	deleteOne := func(kind string, del func() error, onForbidden func()) {
		err := del()
		if err == nil || apierrors.IsNotFound(err) {
			return
		}
		if apierrors.IsForbidden(err) {
			if onForbidden != nil {
				onForbidden()
			}
			forbidden = append(forbidden, kind)
			return
		}
		errs = append(errs, fmt.Sprintf("%s: %v", kind, err))
	}
	policy := metav1.DeletePropagationBackground

	deleteOneRBAC := func(kind string, del func() error) {
		if err := del(); err != nil && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err) {
			errs = append(errs, fmt.Sprintf("%s: %v", kind, err))
		}
	}
	scaleSTSZero := func(name string) {
		_, _ = clientset.AppsV1().StatefulSets(ns).Patch(ctx, name, types.MergePatchType, scaleZeroPayload, metav1.PatchOptions{})
	}
	scaleDeployZero := func(name string) {
		_, _ = clientset.AppsV1().Deployments(ns).Patch(ctx, name, types.MergePatchType, scaleZeroPayload, metav1.PatchOptions{})
	}
	deleteOne("statefulset/"+names.MasterSTS, func() error {
		obj, err := clientset.AppsV1().StatefulSets(ns).Get(ctx, names.MasterSTS, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.AppsV1().StatefulSets(ns).Delete(ctx, names.MasterSTS, metav1.DeleteOptions{PropagationPolicy: &policy})
	}, func() { scaleSTSZero(names.MasterSTS) })
	deleteOne("statefulset/"+names.WorkerSTS, func() error {
		obj, err := clientset.AppsV1().StatefulSets(ns).Get(ctx, names.WorkerSTS, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.AppsV1().StatefulSets(ns).Delete(ctx, names.WorkerSTS, metav1.DeleteOptions{PropagationPolicy: &policy})
	}, func() { scaleSTSZero(names.WorkerSTS) })
	deleteOne("statefulset/"+names.MasterSTS+"-hybrid", func() error {
		obj, err := clientset.AppsV1().StatefulSets(ns).Get(ctx, names.MasterSTS+"-hybrid", metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.AppsV1().StatefulSets(ns).Delete(ctx, names.MasterSTS+"-hybrid", metav1.DeleteOptions{PropagationPolicy: &policy})
	}, func() { scaleSTSZero(names.MasterSTS + "-hybrid") })
	deleteOne("service/"+names.ClusterSvc, func() error {
		obj, err := clientset.CoreV1().Services(ns).Get(ctx, names.ClusterSvc, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.CoreV1().Services(ns).Delete(ctx, names.ClusterSvc, metav1.DeleteOptions{})
	}, nil)
	deleteOne("service/"+names.MasterSvc, func() error {
		obj, err := clientset.CoreV1().Services(ns).Get(ctx, names.MasterSvc, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.CoreV1().Services(ns).Delete(ctx, names.MasterSvc, metav1.DeleteOptions{})
	}, nil)
	deleteOne("configmap/"+names.ConfigMap, func() error {
		obj, err := clientset.CoreV1().ConfigMaps(ns).Get(ctx, names.ConfigMap, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.CoreV1().ConfigMaps(ns).Delete(ctx, names.ConfigMap, metav1.DeleteOptions{})
	}, nil)
	deleteOneRBAC("serviceaccount/"+names.ServiceAccount, func() error {
		obj, err := clientset.CoreV1().ServiceAccounts(ns).Get(ctx, names.ServiceAccount, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.CoreV1().ServiceAccounts(ns).Delete(ctx, names.ServiceAccount, metav1.DeleteOptions{})
	})
	deleteOneRBAC("secret/"+names.RegistryCredentialSecret, func() error {
		obj, err := clientset.CoreV1().Secrets(ns).Get(ctx, names.RegistryCredentialSecret, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.CoreV1().Secrets(ns).Delete(ctx, names.RegistryCredentialSecret, metav1.DeleteOptions{})
	})
	deleteOneRBAC("secret/"+names.StorageCredentialSecret, func() error {
		obj, err := clientset.CoreV1().Secrets(ns).Get(ctx, names.StorageCredentialSecret, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.CoreV1().Secrets(ns).Delete(ctx, names.StorageCredentialSecret, metav1.DeleteOptions{})
	})
	deleteOneRBAC("role/"+names.Role, func() error {
		obj, err := clientset.RbacV1().Roles(ns).Get(ctx, names.Role, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.RbacV1().Roles(ns).Delete(ctx, names.Role, metav1.DeleteOptions{})
	})
	deleteOneRBAC("rolebinding/"+names.RoleBinding, func() error {
		obj, err := clientset.RbacV1().RoleBindings(ns).Get(ctx, names.RoleBinding, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.RbacV1().RoleBindings(ns).Delete(ctx, names.RoleBinding, metav1.DeleteOptions{})
	})

	proxyDeployment, proxyService, proxyJarCM := ProxyResourceNames(clusterCode)
	deleteOne("deployment/"+proxyDeployment, func() error {
		obj, err := clientset.AppsV1().Deployments(ns).Get(ctx, proxyDeployment, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.AppsV1().Deployments(ns).Delete(ctx, proxyDeployment, metav1.DeleteOptions{PropagationPolicy: &policy})
	}, func() { scaleDeployZero(proxyDeployment) })
	deleteOne("service/"+proxyService, func() error {
		obj, err := clientset.CoreV1().Services(ns).Get(ctx, proxyService, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.CoreV1().Services(ns).Delete(ctx, proxyService, metav1.DeleteOptions{})
	}, nil)
	deleteOne("configmap/"+proxyJarCM, func() error {
		obj, err := clientset.CoreV1().ConfigMaps(ns).Get(ctx, proxyJarCM, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.CoreV1().ConfigMaps(ns).Delete(ctx, proxyJarCM, metav1.DeleteOptions{})
	}, nil)
	deleteOne("configmap/"+names.PreviewSinkJarConfigMap, func() error {
		obj, err := clientset.CoreV1().ConfigMaps(ns).Get(ctx, names.PreviewSinkJarConfigMap, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.CoreV1().ConfigMaps(ns).Delete(ctx, names.PreviewSinkJarConfigMap, metav1.DeleteOptions{})
	}, nil)
	if len(forbidden) > 0 {
		msg := fmt.Errorf("%w (%s); scaled workloads to 0 where permitted — run manually: %s",
			ErrWorkloadDeleteForbidden, strings.Join(forbidden, ", "), ManualCleanupCommand(ns, clusterCode))
		if len(errs) > 0 {
			return fmt.Errorf("%w; additional errors: %s", msg, strings.Join(errs, "; "))
		}
		return msg
	}
	if len(errs) > 0 {
		return fmt.Errorf("k8s: uninstall partially failed: %s", strings.Join(errs, "; "))
	}
	return nil
}

var ErrWorkloadDeleteForbidden = errors.New("k8s: workload delete forbidden")

type adoptedWorkloadTarget struct {
	kind string
	name string
}

func adoptedWorkloadTargets(cfg *SessionConfig) []adoptedWorkloadTarget {
	if cfg == nil {
		return nil
	}
	seen := make(map[string]struct{})
	out := make([]adoptedWorkloadTarget, 0, 2)
	add := func(kind, name string) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		k := strings.ToLower(strings.TrimSpace(kind))
		if k != "deployment" {
			k = "statefulset"
		}
		key := k + "/" + name
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out = append(out, adoptedWorkloadTarget{kind: k, name: name})
	}
	if cfg.IsHybrid() {
		add(cfg.MasterWorkloadKind, cfg.HybridWorkloadName)
		if len(out) == 0 {
			add(cfg.MasterWorkloadKind, cfg.MasterWorkloadName)
		}
	} else {
		add(cfg.MasterWorkloadKind, cfg.MasterWorkloadName)
		add(cfg.WorkerWorkloadKind, cfg.WorkerWorkloadName)
	}
	return out
}

func AdoptedCleanupTargets(cfg *SessionConfig) []string {
	if cfg == nil {
		return nil
	}
	workloads := adoptedWorkloadTargets(cfg)
	out := make([]string, 0, len(workloads)+1)
	for _, w := range workloads {
		out = append(out, w.kind+"/"+w.name)
	}
	if svc := strings.TrimSpace(cfg.MasterServiceName); svc != "" {
		out = append(out, "service/"+svc)
	}
	return out
}

func (s *SessionManager) UninstallAdoptedWorkloads(ctx context.Context, cfg *SessionConfig) error {
	if cfg == nil {
		return nil
	}
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return err
	}
	ns := cfg.Namespace
	var errs []string
	var forbidden []string
	scaleZeroPayload := []byte(`{"spec":{"replicas":0}}`)
	policy := metav1.DeletePropagationBackground

	deleteOne := func(ref string, del func() error, onForbidden func()) {
		err := del()
		if err == nil || apierrors.IsNotFound(err) {
			return
		}
		if apierrors.IsForbidden(err) {
			if onForbidden != nil {
				onForbidden()
			}
			forbidden = append(forbidden, ref)
			return
		}
		errs = append(errs, fmt.Sprintf("%s: %v", ref, err))
	}

	for _, target := range adoptedWorkloadTargets(cfg) {
		target := target
		ref := target.kind + "/" + target.name
		if target.kind == "deployment" {
			deleteOne(ref, func() error {
				return clientset.AppsV1().Deployments(ns).Delete(ctx, target.name, metav1.DeleteOptions{PropagationPolicy: &policy})
			}, func() {
				_, _ = clientset.AppsV1().Deployments(ns).Patch(ctx, target.name, types.MergePatchType, scaleZeroPayload, metav1.PatchOptions{})
			})
		} else {
			deleteOne(ref, func() error {
				return clientset.AppsV1().StatefulSets(ns).Delete(ctx, target.name, metav1.DeleteOptions{PropagationPolicy: &policy})
			}, func() {
				_, _ = clientset.AppsV1().StatefulSets(ns).Patch(ctx, target.name, types.MergePatchType, scaleZeroPayload, metav1.PatchOptions{})
			})
		}
	}

	if masterSvc := strings.TrimSpace(cfg.MasterServiceName); masterSvc != "" {
		deleteOne("service/"+masterSvc, func() error {
			return clientset.CoreV1().Services(ns).Delete(ctx, masterSvc, metav1.DeleteOptions{})
		}, nil)
	}

	if len(forbidden) > 0 {
		msg := fmt.Errorf("%w (%s); scaled workloads to 0 where permitted — ensure RBAC delete permissions (rbac.allowDelete=true) are enabled for namespace %q",
			ErrWorkloadDeleteForbidden, strings.Join(forbidden, ", "), ns)
		if len(errs) > 0 {
			return fmt.Errorf("%w; additional errors: %s", msg, strings.Join(errs, "; "))
		}
		return msg
	}
	if len(errs) > 0 {
		return fmt.Errorf("k8s: adopted workload cleanup partially failed: %s", strings.Join(errs, "; "))
	}
	return nil
}

func int32ptr(v int32) *int32 { return &v }

type dockerConfigAuthEntry struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Auth     string `json:"auth"`
}

type dockerConfigPayload struct {
	Auths map[string]dockerConfigAuthEntry `json:"auths"`
}

func EnsureRegistryCredentialSecret(ctx context.Context, clientset kubernetes.Interface, namespace, clusterCode, host, username, password string) (string, error) {
	names := ResourceNamesFor(clusterCode)
	secretName := names.RegistryCredentialSecret
	authKey := DockerConfigAuthKey(host)
	if authKey == "" || username == "" || password == "" {
		return "", fmt.Errorf("k8s: registry credential requires host/username/password")
	}
	auth := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
	entry := dockerConfigAuthEntry{
		Username: username,
		Password: password,
		Auth:     auth,
	}
	labels := map[string]string{
		"app.kubernetes.io/managed-by": "stx",
		LabelClusterCodeKey:            clusterCode,
	}
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		existing, getErr := clientset.CoreV1().Secrets(namespace).Get(ctx, secretName, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			payload, marshalErr := json.Marshal(dockerConfigPayload{
				Auths: map[string]dockerConfigAuthEntry{authKey: entry},
			})
			if marshalErr != nil {
				return fmt.Errorf("k8s: marshal dockerconfigjson: %w", marshalErr)
			}
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: namespace, Labels: labels},
				Type:       corev1.SecretTypeDockerConfigJson,
				Data:       map[string][]byte{corev1.DockerConfigJsonKey: payload},
			}
			if _, createErr := clientset.CoreV1().Secrets(namespace).Create(ctx, secret, metav1.CreateOptions{}); createErr != nil {
				return fmt.Errorf("k8s: create registry credential secret: %w", createErr)
			}
			return nil
		}
		if getErr != nil {
			return fmt.Errorf("k8s: get registry credential secret: %w", getErr)
		}
		if !isOwnedByCluster(existing.Labels, clusterCode) {
			return errResourceConflict("secret", secretName)
		}
		merged := dockerConfigPayload{Auths: map[string]dockerConfigAuthEntry{}}
		if raw := existing.Data[corev1.DockerConfigJsonKey]; len(raw) > 0 {
			_ = json.Unmarshal(raw, &merged)
			if merged.Auths == nil {
				merged.Auths = map[string]dockerConfigAuthEntry{}
			}
		}
		merged.Auths[authKey] = entry
		payload, marshalErr := json.Marshal(merged)
		if marshalErr != nil {
			return fmt.Errorf("k8s: marshal merged dockerconfigjson: %w", marshalErr)
		}
		existing.Type = corev1.SecretTypeDockerConfigJson
		if existing.Data == nil {
			existing.Data = map[string][]byte{}
		}
		existing.Data[corev1.DockerConfigJsonKey] = payload
		_, updateErr := clientset.CoreV1().Secrets(namespace).Update(ctx, existing, metav1.UpdateOptions{})
		return updateErr
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "k8s:") {
			return "", err
		}
		return "", fmt.Errorf("k8s: update registry credential secret: %w", err)
	}
	return secretName, nil
}

func DockerConfigAuthKey(host string) string {
	trimmed := SanitizeRegistryHost(host)
	if strings.EqualFold(trimmed, "docker.io") || strings.EqualFold(trimmed, "index.docker.io") || strings.EqualFold(trimmed, "registry-1.docker.io") {
		return "https://index.docker.io/v1/"
	}
	return strings.ToLower(trimmed)
}

func SanitizeRegistryHost(host string) string {
	trimmed := strings.TrimSpace(host)
	trimmed = strings.TrimPrefix(trimmed, "http://")
	trimmed = strings.TrimPrefix(trimmed, "https://")
	return strings.TrimRight(trimmed, "/")
}

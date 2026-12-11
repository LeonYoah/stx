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

package cluster

import (
	"context"
	"fmt"
	"strings"

	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

type adoptedWorkloadSnapshot struct {
	Image          string
	MasterReplicas int
	WorkerReplicas int
	HybridReplicas int
}

func normalizeAdoptedWorkloadKind(kind string) string {
	if strings.EqualFold(strings.TrimSpace(kind), "Deployment") {
		return "deployment"
	}
	return "statefulset"
}

func firstPodContainerImage(spec *corev1.PodSpec) string {
	if spec == nil || len(spec.Containers) == 0 {
		return ""
	}
	return strings.TrimSpace(spec.Containers[0].Image)
}

func masterServiceNodePort(svc *corev1.Service, preferredPort int) int {
	if svc == nil {
		return 0
	}
	for _, p := range svc.Spec.Ports {
		if p.NodePort <= 0 {
			continue
		}
		lowerName := strings.ToLower(strings.TrimSpace(p.Name))
		if (preferredPort > 0 && int(p.Port) == preferredPort) ||
			strings.Contains(lowerName, "http") ||
			lowerName == "rest" ||
			lowerName == "api" {
			return int(p.NodePort)
		}
	}
	for _, p := range svc.Spec.Ports {
		if p.NodePort > 0 {
			return int(p.NodePort)
		}
	}
	return 0
}

func verifyAdoptedK8sObjectsExist(ctx context.Context, mgr *k8s.ClientManager, cfg *k8s.SessionConfig) []string {
	missing, _, _ := verifyAdoptedK8sObjects(ctx, mgr, cfg)
	return missing
}

func verifyAdoptedK8sObjects(ctx context.Context, mgr *k8s.ClientManager, cfg *k8s.SessionConfig) ([]string, *adoptedWorkloadSnapshot, error) {
	missing := make([]string, 0)
	snapshot := &adoptedWorkloadSnapshot{}
	if cfg == nil || mgr == nil || cfg.HostID == 0 {
		return missing, snapshot, nil
	}
	clientset, err := mgr.Clientset(ctx, cfg.HostID)
	if err != nil {
		missing = append(missing, fmt.Sprintf("kube-client: %v", err))
		return missing, snapshot, nil
	}
	ns := cfg.Namespace
	if _, err := clientset.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{}); err != nil && !apierrors.IsForbidden(err) {
		if apierrors.IsNotFound(err) {
			missing = append(missing, fmt.Sprintf("namespace/%s", ns))
		} else {
			missing = append(missing, fmt.Sprintf("namespace/%s: %v", ns, err))
		}
		return missing, snapshot, nil
	}
	type namedObject struct {
		kind string
		name string
		role string
	}
	objects := make([]namedObject, 0)
	if cfg.IsHybrid() {
		hybridName := strings.TrimSpace(cfg.HybridWorkloadName)
		if hybridName == "" {
			missing = append(missing, fmt.Sprintf("%s/<hybrid_workload_name> (ns %s)", normalizeAdoptedWorkloadKind(cfg.MasterWorkloadKind), ns))
		} else {
			objects = append(objects, namedObject{kind: normalizeAdoptedWorkloadKind(cfg.MasterWorkloadKind), name: hybridName, role: "hybrid"})
		}
	} else {
		if cfg.MasterWorkloadName != "" {
			objects = append(objects, namedObject{kind: normalizeAdoptedWorkloadKind(cfg.MasterWorkloadKind), name: cfg.MasterWorkloadName, role: "master"})
		}
		if cfg.WorkerWorkloadName != "" {
			objects = append(objects, namedObject{kind: normalizeAdoptedWorkloadKind(cfg.WorkerWorkloadKind), name: cfg.WorkerWorkloadName, role: "worker"})
		}
	}
	masterSvcToInspect := strings.TrimSpace(cfg.MasterServiceName)
	if masterSvcToInspect != "" {
		objects = append(objects, namedObject{kind: "service", name: masterSvcToInspect, role: "master-service"})
	} else if cfg.AccessMode == k8s.AccessModeExternal && strings.TrimSpace(cfg.ExternalBaseURL) == "" && strings.TrimSpace(cfg.ClusterServiceName) != "" {
		masterSvcToInspect = strings.TrimSpace(cfg.ClusterServiceName)
		objects = append(objects, namedObject{kind: "service", name: masterSvcToInspect, role: "master-service"})
	}
	if cfg.ConfigMapName != "" {
		objects = append(objects, namedObject{kind: "configmap", name: cfg.ConfigMapName, role: "configmap"})
	}

	var inspectedMasterSvc *corev1.Service
	for _, obj := range objects {
		var getErr error
		switch obj.kind {
		case "statefulset":
			sts, err := clientset.AppsV1().StatefulSets(ns).Get(ctx, obj.name, metav1.GetOptions{})
			getErr = err
			if err == nil && sts != nil {
				if img := firstPodContainerImage(&sts.Spec.Template.Spec); img != "" && (snapshot.Image == "" || obj.role == "master" || obj.role == "hybrid") {
					snapshot.Image = img
				}
				replicas := 0
				if sts.Spec.Replicas != nil {
					replicas = int(*sts.Spec.Replicas)
				} else if obj.role == "hybrid" {
					replicas = 1
				}
				if replicas > 0 {
					switch obj.role {
					case "hybrid":
						snapshot.HybridReplicas = replicas
						snapshot.MasterReplicas = replicas
					case "master":
						snapshot.MasterReplicas = replicas
					case "worker":
						snapshot.WorkerReplicas = replicas
					}
				}
			}
		case "deployment":
			dep, err := clientset.AppsV1().Deployments(ns).Get(ctx, obj.name, metav1.GetOptions{})
			getErr = err
			if err == nil && dep != nil {
				if img := firstPodContainerImage(&dep.Spec.Template.Spec); img != "" && (snapshot.Image == "" || obj.role == "master" || obj.role == "hybrid") {
					snapshot.Image = img
				}
				replicas := 0
				if dep.Spec.Replicas != nil {
					replicas = int(*dep.Spec.Replicas)
				} else if obj.role == "hybrid" {
					replicas = 1
				}
				if replicas > 0 {
					switch obj.role {
					case "hybrid":
						snapshot.HybridReplicas = replicas
						snapshot.MasterReplicas = replicas
					case "master":
						snapshot.MasterReplicas = replicas
					case "worker":
						snapshot.WorkerReplicas = replicas
					}
				}
			}
		case "service":
			svc, err := clientset.CoreV1().Services(ns).Get(ctx, obj.name, metav1.GetOptions{})
			getErr = err
			if err == nil && svc != nil && obj.role == "master-service" {
				inspectedMasterSvc = svc
			}
		case "configmap":
			_, getErr = clientset.CoreV1().ConfigMaps(ns).Get(ctx, obj.name, metav1.GetOptions{})
		}
		if getErr != nil {
			if apierrors.IsNotFound(getErr) {
				missing = append(missing, fmt.Sprintf("%s/%s (ns %s)", obj.kind, obj.name, ns))
			} else {
				missing = append(missing, fmt.Sprintf("%s/%s: %v", obj.kind, obj.name, getErr))
			}
		}
	}

	if len(missing) == 0 && cfg.AccessMode == k8s.AccessModeExternal && strings.TrimSpace(cfg.ExternalBaseURL) == "" {
		detectedNodePort := masterServiceNodePort(inspectedMasterSvc, cfg.MasterHTTPPort)
		if detectedNodePort > 0 {
			if cfg.MasterNodePort == 0 {
				cfg.MasterNodePort = detectedNodePort
			}
		} else if cfg.MasterNodePort == 0 {
			if inspectedMasterSvc != nil {
				svcType := string(inspectedMasterSvc.Spec.Type)
				if svcType == "" {
					svcType = string(corev1.ServiceTypeClusterIP)
				}
				return missing, snapshot, fmt.Errorf("%w: %s", ErrK8sAdoptExternalURLRequired, fmt.Sprintf(
					locale.Pick(ctx,
						"当前主机为外部访问模式，Master Service %q 类型为 %s（非 NodePort），无法直连引擎探活，请填写 Master 外部访问地址（Ingress / LoadBalancer / NodePort）",
						"host uses external access mode, and Master Service %q has type %s (not NodePort); provide external_base_url (Ingress / LoadBalancer / NodePort) so STX can reach the engine"),
					inspectedMasterSvc.Name, svcType,
				))
			}
			return missing, snapshot, fmt.Errorf("%w: %s", ErrK8sAdoptExternalURLRequired, locale.Pick(ctx,
				"当前主机为外部访问模式，且未检测到可用的 NodePort Master Service，请填写 Master 外部访问地址（Ingress / LoadBalancer / NodePort）",
				"host uses external access mode and no NodePort Master Service was detected; provide external_base_url (Ingress / LoadBalancer / NodePort)"))
		}
	}

	return missing, snapshot, nil
}

func cleanupFailedK8sDeploy(ctx context.Context, mgr *k8s.ClientManager, cfg *k8s.SessionConfig, clusterCode string) error {
	if cfg == nil || mgr == nil || cfg.HostID == 0 {
		return nil
	}
	clientset, err := mgr.Clientset(ctx, cfg.HostID)
	if err != nil {
		return err
	}
	ns := cfg.Namespace
	selector := "app.kubernetes.io/managed-by=stx," + k8s.LabelClusterCodeKey + "=" + clusterCode
	listOpts := metav1.ListOptions{LabelSelector: selector}
	deletePolicy := metav1.DeletePropagationBackground
	deleteOpts := metav1.DeleteOptions{PropagationPolicy: &deletePolicy}
	failures := make([]string, 0)
	forbidden := make([]string, 0)
	scaleZeroPayload := []byte(`{"spec":{"replicas":0}}`)
	remove := func(kind string, items []string) {
		for i := len(items) - 1; i >= 0; i-- {
			name := items[i]
			var delErr error
			switch kind {
			case "statefulset":
				delErr = clientset.AppsV1().StatefulSets(ns).Delete(ctx, name, deleteOpts)
			case "deployment":
				delErr = clientset.AppsV1().Deployments(ns).Delete(ctx, name, deleteOpts)
			case "service":
				delErr = clientset.CoreV1().Services(ns).Delete(ctx, name, deleteOpts)
			case "configmap":
				delErr = clientset.CoreV1().ConfigMaps(ns).Delete(ctx, name, deleteOpts)
			case "secret":
				delErr = clientset.CoreV1().Secrets(ns).Delete(ctx, name, deleteOpts)
			case "serviceaccount":
				delErr = clientset.CoreV1().ServiceAccounts(ns).Delete(ctx, name, deleteOpts)
			case "role":
				delErr = clientset.RbacV1().Roles(ns).Delete(ctx, name, deleteOpts)
			case "rolebinding":
				delErr = clientset.RbacV1().RoleBindings(ns).Delete(ctx, name, deleteOpts)
			}
			if delErr != nil && !apierrors.IsNotFound(delErr) {
				if apierrors.IsForbidden(delErr) {
					if kind == "secret" || kind == "serviceaccount" || kind == "role" || kind == "rolebinding" {
						continue
					}
					switch kind {
					case "statefulset":
						_, _ = clientset.AppsV1().StatefulSets(ns).Patch(ctx, name, types.MergePatchType, scaleZeroPayload, metav1.PatchOptions{})
					case "deployment":
						_, _ = clientset.AppsV1().Deployments(ns).Patch(ctx, name, types.MergePatchType, scaleZeroPayload, metav1.PatchOptions{})
					}
					forbidden = append(forbidden, fmt.Sprintf("%s/%s", kind, name))
					continue
				}
				failures = append(failures, fmt.Sprintf("%s/%s: %v", kind, name, delErr))
			}
		}
	}
	if list, err := clientset.AppsV1().StatefulSets(ns).List(ctx, listOpts); err == nil {
		names := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			names = append(names, item.Name)
		}
		remove("statefulset", names)
	} else {
		failures = append(failures, fmt.Sprintf("list statefulsets: %v", err))
	}
	if list, err := clientset.AppsV1().Deployments(ns).List(ctx, listOpts); err == nil {
		names := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			names = append(names, item.Name)
		}
		remove("deployment", names)
	} else {
		failures = append(failures, fmt.Sprintf("list deployments: %v", err))
	}
	if list, err := clientset.CoreV1().Services(ns).List(ctx, listOpts); err == nil {
		names := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			names = append(names, item.Name)
		}
		remove("service", names)
	}
	if list, err := clientset.CoreV1().ConfigMaps(ns).List(ctx, listOpts); err == nil {
		names := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			names = append(names, item.Name)
		}
		remove("configmap", names)
	}
	if list, err := clientset.CoreV1().Secrets(ns).List(ctx, listOpts); err == nil {
		names := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			names = append(names, item.Name)
		}
		remove("secret", names)
	}
	if list, err := clientset.CoreV1().ServiceAccounts(ns).List(ctx, listOpts); err == nil {
		names := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			names = append(names, item.Name)
		}
		remove("serviceaccount", names)
	}
	if list, err := clientset.RbacV1().Roles(ns).List(ctx, listOpts); err == nil {
		names := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			names = append(names, item.Name)
		}
		remove("role", names)
	}
	if list, err := clientset.RbacV1().RoleBindings(ns).List(ctx, listOpts); err == nil {
		names := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			names = append(names, item.Name)
		}
		remove("rolebinding", names)
	}
	if len(forbidden) > 0 {
		cmd := k8s.ManualCleanupCommand(ns, clusterCode)
		msg := fmt.Sprintf(locale.Pick(ctx,
			"当前凭据缺少删除权限（已尽力将工作负载缩容至 0），请手动执行清理：%s（未删：%s）",
			"credential lacks delete permission (workloads scaled to 0 where permitted); run manually: %s (remaining: %s)"),
			cmd, strings.Join(forbidden, ", "))
		if len(failures) > 0 {
			return fmt.Errorf("%s；%s", msg, strings.Join(failures, "；"))
		}
		return fmt.Errorf("%s", msg)
	}
	if len(failures) > 0 {
		return fmt.Errorf("%s: %s", locale.Pick(ctx, "部分资源回收失败", "partial cleanup failure"), strings.Join(failures, "；"))
	}
	return nil
}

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
	"encoding/hex"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

const (
	PreviewSinkJarMountDir   = "/opt/stx-preview"
	PreviewSinkJarFileKey    = "stx-preview-sink.jar"
	PreviewSinkJarMountPath  = "/opt/stx-preview/stx-preview-sink.jar"
	PreviewSinkJarVolumeName = "stx-preview-sink-jar"
	previewSinkJarCMNameTmpl = "stx-preview-sink-jar-%s"
	previewSinkSHAAnnotation = "stx.seatunnel.apache.org/jar-sha256"
	previewSinkJarMaxBytes   = 900 * 1024
)

type PreviewSinkJarLoader func(clusterVersion string) ([]byte, error)

type PreviewSinkAttachSpec struct {
	ClusterCode string
	ClusterID   uint
	JarBytes    []byte
}

type SessionPreviewSinkMountState string

const (
	PreviewSinkMountReady      SessionPreviewSinkMountState = "ready"
	PreviewSinkMountRollingOut SessionPreviewSinkMountState = "rolling_out"
	PreviewSinkMountAbsent     SessionPreviewSinkMountState = "absent"
)

func PreviewSinkConfigMapName(clusterCode string) string {
	return fmt.Sprintf(previewSinkJarCMNameTmpl, strings.TrimSpace(clusterCode))
}

func validatePreviewSinkJarBytes(jarBytes []byte) (string, error) {
	if len(jarBytes) == 0 || len(jarBytes) > previewSinkJarMaxBytes {
		return "", fmt.Errorf("k8s: preview sink jar size %d bytes exceeds the ConfigMap binaryData budget", len(jarBytes))
	}
	sum := sha256.Sum256(jarBytes)
	return hex.EncodeToString(sum[:]), nil
}

func previewSinkVolume(cmName string) corev1.Volume {
	return corev1.Volume{
		Name: PreviewSinkJarVolumeName,
		VolumeSource: corev1.VolumeSource{
			ConfigMap: &corev1.ConfigMapVolumeSource{
				LocalObjectReference: corev1.LocalObjectReference{Name: cmName},
			},
		},
	}
}

func previewSinkVolumeMount() corev1.VolumeMount {
	return corev1.VolumeMount{
		Name:      PreviewSinkJarVolumeName,
		MountPath: PreviewSinkJarMountDir,
		ReadOnly:  true,
	}
}

func podSpecHasPreviewSinkMount(spec *corev1.PodSpec, cmName, workloadName string) bool {
	if spec == nil || strings.TrimSpace(cmName) == "" {
		return false
	}
	hasVolume := false
	for _, v := range spec.Volumes {
		if v.Name == PreviewSinkJarVolumeName && v.ConfigMap != nil && v.ConfigMap.Name == cmName {
			hasVolume = true
			break
		}
	}
	if !hasVolume {
		return false
	}
	idx := selectMainWorkloadContainerIndex(spec.Containers, workloadName)
	if idx < 0 || idx >= len(spec.Containers) {
		return false
	}
	for _, m := range spec.Containers[idx].VolumeMounts {
		if m.Name == PreviewSinkJarVolumeName && m.MountPath == PreviewSinkJarMountDir && m.SubPath == "" {
			return true
		}
	}
	return false
}

func ensurePreviewSinkVolumeOnPodSpec(spec *corev1.PodSpec, cmName, workloadName string) bool {
	if spec == nil || strings.TrimSpace(cmName) == "" {
		return false
	}
	changed := false
	desiredVol := previewSinkVolume(cmName)
	volIdx := -1
	for i, v := range spec.Volumes {
		if v.Name == PreviewSinkJarVolumeName {
			volIdx = i
			break
		}
	}
	if volIdx < 0 {
		spec.Volumes = append(spec.Volumes, desiredVol)
		changed = true
	} else if spec.Volumes[volIdx].ConfigMap == nil || spec.Volumes[volIdx].ConfigMap.Name != cmName {
		spec.Volumes[volIdx] = desiredVol
		changed = true
	}

	idx := selectMainWorkloadContainerIndex(spec.Containers, workloadName)
	if idx < 0 || idx >= len(spec.Containers) {
		return changed
	}
	desiredMount := previewSinkVolumeMount()
	mountIdx := -1
	for i, m := range spec.Containers[idx].VolumeMounts {
		if m.Name == PreviewSinkJarVolumeName {
			mountIdx = i
			break
		}
	}
	if mountIdx < 0 {
		spec.Containers[idx].VolumeMounts = append(spec.Containers[idx].VolumeMounts, desiredMount)
		changed = true
	} else {
		cur := spec.Containers[idx].VolumeMounts[mountIdx]
		if cur.MountPath != desiredMount.MountPath || cur.SubPath != "" || !cur.ReadOnly {
			spec.Containers[idx].VolumeMounts[mountIdx] = desiredMount
			changed = true
		}
	}
	return changed
}

func ensurePreviewSinkJarConfigMap(
	ctx context.Context,
	clientset kubernetes.Interface,
	namespace string,
	cmName string,
	clusterCode string,
	clusterID uint,
	jarBytes []byte,
) (bool, error) {
	sha256Hex, err := validatePreviewSinkJarBytes(jarBytes)
	if err != nil {
		return false, err
	}
	changed := false
	labels := sessionLabels(clusterCode, clusterID, "stx-preview-sink")
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		existing, getErr := clientset.CoreV1().ConfigMaps(namespace).Get(ctx, cmName, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			cm := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:        cmName,
					Namespace:   namespace,
					Labels:      labels,
					Annotations: map[string]string{previewSinkSHAAnnotation: sha256Hex},
				},
				BinaryData: map[string][]byte{PreviewSinkJarFileKey: jarBytes},
			}
			if _, createErr := clientset.CoreV1().ConfigMaps(namespace).Create(ctx, cm, metav1.CreateOptions{}); createErr != nil {
				return fmt.Errorf("k8s: create preview sink configmap failed: %w", createErr)
			}
			changed = true
			return nil
		}
		if getErr != nil {
			return fmt.Errorf("k8s: get preview sink configmap failed: %w", getErr)
		}
		if !isOwnedByCluster(existing.Labels, clusterCode) {
			return errResourceConflict("configmap", cmName)
		}
		if existing.Annotations[previewSinkSHAAnnotation] == sha256Hex &&
			len(existing.BinaryData[PreviewSinkJarFileKey]) == len(jarBytes) {
			changed = false
			return nil
		}
		if existing.Annotations == nil {
			existing.Annotations = map[string]string{}
		}
		existing.Annotations[previewSinkSHAAnnotation] = sha256Hex
		if existing.BinaryData == nil {
			existing.BinaryData = map[string][]byte{}
		}
		existing.BinaryData[PreviewSinkJarFileKey] = jarBytes
		if existing.Labels == nil {
			existing.Labels = map[string]string{}
		}
		for k, v := range labels {
			existing.Labels[k] = v
		}
		if _, updateErr := clientset.CoreV1().ConfigMaps(namespace).Update(ctx, existing, metav1.UpdateOptions{}); updateErr != nil {
			return updateErr
		}
		changed = true
		return nil
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "k8s:") {
			return false, err
		}
		return false, fmt.Errorf("k8s: update preview sink configmap failed: %w", err)
	}
	return changed, nil
}

func sessionHybridWorkloadName(cfg *SessionConfig, names *SessionResourceNames) string {
	if cfg != nil && strings.TrimSpace(cfg.HybridWorkloadName) != "" {
		return strings.TrimSpace(cfg.HybridWorkloadName)
	}
	return names.MasterSTS + "-hybrid"
}

func sessionTargetStatefulSetNames(cfg *SessionConfig, names *SessionResourceNames) []string {
	if cfg != nil && cfg.IsHybrid() {
		return []string{sessionHybridWorkloadName(cfg, names)}
	}
	return []string{names.MasterSTS, names.WorkerSTS}
}

func sessionTargetStatefulSetNamesForRole(cfg *SessionConfig, names *SessionResourceNames, role string) []string {
	if cfg != nil && cfg.IsHybrid() {
		return []string{sessionHybridWorkloadName(cfg, names)}
	}
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "master":
		return []string{names.MasterSTS}
	case "worker":
		return []string{names.WorkerSTS}
	default:
		return []string{names.MasterSTS, names.WorkerSTS}
	}
}

func (s *SessionManager) ReconcileSessionPreviewSinkConfigMap(
	ctx context.Context,
	cfg *SessionConfig,
	clusterCode string,
	clusterID uint,
	jarBytes []byte,
) (bool, error) {
	if s == nil || s.manager == nil || cfg == nil {
		return false, nil
	}
	if cfg.ManagementSource != ManagementSourceSTXDeployed {
		return false, nil
	}
	code := strings.TrimSpace(clusterCode)
	ns := strings.TrimSpace(cfg.Namespace)
	if code == "" || ns == "" {
		return false, fmt.Errorf("k8s: cluster code and namespace are required for preview sink reconcile")
	}
	if _, err := validatePreviewSinkJarBytes(jarBytes); err != nil {
		return false, err
	}
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return false, err
	}
	names := ResourceNamesFor(code)
	cmName := PreviewSinkConfigMapName(code)
	foundOwned := 0
	allMounted := true
	for _, stsName := range sessionTargetStatefulSetNames(cfg, names) {
		existing, getErr := clientset.AppsV1().StatefulSets(ns).Get(ctx, stsName, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			continue
		}
		if getErr != nil {
			return false, fmt.Errorf("k8s: get statefulset %q failed: %w", stsName, getErr)
		}
		if !isOwnedByCluster(existing.Labels, code) {
			continue
		}
		foundOwned++
		if !podSpecHasPreviewSinkMount(&existing.Spec.Template.Spec, cmName, stsName) {
			allMounted = false
		}
	}
	if foundOwned == 0 || !allMounted {
		return false, nil
	}
	return ensurePreviewSinkJarConfigMap(ctx, clientset, ns, cmName, code, clusterID, jarBytes)
}

func (s *SessionManager) AttachSessionPreviewSink(
	ctx context.Context,
	cfg *SessionConfig,
	clusterCode string,
	clusterID uint,
	jarBytes []byte,
	role string,
) (bool, error) {
	if s == nil || s.manager == nil || cfg == nil {
		return false, nil
	}
	if cfg.ManagementSource != ManagementSourceSTXDeployed {
		return false, nil
	}
	code := strings.TrimSpace(clusterCode)
	ns := strings.TrimSpace(cfg.Namespace)
	if code == "" || ns == "" {
		return false, fmt.Errorf("k8s: cluster code and namespace are required for preview sink attach")
	}
	if _, err := validatePreviewSinkJarBytes(jarBytes); err != nil {
		return false, err
	}
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return false, err
	}
	names := ResourceNamesFor(code)
	cmName := PreviewSinkConfigMapName(code)
	cmChanged, err := ensurePreviewSinkJarConfigMap(ctx, clientset, ns, cmName, code, clusterID, jarBytes)
	if err != nil {
		return false, err
	}

	stsChanged := false
	for _, stsName := range sessionTargetStatefulSetNamesForRole(cfg, names, role) {
		targetName := stsName
		updatedThisSTS := false
		stsErr := retry.RetryOnConflict(retry.DefaultRetry, func() error {
			existing, getErr := clientset.AppsV1().StatefulSets(ns).Get(ctx, targetName, metav1.GetOptions{})
			if apierrors.IsNotFound(getErr) {
				updatedThisSTS = false
				return nil
			}
			if getErr != nil {
				return fmt.Errorf("k8s: get statefulset %q failed: %w", targetName, getErr)
			}
			if !isOwnedByCluster(existing.Labels, code) {
				return errResourceConflict("statefulset", targetName)
			}
			if podSpecHasPreviewSinkMount(&existing.Spec.Template.Spec, cmName, targetName) {
				updatedThisSTS = false
				return nil
			}
			if !ensurePreviewSinkVolumeOnPodSpec(&existing.Spec.Template.Spec, cmName, targetName) {
				updatedThisSTS = false
				return nil
			}
			if _, updateErr := clientset.AppsV1().StatefulSets(ns).Update(ctx, existing, metav1.UpdateOptions{}); updateErr != nil {
				return updateErr
			}
			updatedThisSTS = true
			return nil
		})
		if stsErr != nil {
			if strings.HasPrefix(stsErr.Error(), "k8s:") {
				return cmChanged || stsChanged, stsErr
			}
			return cmChanged || stsChanged, fmt.Errorf("k8s: update statefulset %q failed: %w", targetName, stsErr)
		}
		if updatedThisSTS {
			stsChanged = true
		}
	}
	return cmChanged || stsChanged, nil
}

func (s *SessionManager) CheckSessionPreviewSinkMount(
	ctx context.Context,
	cfg *SessionConfig,
	clusterCode string,
) (SessionPreviewSinkMountState, error) {
	if s == nil || s.manager == nil || cfg == nil {
		return PreviewSinkMountAbsent, nil
	}
	code := strings.TrimSpace(clusterCode)
	ns := strings.TrimSpace(cfg.Namespace)
	if code == "" || ns == "" {
		return PreviewSinkMountAbsent, nil
	}
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return PreviewSinkMountAbsent, err
	}
	cmName := PreviewSinkConfigMapName(code)
	cm, err := clientset.CoreV1().ConfigMaps(ns).Get(ctx, cmName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return PreviewSinkMountAbsent, nil
	}
	if err != nil {
		return PreviewSinkMountAbsent, fmt.Errorf("k8s: get preview sink configmap failed: %w", err)
	}
	if len(cm.BinaryData[PreviewSinkJarFileKey]) == 0 {
		return PreviewSinkMountAbsent, nil
	}

	selector := fmt.Sprintf("%s=%s,%s=true", LabelClusterCodeKey, code, LabelEngineMemberKey)
	pods, err := clientset.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return PreviewSinkMountAbsent, fmt.Errorf("k8s: list engine pods failed: %w", err)
	}

	names := ResourceNamesFor(code)
	runningCount := 0
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.DeletionTimestamp != nil || pod.Status.Phase != corev1.PodRunning {
			continue
		}
		runningCount++
		workloadName := ""
		switch pod.Labels[LabelComponentKey] {
		case "hybrid":
			workloadName = sessionHybridWorkloadName(cfg, names)
		case "master":
			workloadName = names.MasterSTS
		case "worker":
			workloadName = names.WorkerSTS
		}
		if !podSpecHasPreviewSinkMount(&pod.Spec, cmName, workloadName) {
			return PreviewSinkMountRollingOut, nil
		}
	}
	if runningCount == 0 {
		return PreviewSinkMountRollingOut, nil
	}
	return PreviewSinkMountReady, nil
}

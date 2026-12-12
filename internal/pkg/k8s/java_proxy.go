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
	"io"
	"math"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

const (
	proxyJarMountPath  = "/opt/stx-proxy/stx-java-proxy.jar"
	proxyJarFileKey    = "stx-java-proxy.jar"
	proxyJarCMNameTmpl = "stx-java-proxy-jar-%s"
	proxySHAAnnotation = "stx.seatunnel.apache.org/jar-sha256"
	proxyHealthPath    = "/healthz"
	proxyMainClass     = "io.github.leonyoah.stx.proxy.StxJavaProxyApplication"
	proxyStartupCP     = "/opt/seatunnel/lib/*:/opt/seatunnel/starter/seatunnel-starter.jar:/opt/stx-proxy/stx-java-proxy.jar"
	seaTunnelHomeInPod = "/opt/seatunnel"
)

type ProxyJarLoader func(epoch string) ([]byte, error)

type JavaProxyManager struct {
	manager   *ClientManager
	jarLoader ProxyJarLoader
}

func NewJavaProxyManager(manager *ClientManager, jarLoader ProxyJarLoader) *JavaProxyManager {
	return &JavaProxyManager{manager: manager, jarLoader: jarLoader}
}

func ProxyResourceNames(clusterCode string) (deployment, service, jarConfigMap string) {
	return "stx-java-proxy-" + clusterCode, "stx-java-proxy-" + clusterCode, fmt.Sprintf(proxyJarCMNameTmpl, clusterCode)
}

func (p *JavaProxyManager) EnsureProxy(ctx context.Context, cfg *SessionConfig, clusterCode string, clusterID uint, epoch string) (sha256Hex string, err error) {
	if cfg == nil {
		return "", fmt.Errorf("k8s: session config is nil")
	}
	return p.EnsureProxyWithSpec(ctx, cfg.CompanionProxySpec(), clusterCode, clusterID, epoch)
}

func (p *JavaProxyManager) loadAndHashProxyJar(epoch string) ([]byte, string, error) {
	if p.jarLoader == nil {
		return nil, "", fmt.Errorf("k8s: proxy jar loader is not configured")
	}
	jarBytes, err := p.jarLoader(epoch)
	if err != nil {
		return nil, "", fmt.Errorf("k8s: load proxy jar failed: %w", err)
	}
	if len(jarBytes) == 0 || len(jarBytes) > 900*1024 {
		return nil, "", fmt.Errorf("k8s: proxy jar size %d bytes exceeds the ConfigMap binaryData budget", len(jarBytes))
	}
	sum := sha256.Sum256(jarBytes)
	return jarBytes, hex.EncodeToString(sum[:]), nil
}

func proxyNamesForSpec(spec *CompanionProxySpec, clusterCode string) (deploymentName, serviceName, jarCMName string) {
	deploymentName, serviceName, jarCMName = ProxyResourceNames(clusterCode)
	if spec != nil {
		if spec.JavaProxy.DeploymentName != "" {
			deploymentName = spec.JavaProxy.DeploymentName
		}
		if spec.JavaProxy.ServiceName != "" {
			serviceName = spec.JavaProxy.ServiceName
		}
	}
	return deploymentName, serviceName, jarCMName
}

func (p *JavaProxyManager) EnsureProxyWithSpec(ctx context.Context, spec *CompanionProxySpec, clusterCode string, clusterID uint, epoch string) (sha256Hex string, err error) {
	if spec == nil {
		return "", fmt.Errorf("k8s: companion proxy spec is nil")
	}
	if p.manager == nil {
		return "", fmt.Errorf("k8s: client manager is not configured")
	}
	spec = spec.Clone()
	spec.ApplyDefaults()
	jarBytes, sha256Hex, err := p.loadAndHashProxyJar(epoch)
	if err != nil {
		return "", err
	}
	clientset, err := p.manager.Clientset(ctx, spec.HostID)
	if err != nil {
		return "", err
	}
	if err := p.ensureProxyResourcesForSpec(ctx, clientset, spec, clusterCode, clusterID, jarBytes, sha256Hex, false); err != nil {
		return "", err
	}
	return sha256Hex, nil
}

func (p *JavaProxyManager) ReconcileProxyJarWithSpec(ctx context.Context, spec *CompanionProxySpec, clusterCode string, clusterID uint, epoch string) (bool, error) {
	if spec == nil {
		return false, fmt.Errorf("k8s: companion proxy spec is nil")
	}
	if p.manager == nil {
		return false, fmt.Errorf("k8s: client manager is not configured")
	}
	spec = spec.Clone()
	spec.ApplyDefaults()
	jarBytes, sha256Hex, err := p.loadAndHashProxyJar(epoch)
	if err != nil {
		return false, err
	}
	clientset, err := p.manager.Clientset(ctx, spec.HostID)
	if err != nil {
		return false, err
	}
	ns := spec.Namespace
	deploymentName, _, jarCMName := proxyNamesForSpec(spec, clusterCode)

	dep, depErr := clientset.AppsV1().Deployments(ns).Get(ctx, deploymentName, metav1.GetOptions{})
	if depErr != nil && !apierrors.IsNotFound(depErr) {
		return false, fmt.Errorf("k8s: get proxy deployment failed: %w", depErr)
	}
	cm, cmErr := clientset.CoreV1().ConfigMaps(ns).Get(ctx, jarCMName, metav1.GetOptions{})
	if cmErr != nil && !apierrors.IsNotFound(cmErr) {
		return false, fmt.Errorf("k8s: get proxy jar configmap failed: %w", cmErr)
	}
	if depErr == nil && cmErr == nil &&
		cm.Annotations[proxySHAAnnotation] == sha256Hex &&
		dep.Spec.Template.ObjectMeta.Annotations[proxySHAAnnotation] == sha256Hex {
		return false, nil
	}

	if err := p.ensureProxyResourcesForSpec(ctx, clientset, spec, clusterCode, clusterID, jarBytes, sha256Hex, true); err != nil {
		return false, err
	}
	return true, nil
}

func (p *JavaProxyManager) ensureProxyResourcesForSpec(ctx context.Context, clientset kubernetes.Interface, spec *CompanionProxySpec, clusterCode string, clusterID uint, jarBytes []byte, sha256Hex string, preserveZeroReplicas bool) error {
	ns := spec.Namespace
	deploymentName, serviceName, jarCMName := proxyNamesForSpec(spec, clusterCode)
	labels := sessionLabels(clusterCode, clusterID, "stx-java-proxy")

	if err := p.ensureJarConfigMap(ctx, clientset, ns, jarCMName, jarBytes, sha256Hex, labels); err != nil {
		return err
	}

	standaloneProxy := spec.Standalone || len(spec.CloneWorkloads) == 0
	var template *corev1.PodSpec
	var err error
	if standaloneProxy {
		if strings.TrimSpace(spec.Image) == "" {
			return fmt.Errorf("k8s: image is required for standalone companion proxy")
		}
		template = buildStandaloneProxyPodTemplateForSpec(spec)
	} else {
		template, err = p.resolveTargetPodTemplateForSpec(ctx, clientset, spec)
		if err != nil {
			return err
		}
	}
	if err := p.ensureProxyDeploymentForSpec(ctx, clientset, spec, deploymentName, jarCMName, template, labels, standaloneProxy, sha256Hex, preserveZeroReplicas); err != nil {
		return err
	}
	if err := p.ensureProxyServiceForSpec(ctx, clientset, spec, serviceName, labels); err != nil {
		return err
	}
	return nil
}

func (p *JavaProxyManager) ensureJarConfigMap(ctx context.Context, clientset kubernetes.Interface, ns, name string, jarBytes []byte, sha256Hex string, labels map[string]string) error {
	annotations := map[string]string{proxySHAAnnotation: sha256Hex}
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		existing, getErr := clientset.CoreV1().ConfigMaps(ns).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			cm := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: labels, Annotations: annotations},
				BinaryData: map[string][]byte{proxyJarFileKey: jarBytes},
			}
			if _, createErr := clientset.CoreV1().ConfigMaps(ns).Create(ctx, cm, metav1.CreateOptions{}); createErr != nil {
				return fmt.Errorf("k8s: create proxy jar configmap failed: %w", createErr)
			}
			return nil
		}
		if getErr != nil {
			return fmt.Errorf("k8s: get proxy jar configmap failed: %w", getErr)
		}
		if existing.Annotations[proxySHAAnnotation] == sha256Hex && len(existing.BinaryData[proxyJarFileKey]) == len(jarBytes) {
			return nil
		}
		if !isOwnedByCluster(existing.Labels, labels[LabelClusterCodeKey]) {
			return errResourceConflict("configmap", name)
		}
		if existing.BinaryData == nil {
			existing.BinaryData = map[string][]byte{}
		}
		existing.BinaryData[proxyJarFileKey] = jarBytes
		if existing.Annotations == nil {
			existing.Annotations = map[string]string{}
		}
		existing.Annotations[proxySHAAnnotation] = sha256Hex
		if existing.Labels == nil {
			existing.Labels = map[string]string{}
		}
		for k, v := range labels {
			existing.Labels[k] = v
		}
		_, updateErr := clientset.CoreV1().ConfigMaps(ns).Update(ctx, existing, metav1.UpdateOptions{})
		return updateErr
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "k8s:") {
			return err
		}
		return fmt.Errorf("k8s: update proxy jar configmap failed: %w", err)
	}
	return nil
}

func (p *JavaProxyManager) resolveTargetPodTemplate(ctx context.Context, clientset kubernetes.Interface, cfg *SessionConfig) (*corev1.PodSpec, error) {
	return p.resolveTargetPodTemplateForSpec(ctx, clientset, cfg.CompanionProxySpec())
}

func (p *JavaProxyManager) resolveTargetPodTemplateForSpec(ctx context.Context, clientset kubernetes.Interface, spec *CompanionProxySpec) (*corev1.PodSpec, error) {
	for _, target := range spec.CloneWorkloads {
		if strings.TrimSpace(target.Name) == "" {
			continue
		}
		switch target.Kind {
		case "StatefulSet", "":
			sts, err := clientset.AppsV1().StatefulSets(spec.Namespace).Get(ctx, target.Name, metav1.GetOptions{})
			if err == nil {
				return sts.Spec.Template.Spec.DeepCopy(), nil
			}
			if !apierrors.IsNotFound(err) {
				return nil, fmt.Errorf("k8s: get statefulset %q failed: %w", target.Name, err)
			}
		case "Deployment":
			dep, err := clientset.AppsV1().Deployments(spec.Namespace).Get(ctx, target.Name, metav1.GetOptions{})
			if err == nil {
				return dep.Spec.Template.Spec.DeepCopy(), nil
			}
			if !apierrors.IsNotFound(err) {
				return nil, fmt.Errorf("k8s: get deployment %q failed: %w", target.Name, err)
			}
		}
	}
	return nil, fmt.Errorf("k8s: no target workload found for proxy cloning in namespace %q", spec.Namespace)
}

func buildStandaloneProxyPodTemplateForSpec(spec *CompanionProxySpec) *corev1.PodSpec {
	pullSecrets := make([]corev1.LocalObjectReference, 0, len(spec.ImagePullSecrets))
	for _, secret := range spec.ImagePullSecrets {
		if trimmed := strings.TrimSpace(secret); trimmed != "" {
			pullSecrets = append(pullSecrets, corev1.LocalObjectReference{Name: trimmed})
		}
	}
	return &corev1.PodSpec{
		ImagePullSecrets: pullSecrets,
		Containers: []corev1.Container{
			{
				Name:            "stx-java-proxy",
				Image:           strings.TrimSpace(spec.Image),
				ImagePullPolicy: corev1.PullPolicy(spec.ImagePullPolicy),
			},
		},
	}
}

var proxyCloneMountPrefixes = []string{
	"/opt/seatunnel/connectors",
	"/opt/seatunnel/plugins",
	"/opt/seatunnel/lib",
	"/opt/seatunnel/config",
	"/opt/seatunnel/starter",
	"/tmp/seatunnel",
}

func isProxyCloneablePath(mountPath string) bool {
	for _, prefix := range proxyCloneMountPrefixes {
		if mountPath == prefix || strings.HasPrefix(mountPath, prefix+"/") {
			return true
		}
	}
	return false
}

func cloneProxyVolumes(ctx context.Context, clientset kubernetes.Interface, ns string, template *corev1.PodSpec) (volumes []corev1.Volume, mounts []corev1.VolumeMount, initContainers []corev1.Container) {
	if template == nil || len(template.Containers) == 0 {
		return nil, nil, nil
	}
	primary := template.Containers[0]

	neededVolumes := map[string]bool{}
	for _, mount := range primary.VolumeMounts {
		if isProxyCloneablePath(mount.MountPath) {
			mounts = append(mounts, mount)
			neededVolumes[mount.Name] = true
		}
	}

	for _, vol := range template.Volumes {
		if !neededVolumes[vol.Name] {
			continue
		}
		switch {
		case vol.ConfigMap != nil || vol.Secret != nil || vol.EmptyDir != nil:
			volumes = append(volumes, vol)
		case vol.PersistentVolumeClaim != nil:
			if pvcSharable(ctx, clientset, ns, vol.PersistentVolumeClaim.ClaimName) {
				volumes = append(volumes, vol)
			}
		}
	}

	clonedVolumeNames := map[string]bool{}
	for _, vol := range volumes {
		clonedVolumeNames[vol.Name] = true
	}

	keptMounts := mounts[:0]
	for _, mount := range mounts {
		if clonedVolumeNames[mount.Name] {
			keptMounts = append(keptMounts, mount)
		}
	}
	mounts = keptMounts

	for _, init := range template.InitContainers {
		used := false
		for _, mount := range init.VolumeMounts {
			if clonedVolumeNames[mount.Name] {
				used = true
				break
			}
		}
		if used {
			initContainers = append(initContainers, init)
		}
	}
	return volumes, mounts, initContainers
}

func pvcSharable(ctx context.Context, clientset kubernetes.Interface, ns, claimName string) bool {
	pvc, err := clientset.CoreV1().PersistentVolumeClaims(ns).Get(ctx, claimName, metav1.GetOptions{})
	if err != nil {
		return false
	}
	for _, mode := range pvc.Spec.AccessModes {
		if mode == corev1.ReadWriteMany || mode == corev1.ReadOnlyMany {
			return true
		}
	}
	return false
}

func splitJVMOpts(opts string) []string {
	parts := []string{}
	for _, piece := range strings.Fields(opts) {
		parts = append(parts, piece)
	}
	return parts
}

func JVMHeapMaxMi(jvmOpts string) int {
	return parseJVMMemoryFlagMi(jvmOpts, "-xmx")
}

func parseJVMMemoryFlagMi(jvmOpts, flag string) int {
	value := 0
	lower := strings.ToLower(flag)
	for _, piece := range strings.Fields(jvmOpts) {
		p := strings.ToLower(strings.TrimSpace(piece))
		if !strings.HasPrefix(p, lower) {
			continue
		}
		raw := p[len(lower):]
		if raw == "" {
			continue
		}
		unit := float64(1)
		last := raw[len(raw)-1]
		num := raw
		switch last {
		case 'k':
			unit = 1.0 / 1024
			num = raw[:len(raw)-1]
		case 'm':
			num = raw[:len(raw)-1]
		case 'g':
			unit = 1024
			num = raw[:len(raw)-1]
		}
		n, err := strconv.ParseFloat(num, 64)
		if err != nil || n <= 0 {
			continue
		}
		value = int(math.Ceil(n * unit))
	}
	return value
}

func hasJVMFlag(jvmOpts, substr string) bool {
	lower := strings.ToLower(substr)
	for _, piece := range strings.Fields(jvmOpts) {
		if strings.Contains(strings.ToLower(piece), lower) {
			return true
		}
	}
	return false
}

func alignUpMi(v, align int) int {
	if v%align == 0 {
		return v
	}
	return (v/align + 1) * align
}

func formatMemoryMi(mi int) string {
	if mi%1024 == 0 {
		return fmt.Sprintf("%dGi", mi/1024)
	}
	return fmt.Sprintf("%dMi", mi)
}

func deriveProxyContainerResources(jvmOpts string) corev1.ResourceRequirements {
	xmxMi := parseJVMMemoryFlagMi(jvmOpts, "-xmx")
	if xmxMi <= 0 {
		xmxMi = 512
	}
	xmsMi := parseJVMMemoryFlagMi(jvmOpts, "-xms")
	if xmsMi <= 0 {
		xmsMi = 64
	}
	if xmsMi > xmxMi {
		xmsMi = xmxMi
	}
	overheadMi := int(math.Ceil(float64(xmxMi) * 0.25))
	if overheadMi < 512 {
		overheadMi = 512
	}
	limitMi := alignUpMi(xmxMi+overheadMi, 128)
	reqMi := xmsMi + 192
	if reqMi < 256 {
		reqMi = 256
	}
	reqMi = alignUpMi(reqMi, 64)
	if reqMi > limitMi {
		reqMi = limitMi
	}
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceMemory: resource.MustParse(formatMemoryMi(reqMi)),
			corev1.ResourceCPU:    resource.MustParse("100m"),
		},
		Limits: corev1.ResourceList{
			corev1.ResourceMemory: resource.MustParse(formatMemoryMi(limitMi)),
			corev1.ResourceCPU:    resource.MustParse("1"),
		},
	}
}

func (p *JavaProxyManager) ensureProxyDeploymentForSpec(ctx context.Context, clientset kubernetes.Interface, spec *CompanionProxySpec, deploymentName, jarCMName string, template *corev1.PodSpec, labels map[string]string, standalone bool, sha256Hex string, preserveZeroReplicas bool) error {
	volumes, mounts, initContainers := cloneProxyVolumes(ctx, clientset, spec.Namespace, template)

	volumes = append(volumes, corev1.Volume{
		Name: "stx-java-proxy-jar",
		VolumeSource: corev1.VolumeSource{
			ConfigMap: &corev1.ConfigMapVolumeSource{
				LocalObjectReference: corev1.LocalObjectReference{Name: jarCMName},
				DefaultMode:          int32ptr(0644),
			},
		},
	})
	mounts = append(mounts, corev1.VolumeMount{
		Name:      "stx-java-proxy-jar",
		MountPath: proxyJarMountPath,
		SubPath:   proxyJarFileKey,
		ReadOnly:  true,
	})

	image := spec.Image
	pullSecrets := []corev1.LocalObjectReference{}
	var env []corev1.EnvVar
	var envFrom []corev1.EnvFromSource
	var nodeSelector map[string]string
	var tolerations []corev1.Toleration
	serviceAccount := spec.ServiceAccount
	disableAutomount := false
	automountSA := &disableAutomount
	if standalone {
		serviceAccount = ""
	}
	if template != nil {
		if len(template.Containers) > 0 && template.Containers[0].Image != "" {
			image = template.Containers[0].Image
		}
	}

	if strings.TrimSpace(image) == "" {
		return fmt.Errorf("k8s: cannot resolve proxy image from config or target workload template")
	}
	if template != nil {
		pullSecrets = template.ImagePullSecrets
		if len(template.Containers) > 0 {
			env = template.Containers[0].Env
			envFrom = template.Containers[0].EnvFrom
		}
		if !standalone && template.ServiceAccountName != "" {
			serviceAccount = template.ServiceAccountName
		}
		if len(template.NodeSelector) > 0 {
			nodeSelector = cloneStringMap(template.NodeSelector)
		}
		if len(template.Tolerations) > 0 {
			tolerations = append([]corev1.Toleration(nil), template.Tolerations...)
		}
	}
	if len(nodeSelector) == 0 && len(spec.NodeSelector) > 0 {
		nodeSelector = cloneStringMap(NormalizeNodeSelector(spec.NodeSelector))
	}
	if len(tolerations) == 0 && len(spec.Tolerations) > 0 {
		tolerations = ToCoreTolerations(spec.Tolerations)
	}

	javaArgs := splitJVMOpts(spec.JavaProxy.JVMOpts)

	if parseJVMMemoryFlagMi(spec.JavaProxy.JVMOpts, "-xmx") <= 0 && !hasJVMFlag(spec.JavaProxy.JVMOpts, "maxrampercentage") {
		javaArgs = append(javaArgs, "-XX:MaxRAMPercentage=70.0")
	}
	javaArgs = append(javaArgs,
		fmt.Sprintf("-Dstx.java.proxy.port=%d", spec.JavaProxy.Port),
		"-DSEATUNNEL_HOME="+seaTunnelHomeInPod,
		"-Dstx.java.proxy.seatunnel.home="+seaTunnelHomeInPod,
		"-cp", proxyStartupCP,
		proxyMainClass,
	)

	container := corev1.Container{
		Name:            "stx-java-proxy",
		Image:           image,
		ImagePullPolicy: corev1.PullPolicy(spec.ImagePullPolicy),
		Command:         append([]string{"java"}, javaArgs...),
		Ports:           []corev1.ContainerPort{{Name: "http", ContainerPort: int32(spec.JavaProxy.Port)}},
		VolumeMounts:    mounts,
		Env:             env,
		EnvFrom:         envFrom,
		Resources:       deriveProxyContainerResources(spec.JavaProxy.JVMOpts),
		ReadinessProbe: &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{
					Path: proxyHealthPath,
					Port: intstr.FromInt32(int32(spec.JavaProxy.Port)),
				},
			},
			InitialDelaySeconds: 10,
			PeriodSeconds:       10,
			TimeoutSeconds:      5,
			FailureThreshold:    6,
		},
	}

	selectorLabels := map[string]string{
		LabelClusterCodeKey: labels[LabelClusterCodeKey],
		LabelComponentKey:   "stx-java-proxy",
	}
	replicas := int32(1)
	templateAnnotations := map[string]string{}
	if sha256Hex != "" {
		templateAnnotations[proxySHAAnnotation] = sha256Hex
	}
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      deploymentName,
			Namespace: spec.Namespace,
			Labels:    labels,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: selectorLabels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels:      labels,
					Annotations: templateAnnotations,
				},
				Spec: corev1.PodSpec{
					ServiceAccountName:           serviceAccount,
					AutomountServiceAccountToken: automountSA,
					ImagePullSecrets:             pullSecrets,
					NodeSelector:                 nodeSelector,
					Tolerations:                  tolerations,
					InitContainers:               initContainers,
					Containers:                   []corev1.Container{container},
					Volumes:                      volumes,
				},
			},
		},
	}

	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		existing, getErr := clientset.AppsV1().Deployments(spec.Namespace).Get(ctx, deploymentName, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			if _, createErr := clientset.AppsV1().Deployments(spec.Namespace).Create(ctx, deployment, metav1.CreateOptions{}); createErr != nil {
				return fmt.Errorf("k8s: create proxy deployment failed: %w", createErr)
			}
			return nil
		}
		if getErr != nil {
			return fmt.Errorf("k8s: get proxy deployment failed: %w", getErr)
		}
		if !isOwnedByCluster(existing.Labels, labels[LabelClusterCodeKey]) {
			return errResourceConflict("deployment", deploymentName)
		}
		templateCopy := deployment.Spec.Template.DeepCopy()
		mergedAnnotations := make(map[string]string, len(existing.Spec.Template.ObjectMeta.Annotations)+1)
		for k, v := range existing.Spec.Template.ObjectMeta.Annotations {
			mergedAnnotations[k] = v
		}
		if sha256Hex != "" {
			mergedAnnotations[proxySHAAnnotation] = sha256Hex
		}
		templateCopy.ObjectMeta.Annotations = mergedAnnotations
		existing.Spec.Template = *templateCopy
		if preserveZeroReplicas && existing.Spec.Replicas != nil && *existing.Spec.Replicas == 0 {
			zero := int32(0)
			existing.Spec.Replicas = &zero
		} else {
			desired := *deployment.Spec.Replicas
			existing.Spec.Replicas = &desired
		}
		if existing.Labels == nil {
			existing.Labels = map[string]string{}
		}
		for k, v := range labels {
			existing.Labels[k] = v
		}
		_, updateErr := clientset.AppsV1().Deployments(spec.Namespace).Update(ctx, existing, metav1.UpdateOptions{})
		return updateErr
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "k8s:") {
			return err
		}
		return fmt.Errorf("k8s: update proxy deployment failed: %w", err)
	}
	return nil
}

func (p *JavaProxyManager) ensureProxyService(ctx context.Context, clientset kubernetes.Interface, cfg *SessionConfig, serviceName string, labels map[string]string) error {
	return p.ensureProxyServiceForSpec(ctx, clientset, cfg.CompanionProxySpec(), serviceName, labels)
}

func (p *JavaProxyManager) ensureProxyServiceForSpec(ctx context.Context, clientset kubernetes.Interface, spec *CompanionProxySpec, serviceName string, labels map[string]string) error {
	portSpec := corev1.ServicePort{
		Name:       "http",
		Port:       int32(spec.JavaProxy.Port),
		TargetPort: intstr.FromInt32(int32(spec.JavaProxy.Port)),
	}
	svcType := corev1.ServiceTypeClusterIP
	if spec.AccessMode == AccessModeExternal {
		svcType = corev1.ServiceTypeNodePort
		if spec.JavaProxy.NodePort >= 30000 && spec.JavaProxy.NodePort <= 32767 {
			portSpec.NodePort = int32(spec.JavaProxy.NodePort)
		} else if spec.JavaProxy.NodePort == 0 && spec.JavaProxy.Port >= 30000 && spec.JavaProxy.Port <= 32767 {
			portSpec.NodePort = int32(spec.JavaProxy.Port)
		}
	}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: serviceName, Namespace: spec.Namespace, Labels: labels},
		Spec: corev1.ServiceSpec{
			Type: svcType,
			Selector: map[string]string{
				LabelClusterCodeKey: labels[LabelClusterCodeKey],
				LabelComponentKey:   "stx-java-proxy",
			},
			Ports: []corev1.ServicePort{portSpec},
		},
	}
	return upsertService(ctx, clientset, spec.Namespace, svc)
}

func ResolveJavaProxyBaseURL(ctx context.Context, mgr *ClientManager, cfg *SessionConfig, clusterCode string) (string, error) {
	if cfg == nil {
		return "", fmt.Errorf("k8s: session config is nil")
	}
	return ResolveCompanionProxyBaseURL(ctx, mgr, cfg.CompanionProxySpec(), clusterCode)
}

func ResolveCompanionProxyBaseURL(ctx context.Context, mgr *ClientManager, spec *CompanionProxySpec, clusterCode string) (string, error) {
	if spec == nil {
		return "", fmt.Errorf("k8s: companion proxy spec is nil")
	}
	mode := spec.JavaProxy.Mode
	if mode == "" {
		mode = JavaProxyModeManaged
	}
	switch mode {
	case JavaProxyModeDisabled:
		return "", fmt.Errorf("k8s: stx-java-proxy is disabled")
	case JavaProxyModeExternal:
		ext := strings.TrimRight(strings.TrimSpace(spec.JavaProxy.ExternalURL), "/")
		if ext == "" {
			return "", fmt.Errorf("k8s: java_proxy.external_url is empty")
		}
		return ext, nil
	}
	_, serviceName, _ := ProxyResourceNames(clusterCode)
	if strings.TrimSpace(spec.JavaProxy.ServiceName) != "" {
		serviceName = strings.TrimSpace(spec.JavaProxy.ServiceName)
	}
	port := spec.JavaProxy.Port
	if port <= 0 {
		port = 18080
	}
	ns := strings.TrimSpace(spec.Namespace)
	if ns == "" {
		ns = "default"
	}

	if spec.AccessMode == AccessModeExternal {
		if override := strings.TrimRight(strings.TrimSpace(spec.JavaProxy.ExternalURL), "/"); override != "" {
			return override, nil
		}
		if mgr == nil {
			return "", fmt.Errorf("k8s: client manager is required to resolve external NodePort proxy")
		}
		nodePort := spec.JavaProxy.NodePort
		clientset, err := mgr.Clientset(ctx, spec.HostID)
		if err != nil {
			return "", err
		}
		if svc, getErr := clientset.CoreV1().Services(ns).Get(ctx, serviceName, metav1.GetOptions{}); getErr == nil && svc != nil {
			for _, p := range svc.Spec.Ports {
				if p.NodePort > 0 {
					nodePort = int(p.NodePort)
					break
				}
			}
		} else if nodePort <= 0 {
			return "", fmt.Errorf("k8s: get java proxy service %q failed: %w", serviceName, getErr)
		}
		if nodePort <= 0 {
			return "", fmt.Errorf("k8s: java proxy service %q has no allocated nodePort; set java_proxy_external_url or ensure NodePort is enabled", serviceName)
		}
		host := ""
		if extBase := strings.TrimSpace(spec.ExternalBaseURL); extBase != "" {
			if parsed, parseErr := url.Parse(extBase); parseErr == nil && strings.TrimSpace(parsed.Hostname()) != "" {
				host = parsed.Hostname()
			}
		}
		if host == "" {
			apiHost, hostErr := mgr.APIHost(ctx, spec.HostID)
			if hostErr != nil {
				return "", hostErr
			}
			host = apiHost
		}
		return "http://" + net.JoinHostPort(host, strconv.Itoa(nodePort)), nil
	}

	return fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", serviceName, ns, port), nil
}

func (p *JavaProxyManager) DeleteProxy(ctx context.Context, cfg *SessionConfig, clusterCode string) error {
	if cfg == nil {
		return fmt.Errorf("k8s: session config is nil")
	}
	return p.DeleteProxyWithSpec(ctx, cfg.CompanionProxySpec(), clusterCode)
}

func (p *JavaProxyManager) DeleteProxyWithSpec(ctx context.Context, spec *CompanionProxySpec, clusterCode string) error {
	if spec == nil {
		return fmt.Errorf("k8s: companion proxy spec is nil")
	}
	clientset, err := p.manager.Clientset(ctx, spec.HostID)
	if err != nil {
		return err
	}
	ns := spec.Namespace
	deploymentName, serviceName, jarCMName := ProxyResourceNames(clusterCode)
	if spec.JavaProxy.DeploymentName != "" {
		deploymentName = spec.JavaProxy.DeploymentName
	}
	if spec.JavaProxy.ServiceName != "" {
		serviceName = spec.JavaProxy.ServiceName
	}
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
	deleteOne("deployment/"+deploymentName, func() error {
		obj, err := clientset.AppsV1().Deployments(ns).Get(ctx, deploymentName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.AppsV1().Deployments(ns).Delete(ctx, deploymentName, metav1.DeleteOptions{PropagationPolicy: &policy})
	}, func() {
		_, _ = clientset.AppsV1().Deployments(ns).Patch(ctx, deploymentName, types.MergePatchType, scaleZeroPayload, metav1.PatchOptions{})
	})
	deleteOne("service/"+serviceName, func() error {
		obj, err := clientset.CoreV1().Services(ns).Get(ctx, serviceName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.CoreV1().Services(ns).Delete(ctx, serviceName, metav1.DeleteOptions{})
	}, nil)
	deleteOne("configmap/"+jarCMName, func() error {
		obj, err := clientset.CoreV1().ConfigMaps(ns).Get(ctx, jarCMName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !isOwnedByCluster(obj.Labels, clusterCode) {
			return nil
		}
		return clientset.CoreV1().ConfigMaps(ns).Delete(ctx, jarCMName, metav1.DeleteOptions{})
	}, nil)
	if len(forbidden) > 0 {
		msg := fmt.Sprintf("k8s: proxy delete forbidden (%s); scaled deployment to 0 where permitted — run manually: %s",
			strings.Join(forbidden, ", "), ManualCleanupCommand(ns, clusterCode))
		if len(errs) > 0 {
			return fmt.Errorf("%s; additional errors: %s", msg, strings.Join(errs, "; "))
		}
		return fmt.Errorf("%s", msg)
	}
	if len(errs) > 0 {
		return fmt.Errorf("k8s: delete proxy partially failed: %s", strings.Join(errs, "; "))
	}
	return nil
}

type ProxyStatus struct {
	DeploymentName string   `json:"deployment_name"`
	ServiceName    string   `json:"service_name"`
	Exists         bool     `json:"exists"`
	Ready          bool     `json:"ready"`
	ReadyReplicas  int32    `json:"ready_replicas"`
	PodEvents      []string `json:"pod_events"`
}

func (p *JavaProxyManager) GetProxyStatus(ctx context.Context, cfg *SessionConfig, clusterCode string) (*ProxyStatus, error) {
	if cfg == nil {
		return nil, fmt.Errorf("k8s: session config is nil")
	}
	return p.GetProxyStatusWithSpec(ctx, cfg.CompanionProxySpec(), clusterCode)
}

func (p *JavaProxyManager) GetProxyStatusWithSpec(ctx context.Context, spec *CompanionProxySpec, clusterCode string) (*ProxyStatus, error) {
	if spec == nil {
		return nil, fmt.Errorf("k8s: companion proxy spec is nil")
	}
	clientset, err := p.manager.Clientset(ctx, spec.HostID)
	if err != nil {
		return nil, err
	}
	ns := spec.Namespace
	deploymentName, serviceName, _ := ProxyResourceNames(clusterCode)
	if spec.JavaProxy.DeploymentName != "" {
		deploymentName = spec.JavaProxy.DeploymentName
	}
	if spec.JavaProxy.ServiceName != "" {
		serviceName = spec.JavaProxy.ServiceName
	}
	status := &ProxyStatus{DeploymentName: deploymentName, ServiceName: serviceName, PodEvents: []string{}}
	dep, err := clientset.AppsV1().Deployments(ns).Get(ctx, deploymentName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return status, nil
	}
	if err != nil {
		return nil, fmt.Errorf("k8s: get proxy deployment failed: %w", err)
	}
	status.Exists = true
	status.ReadyReplicas = dep.Status.ReadyReplicas
	status.Ready = dep.Status.ReadyReplicas >= 1

	selector := labels.SelectorFromSet(dep.Spec.Selector.MatchLabels).String()
	pods, err := clientset.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err == nil {
		for i := range pods.Items {
			pod := &pods.Items[i]
			for _, cond := range pod.Status.Conditions {
				if cond.Type == corev1.PodReady && cond.Status != corev1.ConditionTrue && cond.Reason != "" {
					status.PodEvents = append(status.PodEvents, fmt.Sprintf("%s: %s %s", pod.Name, cond.Reason, cond.Message))
				}
			}
			for _, cs := range pod.Status.ContainerStatuses {
				if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
					status.PodEvents = append(status.PodEvents, fmt.Sprintf("%s: %s %s", pod.Name, cs.State.Waiting.Reason, cs.State.Waiting.Message))
				}
			}
		}
	}
	return status, nil
}

func resolveProxyDeploymentNameForSpec(spec *CompanionProxySpec, clusterCode string) string {
	deploymentName, _, _ := ProxyResourceNames(clusterCode)
	if spec != nil && spec.JavaProxy.DeploymentName != "" {
		deploymentName = spec.JavaProxy.DeploymentName
	}
	return deploymentName
}

func (p *JavaProxyManager) StopProxy(ctx context.Context, cfg *SessionConfig, clusterCode string) error {
	if cfg == nil {
		return fmt.Errorf("k8s: session config is nil")
	}
	return p.StopProxyWithSpec(ctx, cfg.CompanionProxySpec(), clusterCode)
}

func (p *JavaProxyManager) StopProxyWithSpec(ctx context.Context, spec *CompanionProxySpec, clusterCode string) error {
	if spec == nil {
		return fmt.Errorf("k8s: companion proxy spec is nil")
	}
	clientset, err := p.manager.Clientset(ctx, spec.HostID)
	if err != nil {
		return err
	}
	deploymentName := resolveProxyDeploymentNameForSpec(spec, clusterCode)
	dep, err := clientset.AppsV1().Deployments(spec.Namespace).Get(ctx, deploymentName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("k8s: get proxy deployment failed: %w", err)
	}
	if !isOwnedByCluster(dep.Labels, clusterCode) {
		return errResourceConflict("deployment", deploymentName)
	}
	patch := []byte(`{"spec":{"replicas":0}}`)
	if _, err := clientset.AppsV1().Deployments(spec.Namespace).Patch(ctx, deploymentName, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		return fmt.Errorf("k8s: stop proxy deployment failed: %w", err)
	}
	return nil
}

func (p *JavaProxyManager) RestartProxy(ctx context.Context, cfg *SessionConfig, clusterCode string, clusterID uint, epoch string) error {
	if cfg == nil {
		return fmt.Errorf("k8s: session config is nil")
	}
	return p.RestartProxyWithSpec(ctx, cfg.CompanionProxySpec(), clusterCode, clusterID, epoch)
}

func (p *JavaProxyManager) RestartProxyWithSpec(ctx context.Context, spec *CompanionProxySpec, clusterCode string, clusterID uint, epoch string) error {
	if spec == nil {
		return fmt.Errorf("k8s: companion proxy spec is nil")
	}
	if _, err := p.EnsureProxyWithSpec(ctx, spec, clusterCode, clusterID, epoch); err != nil {
		return err
	}
	clientset, err := p.manager.Clientset(ctx, spec.HostID)
	if err != nil {
		return err
	}
	deploymentName := resolveProxyDeploymentNameForSpec(spec, clusterCode)
	restartedAt := time.Now().UTC().Format(time.RFC3339)
	patch := []byte(fmt.Sprintf(`{"spec":{"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":%q}}}}}`, restartedAt))
	if _, err := clientset.AppsV1().Deployments(spec.Namespace).Patch(ctx, deploymentName, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		return fmt.Errorf("k8s: restart proxy deployment failed: %w", err)
	}
	return nil
}

func (p *JavaProxyManager) GetProxyLogs(ctx context.Context, cfg *SessionConfig, clusterCode string, tailLines int64) (string, string, error) {
	if cfg == nil {
		return "", "", fmt.Errorf("k8s: session config is nil")
	}
	return p.GetProxyLogsWithSpec(ctx, cfg.CompanionProxySpec(), clusterCode, tailLines)
}

func (p *JavaProxyManager) GetProxyLogsWithSpec(ctx context.Context, spec *CompanionProxySpec, clusterCode string, tailLines int64) (string, string, error) {
	if spec == nil {
		return "", "", fmt.Errorf("k8s: companion proxy spec is nil")
	}
	clientset, err := p.manager.Clientset(ctx, spec.HostID)
	if err != nil {
		return "", "", err
	}
	deploymentName := resolveProxyDeploymentNameForSpec(spec, clusterCode)
	dep, err := clientset.AppsV1().Deployments(spec.Namespace).Get(ctx, deploymentName, metav1.GetOptions{})
	if err != nil {
		return "", "", fmt.Errorf("k8s: get proxy deployment failed: %w", err)
	}
	selector := labels.SelectorFromSet(dep.Spec.Selector.MatchLabels).String()
	pods, err := clientset.CoreV1().Pods(spec.Namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return "", "", fmt.Errorf("k8s: list proxy pods failed: %w", err)
	}
	if len(pods.Items) == 0 {
		return "", "", fmt.Errorf("k8s: no proxy pod found")
	}
	best := -1
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.Status.Phase != corev1.PodRunning {
			continue
		}
		if best < 0 || pod.CreationTimestamp.After(pods.Items[best].CreationTimestamp.Time) {
			best = i
		}
	}
	if best < 0 {
		best = 0
	}
	podName := pods.Items[best].Name
	if tailLines <= 0 {
		tailLines = 200
	}
	const maxLogBytes int64 = 2 * 1024 * 1024
	limitBytes := maxLogBytes
	stream, err := clientset.CoreV1().Pods(spec.Namespace).GetLogs(podName, &corev1.PodLogOptions{
		TailLines:  &tailLines,
		LimitBytes: &limitBytes,
	}).Stream(ctx)
	if err != nil {
		return "", "", fmt.Errorf("k8s: read proxy pod logs failed: %w", err)
	}
	defer stream.Close()
	raw, err := io.ReadAll(io.LimitReader(stream, maxLogBytes))
	if err != nil {
		return "", "", fmt.Errorf("k8s: read proxy pod logs stream failed: %w", err)
	}
	return podName, string(raw), nil
}

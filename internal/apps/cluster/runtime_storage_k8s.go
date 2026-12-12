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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	installerapp "github.com/LeonYoah/stx/internal/apps/installer"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
)

func k8sLocalFileWarning(ctx context.Context) string {
	return locale.Pick(ctx,
		"Kubernetes 本地文件存储（LOCAL_FILE）位于 Pod 容器内，不支持跨 Pod 容量统计与文件清理，且 Pod 重建后数据会丢失；生产环境建议切换为 S3、OSS、HDFS 外部共享存储",
		"Kubernetes local file storage (LOCAL_FILE) lives inside pod containers: cross-pod sizing and cleanup are unsupported, data is lost when pods are recreated, and production should switch to external shared storage (S3 / OSS / HDFS)")
}

func k8sLocalFileUnsupported(ctx context.Context) string {
	return locale.Pick(ctx,
		"Kubernetes 本地文件存储不支持在控制面浏览、预览、反序列化或清理容器内文件，请配置 S3、OSS、HDFS 外部存储",
		"Kubernetes local file storage cannot be browsed, previewed, inspected or cleaned up from the control plane; configure external storage (S3 / OSS / HDFS)")
}

func k8sAppImageDefaultWarning(ctx context.Context) string {
	return locale.Pick(ctx,
		"当前 Kubernetes Application 模板使用镜像内置默认配置（image_default），未绑定独立 ConfigMap；如需自定义外部 Checkpoint/IMAP 存储，请在配置管理中保存配置文件以升级为托管 ConfigMap",
		"This Kubernetes Application template uses image-bundled default configuration (image_default) without a dedicated ConfigMap; save a config file in Config Management to switch to a managed ConfigMap for external Checkpoint/IMAP storage")
}

func (s *Service) readK8sRuntimeConfigFiles(ctx context.Context, clusterObj *Cluster) (source, seatunnelYAML, hazelcastYAML string, files map[string]string, err error) {
	source, files, err = s.ReadK8sEffectiveConfigFiles(ctx, clusterObj)
	if err != nil {
		return source, "", "", nil, err
	}
	if files == nil {
		files = map[string]string{}
	}
	seatunnelYAML = files["seatunnel.yaml"]
	hazelcastYAML = files["hazelcast.yaml"]
	if strings.TrimSpace(hazelcastYAML) == "" {
		hazelcastYAML = files["hazelcast-master.yaml"]
	}
	return source, seatunnelYAML, hazelcastYAML, files, nil
}

func applyK8sLocalFileBoundary(ctx context.Context, spec *RuntimeStorageSpec) {
	if spec == nil || !spec.Enabled || !strings.EqualFold(spec.StorageType, "LOCAL_FILE") {
		return
	}
	spec.SizeAvailable = false
	spec.CleanupSupported = false
	spec.Nodes = nil
	spec.TotalSizeBytes = 0
	if spec.Warning == "" {
		spec.Warning = k8sLocalFileWarning(ctx)
	}
}

func (s *Service) getK8sRuntimeStorageDetails(ctx context.Context, clusterObj *Cluster) (*RuntimeStorageDetails, error) {
	source, seatunnelYAML, hazelcastYAML, _, err := s.readK8sRuntimeConfigFiles(ctx, clusterObj)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(source) == "" {
		source = K8sConfigSourceConfigMap
	}
	details := &RuntimeStorageDetails{ClusterID: clusterObj.ID, ConfigSource: source}
	checkpoint := parseCheckpointStorageFromYAML(seatunnelYAML)
	imap := parseIMAPStorageFromYAML(hazelcastYAML)
	if checkpoint == nil {
		checkpoint = &RuntimeStorageSpec{Kind: "checkpoint"}
		if source == K8sConfigSourceImageDefault || clusterObj.IsApplication() {
			checkpoint.Enabled = true
			checkpoint.StorageType = "LOCAL_FILE"
			if appCfg := clusterObj.K8sApplicationConfig(); appCfg != nil && strings.TrimSpace(appCfg.CheckpointDirectory) != "" {
				checkpoint.Namespace = appCfg.CheckpointDirectory
			}
			if source == K8sConfigSourceImageDefault {
				checkpoint.Warning = k8sAppImageDefaultWarning(ctx)
			}
		}
	}
	if imap == nil {
		imap = &RuntimeStorageSpec{Kind: "imap", StorageType: "DISABLED"}
	}
	applyK8sLocalFileBoundary(ctx, checkpoint)
	applyK8sLocalFileBoundary(ctx, imap)

	for _, spec := range []*RuntimeStorageSpec{checkpoint, imap} {
		if spec == nil || !spec.Enabled || !strings.EqualFold(spec.StorageType, "S3") {
			continue
		}
		var resolved *runtimeStorageResolvedConfig
		if spec.Kind == "imap" {
			resolved = parseIMAPResolvedConfigFromYAML(hazelcastYAML)
		} else {
			resolved = parseCheckpointResolvedConfigFromYAML(seatunnelYAML)
		}
		if resolved == nil {
			continue
		}
		s.hydrateK8sStorageCredentialsFromSecret(ctx, clusterObj, resolved)
		if total, statErr := statS3RuntimeStorage(ctx, resolved); statErr == nil {
			spec.TotalSizeBytes = total
			spec.SizeAvailable = true
		} else if spec.Warning == "" {
			spec.Warning = statErr.Error()
		}
	}
	details.Checkpoint = checkpoint
	details.IMAP = imap
	details.ConfiguredCheckpoint = checkpoint
	details.ConfiguredIMAP = imap
	return details, nil
}

func (s *Service) resolveK8sRuntimeStorageResolved(ctx context.Context, clusterObj *Cluster, kind string) (*runtimeStorageResolvedConfig, error) {
	_, seatunnelYAML, hazelcastYAML, _, err := s.readK8sRuntimeConfigFiles(ctx, clusterObj)
	if err != nil {
		return nil, err
	}
	var resolved *runtimeStorageResolvedConfig
	if kind == "imap" {
		resolved = parseIMAPResolvedConfigFromYAML(hazelcastYAML)
	} else {
		resolved = parseCheckpointResolvedConfigFromYAML(seatunnelYAML)
	}
	s.hydrateK8sStorageCredentialsFromSecret(ctx, clusterObj, resolved)
	return resolved, nil
}

func extractStorageSecretEnvKey(val string) (string, bool) {
	trimmed := strings.TrimSpace(val)
	if len(trimmed) > 3 && strings.HasPrefix(trimmed, "${") && strings.HasSuffix(trimmed, "}") {
		key := strings.TrimSpace(trimmed[2 : len(trimmed)-1])
		if key != "" {
			return key, true
		}
	}
	return "", false
}

func (s *Service) hydrateK8sStorageCredentialsFromSecret(ctx context.Context, clusterObj *Cluster, resolved *runtimeStorageResolvedConfig) {
	if s == nil || s.k8sManager == nil || clusterObj == nil || resolved == nil {
		return
	}
	akKey, akIsRef := extractStorageSecretEnvKey(resolved.AccessKey)
	skKey, skIsRef := extractStorageSecretEnvKey(resolved.SecretKey)
	if !akIsRef && !skIsRef {
		return
	}
	cfg := clusterObj.K8sSessionConfig()
	if cfg == nil || cfg.HostID == 0 {
		return
	}
	clientset, err := s.k8sManager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return
	}
	names := k8s.ResourceNamesFor(clusterObj.EffectiveClusterCode())
	secret, err := clientset.CoreV1().Secrets(cfg.Namespace).Get(ctx, names.StorageCredentialSecret, metav1.GetOptions{})
	if err != nil || secret == nil {
		return
	}
	if akIsRef {
		if raw := secret.Data[akKey]; len(raw) > 0 {
			resolved.AccessKey = string(raw)
		}
	}
	if skIsRef {
		if raw := secret.Data[skKey]; len(raw) > 0 {
			resolved.SecretKey = string(raw)
		}
	}
}

func k8sRuntimeStorageBoundaryError(ctx context.Context, storageType string) error {
	switch strings.ToUpper(strings.TrimSpace(storageType)) {
	case "", "LOCAL_FILE", "DISABLED":
		return errors.New(k8sLocalFileUnsupported(ctx))
	case "S3":
		return nil
	default:
		return errors.New(locale.Pick(ctx,
			"Kubernetes 集群当前暂不支持通过 HTTP 代理浏览/反序列化该外部存储类型（S3 支持浏览与预览）",
			"Kubernetes clusters cannot browse/deserialize this external storage type through the HTTP proxy yet (S3 supports browse and preview)"))
	}
}

func (s *Service) k8sProxyHTTPProbe(ctx context.Context, clusterObj *Cluster, kind string, probeConfig map[string]string) (bool, string, error) {
	base, client, resolveErr := s.resolveK8sJavaProxyHTTPClient(ctx, clusterObj, 20*time.Second)
	if resolveErr != nil {
		return false, "", fmt.Errorf("%s: %w", locale.Pick(ctx, "STX Java Proxy 不可达，无法校验外部存储连通性", "STX Java Proxy unreachable; external storage connectivity cannot be validated"), resolveErr)
	}
	base = strings.TrimRight(base, "/")
	body, _ := json.Marshal(map[string]interface{}{
		"plugin":         "hdfs",
		"probeTimeoutMs": 15000,
		"config":         probeConfig,
	})
	resp, err := client.Post(base+"/api/v1/storage/"+kind+"/probe", "application/json", bytes.NewReader(body))
	if err != nil {
		return false, "", fmt.Errorf("%s: %w", locale.Pick(ctx, "STX Java Proxy 探活请求失败", "STX Java Proxy probe request failed"), err)
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(resp.Body)
	var parsed struct {
		OK      bool   `json:"ok"`
		Success bool   `json:"success"`
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return false, "", fmt.Errorf("%s: %w", locale.Pick(ctx, "STX Java Proxy 探活响应解析失败", "failed to parse STX Java Proxy probe response"), err)
	}
	if parsed.Error != "" && parsed.Message == "" {
		parsed.Message = parsed.Error
	}
	return parsed.OK || parsed.Success, parsed.Message, nil
}

const k8sRuntimeProbeBusinessName = "imap-probe"

func decorateK8sRuntimeProbeConfig(clusterObj *Cluster, kind installerapp.RuntimeStorageValidationKind, probeConfig map[string]string) map[string]string {
	if kind != installerapp.RuntimeStorageValidationIMAP || probeConfig == nil {
		return probeConfig
	}
	probeConfig["type"] = "hdfs"
	probeConfig["businessName"] = k8sRuntimeProbeBusinessName
	clusterName := ""
	if clusterObj != nil {
		clusterName = strings.TrimSpace(clusterObj.EffectiveClusterCode())
	}
	if clusterName == "" {
		clusterName = "seatunnel"
	}
	probeConfig["clusterName"] = clusterName
	return probeConfig
}

func (s *Service) validateK8sRuntimeStorage(ctx context.Context, clusterObj *Cluster, kind installerapp.RuntimeStorageValidationKind) (*installerapp.RuntimeStorageValidationResult, error) {
	result := &installerapp.RuntimeStorageValidationResult{
		Kind:  kind,
		Hosts: []*installerapp.RuntimeStorageValidationHostResult{},
	}
	resolved, err := s.resolveK8sRuntimeStorageResolved(ctx, clusterObj, string(kind))
	if err != nil {
		return nil, err
	}
	storageType := ""
	if resolved != nil {
		storageType = strings.ToUpper(strings.TrimSpace(resolved.StorageType))
	}
	host := &installerapp.RuntimeStorageValidationHostResult{HostID: 0, HostName: "kubernetes"}
	switch storageType {
	case "", "LOCAL_FILE":
		host.Success = true
		host.Message = locale.Pick(ctx, "Kubernetes 本地文件存储位于 Pod 容器内，无需连通性校验；注意 Pod 重建后数据会丢失", "Kubernetes local file storage lives inside pods and needs no connectivity probe; note data is lost when pods are recreated")
		result.Success = true
		result.Warning = k8sLocalFileWarning(ctx)
	case "DISABLED":
		host.Success = true
		host.Message = locale.Pick(ctx, "IMAP 外部存储已禁用", "IMAP external storage is disabled")
		result.Success = true
	default:
		probeConfig, buildErr := installerapp.BuildEngineStorageProbeConfig(&installerapp.EngineStorageProbeFields{
			StorageType:       storageType,
			Namespace:         resolved.Namespace,
			Endpoint:          resolved.Endpoint,
			Bucket:            resolved.Bucket,
			AccessKey:         resolved.AccessKey,
			SecretKey:         resolved.SecretKey,
			S3PathStyleAccess: resolved.S3PathStyleAccess,
			S3SSLEnabled:      resolved.S3SSLEnabled,
		})
		if buildErr != nil {
			host.Success = false
			host.Message = buildErr.Error()
			result.Success = false
			result.Hosts = append(result.Hosts, host)
			return result, nil
		}
		success, message, probeErr := s.k8sProxyHTTPProbe(ctx, clusterObj, string(kind), decorateK8sRuntimeProbeConfig(clusterObj, kind, probeConfig))
		if probeErr != nil {
			host.Success = false
			host.Message = probeErr.Error()
			result.Success = false
			result.Warning = probeErr.Error()
		} else {
			host.Success = success
			host.Message = message
			result.Success = success
		}
	}
	result.Hosts = append(result.Hosts, host)
	return result, nil
}

func (s *Service) applyK8sRuntimeStorage(ctx context.Context, clusterObj *Cluster, kind installerapp.RuntimeStorageValidationKind, req *ApplyRuntimeStorageRequest) (*ApplyRuntimeStorageResult, error) {
	if clusterObj.IsK8sAppInstance() {
		return nil, errors.New(locale.Pick(ctx,
			"临时 Application 实例不支持修改运行时存储配置，请在对应模板修改",
			"ephemeral Application instances do not support modifying runtime storage; edit the parent template instead"))
	}
	_, seatunnelYAML, hazelcastYAML, files, err := s.readK8sRuntimeConfigFiles(ctx, clusterObj)
	if err != nil {
		return nil, err
	}
	targetFile := "seatunnel.yaml"
	content := seatunnelYAML
	if kind == installerapp.RuntimeStorageValidationIMAP {
		if strings.TrimSpace(hazelcastYAML) == "" {
			return nil, errors.New(locale.Pick(ctx, "集群 ConfigMap 中缺少 hazelcast 配置，无法写入 IMAP 存储", "the cluster ConfigMap lacks hazelcast config; IMAP storage cannot be written"))
		}
		content = hazelcastYAML
		targetFile = "hazelcast-master.yaml"
		if strings.TrimSpace(files["hazelcast.yaml"]) != "" {
			targetFile = "hazelcast.yaml"
		}
	}

	if kind == installerapp.RuntimeStorageValidationCheckpoint {
		if current := parseCheckpointValidationConfigFromYAML(content); current != nil {
			if strings.TrimSpace(req.AccessKey) == "" {
				req.AccessKey = current.StorageAccessKey
			}
			if strings.TrimSpace(req.SecretKey) == "" {
				req.SecretKey = current.StorageSecretKey
			}
			if req.S3PathStyleAccess == nil {
				req.S3PathStyleAccess = current.S3PathStyleAccess
			}
			if req.S3SSLEnabled == nil {
				req.S3SSLEnabled = current.S3SSLEnabled
			}
		}
	} else if kind == installerapp.RuntimeStorageValidationIMAP {
		if current := parseIMAPValidationConfigFromYAML(content); current != nil {
			if strings.TrimSpace(req.AccessKey) == "" {
				req.AccessKey = current.StorageAccessKey
			}
			if strings.TrimSpace(req.SecretKey) == "" {
				req.SecretKey = current.StorageSecretKey
			}
			if req.S3PathStyleAccess == nil {
				req.S3PathStyleAccess = current.S3PathStyleAccess
			}
			if req.S3SSLEnabled == nil {
				req.S3SSLEnabled = current.S3SSLEnabled
			}
		}
	}

	storageType := strings.ToUpper(strings.TrimSpace(req.StorageType))
	if req.Enabled && storageType != "" && storageType != "LOCAL_FILE" && storageType != string(installerapp.IMAPStorageDisabled) {
		probeConfig, buildErr := installerapp.BuildEngineStorageProbeConfig(&installerapp.EngineStorageProbeFields{
			StorageType:               storageType,
			Namespace:                 req.Namespace,
			Endpoint:                  req.Endpoint,
			Bucket:                    req.Bucket,
			AccessKey:                 req.AccessKey,
			SecretKey:                 req.SecretKey,
			HDFSNameNodeHost:          req.HDFSNameNodeHost,
			HDFSNameNodePort:          req.HDFSNameNodePort,
			HDFSHAEnabled:             req.HDFSHAEnabled,
			HDFSNameServices:          req.HDFSNameServices,
			HDFSHANamenodes:           req.HDFSHANamenodes,
			HDFSNamenodeRPCAddress1:   req.HDFSNamenodeRPCAddress1,
			HDFSNamenodeRPCAddress2:   req.HDFSNamenodeRPCAddress2,
			HDFSFailoverProxyProvider: req.HDFSFailoverProxyProvider,
			KerberosPrincipal:         req.KerberosPrincipal,
			KerberosKeytabFilePath:    req.KerberosKeytabFilePath,
			HdfsSitePath:              req.HdfsSitePath,
			DisableCache:              req.DisableCache,
			S3CredentialsProvider:     req.S3CredentialsProvider,
			S3PathStyleAccess:         req.S3PathStyleAccess,
			S3SSLEnabled:              req.S3SSLEnabled,
		})
		if buildErr != nil {
			return nil, buildErr
		}
		success, message, probeErr := s.k8sProxyHTTPProbe(ctx, clusterObj, string(kind), decorateK8sRuntimeProbeConfig(clusterObj, kind, probeConfig))
		if probeErr != nil {
			return nil, probeErr
		}
		if !success {
			return nil, fmt.Errorf("%s: %s", locale.Pick(ctx, "外部存储连通性校验失败，未写入配置", "external storage connectivity validation failed; config not written"), message)
		}
	}

	patched, err := patchRuntimeStorageYAML(content, kind, req, clusterObj.Version)
	if err != nil {
		return nil, err
	}
	if err := s.WriteK8sConfigMapFileByID(ctx, clusterObj.ID, targetFile, patched); err != nil {
		return nil, err
	}
	result := &ApplyRuntimeStorageResult{
		Saved:           true,
		RestartRequired: !clusterObj.IsK8sAppTemplate(),
		Message:         locale.Pick(ctx, "配置已写入集群 ConfigMap，滚动重启后生效", "config written to the cluster ConfigMap; effective after a rolling restart"),
	}
	if clusterObj.IsK8sAppTemplate() {
		result.Message = locale.Pick(ctx, "配置已写入模板托管 ConfigMap，后续新提交的 Application 作业生效", "config written to the template managed ConfigMap; effective for subsequent Application jobs")
	}
	return result, nil
}

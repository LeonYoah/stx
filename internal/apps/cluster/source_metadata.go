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
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	installerapp "github.com/LeonYoah/stx/internal/apps/installer"
	"github.com/minio/minio-go/v7"
)

type CheckpointMetadataTarget struct {
	EngineJobID        string `json:"engineJobId"`
	PipelineID         int    `json:"pipelineId"`
	CheckpointID       string `json:"checkpointId"`
	CompletedTimestamp int64  `json:"completedTimestamp"`
	SourceIndex        *int   `json:"sourceIndex,omitempty"`
	External           bool   `json:"external"`
	Deadline           int64  `json:"deadline"`
}

func (s *Service) ReadCheckpointMetadata(ctx context.Context, clusterID uint, target CheckpointMetadataTarget, config RuntimeStorageCheckpointInspectJobConfig) (*RuntimeStorageCheckpointSourceStateInspectResult, string) {
	if _, err := strconv.ParseUint(target.EngineJobID, 10, 63); err != nil || target.PipelineID < 1 || target.CompletedTimestamp <= 0 {
		return nil, "invalid_identity"
	}
	if _, err := strconv.ParseUint(target.CheckpointID, 10, 63); err != nil {
		return nil, "invalid_identity"
	}
	cluster, err := s.Get(ctx, clusterID)
	if err != nil || cluster == nil || cluster.IsKubernetes() || s.agentSender == nil || s.hostProvider == nil {
		return nil, "unsupported"
	}
	node, host, err := s.pickSTXJavaProxyNode(ctx, clusterID)
	if err != nil {
		return nil, "proxy_unavailable"
	}
	content, err := s.pullConfigFromNode(ctx, node, "seatunnel.yaml")
	resolved := parseCheckpointResolvedConfigFromYAML(content)
	if err != nil || resolved == nil || strings.TrimSpace(resolved.Namespace) == "" {
		return nil, "storage_unavailable"
	}
	params := map[string]string{"install_dir": node.InstallDir, "version": cluster.Version}
	if strings.EqualFold(resolved.StorageType, "S3") {
		data, reason := readMetadataS3(ctx, resolved, target)
		if reason != "" {
			return nil, reason
		}
		params["content_base64"] = base64.StdEncoding.EncodeToString(data)
		attachClusterJavaProxyPort(params, cluster)
	} else {
		checkpoint := parseCheckpointValidationConfigFromYAML(content)
		if checkpoint == nil || checkpoint.Namespace != resolved.Namespace {
			return nil, "storage_unavailable"
		}
		params = runtimeStorageProxyParams(node.InstallDir, cluster.Version, installerapp.RuntimeStorageValidationCheckpoint, checkpoint, nil, cluster)
	}
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) < 500*time.Millisecond {
		return nil, "timeout"
	}
	target.Deadline = deadline.UnixMilli()
	body, err := json.Marshal(map[string]any{"content": audit.RedactText(config.Content), "contentFormat": config.ContentFormat, "metadataTarget": target})
	if err != nil || len(body) > 1<<20 {
		return nil, "budget"
	}
	params["path"] = ".stx-metadata-only"
	params["job_config_json"] = string(body)
	success, output, err := s.agentSender.SendCommand(ctx, host.AgentID, "stx_java_proxy_inspect_checkpoint_source_state", params)
	if ctx.Err() != nil {
		return nil, "timeout"
	}
	if err != nil {
		return nil, "proxy_unavailable"
	}
	if len(output) > 4<<20 {
		return nil, "budget"
	}
	result := runtimeStorageHostResultFromCommandOutput(success, output)
	if !success || !result.Success {
		switch result.Message {
		case "budget", "identity_mismatch", "ambiguous_file", "file_missing", "timeout", "busy", "unsupported":
			return nil, result.Message
		}
		return nil, "inspect_failed"
	}
	return decodeRuntimeStorageCheckpointSourceStateInspectResult(result), ""
}

func readMetadataS3(ctx context.Context, cfg *runtimeStorageResolvedConfig, target CheckpointMetadataTarget) ([]byte, string) {
	client, err := newS3RuntimeStorageClient(cfg)
	if err != nil {
		return nil, "storage_unavailable"
	}
	bucket := sanitizeObjectStoreBucket(cfg.Bucket)
	namespace := strings.TrimSpace(cfg.Namespace)
	if scheme, rest, ok := strings.Cut(namespace, "://"); ok {
		host, path, _ := strings.Cut(rest, "/")
		if (scheme != "s3a" && scheme != "s3") || host != bucket {
			return nil, "identity_mismatch"
		}
		namespace = path
	}
	prefix := strings.TrimLeft(strings.TrimRight(namespace, "/")+"/"+target.EngineJobID+"/", "/")
	name := regexp.MustCompile(fmt.Sprintf(`^[0-9]+-[0-9]+-%d-%s\.ser$`, target.PipelineID, regexp.QuoteMeta(target.CheckpointID)))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var key string
	for object := range client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: false, UseV1: true}) {
		if object.Err != nil {
			return nil, "storage_unavailable"
		}
		if !strings.HasPrefix(object.Key, prefix) || !name.MatchString(strings.TrimPrefix(object.Key, prefix)) {
			continue
		}
		if key != "" {
			return nil, "ambiguous_file"
		}
		if object.Size > 8<<20 {
			return nil, "budget"
		}
		key = object.Key
	}
	if ctx.Err() != nil {
		return nil, "timeout"
	}
	if key == "" {
		return nil, "file_missing"
	}
	data, stat, err := readS3RuntimeStorageBytes(ctx, cfg, key, 8<<20)
	if err != nil {
		return nil, "file_missing"
	}
	if stat.Size != int64(len(data)) {
		return nil, "budget"
	}
	return data, ""
}

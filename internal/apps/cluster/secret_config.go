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
	"encoding/json"
	"fmt"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/utils/secretbox"
)

func cloneJSONMap(value map[string]interface{}) map[string]interface{} {
	if value == nil {
		return nil
	}
	out := make(map[string]interface{}, len(value))
	for key, item := range value {
		out[key] = cloneJSONValue(item)
	}
	return out
}

func cloneJSONValue(value interface{}) interface{} {
	switch typed := value.(type) {
	case map[string]interface{}:
		return cloneJSONMap(typed)
	case []interface{}:
		out := make([]interface{}, len(typed))
		for index, item := range typed {
			out[index] = cloneJSONValue(item)
		}
		return out
	default:
		return typed
	}
}

func maskK8sClusterConfigSecrets(cfg ClusterConfig) ClusterConfig {
	if cfg == nil {
		return nil
	}
	cloned := cloneJSONMap(map[string]interface{}(cfg))
	if kubernetes, ok := cloned["kubernetes"].(map[string]interface{}); ok {
		maskSessionStorageSecret(kubernetes, "checkpoint")
		maskSessionStorageSecret(kubernetes, "imap")
	}
	if application, ok := cloned["kubernetes_application"].(map[string]interface{}); ok {
		if extraSecretData, ok := application["extra_secret_data"].(map[string]interface{}); ok {
			for key, value := range extraSecretData {
				if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
					extraSecretData[key] = "******"
				}
			}
		}
	}
	return ClusterConfig(cloned)
}

func maskSessionStorageSecret(config map[string]interface{}, key string) {
	storage, ok := config[key].(map[string]interface{})
	if !ok {
		return
	}
	if secretKey, ok := storage["secret_key"].(string); ok && strings.TrimSpace(secretKey) != "" {
		storage["secret_key"] = "******"
	}
	if extra, ok := storage["extra"].(map[string]interface{}); ok {
		for key, value := range extra {
			if text, ok := value.(string); ok && audit.IsSensitiveKey(key) && strings.TrimSpace(text) != "" {
				extra[key] = "******"
			}
		}
	}
}

func cloneSessionStorageSpec(spec *k8s.SessionStorageSpec) *k8s.SessionStorageSpec {
	if spec == nil {
		return nil
	}
	clone := *spec
	if spec.Extra != nil {
		clone.Extra = make(map[string]string, len(spec.Extra))
		for key, value := range spec.Extra {
			clone.Extra[key] = value
		}
	}
	return &clone
}

func sessionConfigJSONForStorage(ctx context.Context, cfg *k8s.SessionConfig) (map[string]interface{}, error) {
	if cfg == nil {
		return nil, nil
	}
	clone := *cfg
	clone.Checkpoint = cloneSessionStorageSpec(cfg.Checkpoint)
	clone.IMAP = cloneSessionStorageSpec(cfg.IMAP)
	if err := encryptSessionConfigSecrets(ctx, &clone); err != nil {
		return nil, err
	}
	return k8sConfigJSON(&clone)
}

func encryptSessionConfigSecrets(ctx context.Context, cfg *k8s.SessionConfig) error {
	storages := []struct {
		name string
		spec *k8s.SessionStorageSpec
	}{
		{name: "checkpoint", spec: cfg.Checkpoint},
		{name: "imap", spec: cfg.IMAP},
	}
	for _, storage := range storages {
		spec := storage.spec
		if spec == nil {
			continue
		}
		if strings.TrimSpace(spec.SecretKey) != "" {
			if err := validateSecretboxClientValue(ctx, spec.SecretKey, "kubernetes."+storage.name+".secret_key"); err != nil {
				return err
			}
			encrypted, err := secretbox.Encrypt(spec.SecretKey)
			if err != nil {
				return err
			}
			spec.SecretKey = encrypted
		}
		for key, value := range spec.Extra {
			if !audit.IsSensitiveKey(key) || strings.TrimSpace(value) == "" {
				continue
			}
			if err := validateSecretboxClientValue(ctx, value, "kubernetes."+storage.name+".extra."+key); err != nil {
				return err
			}
			encrypted, err := secretbox.Encrypt(value)
			if err != nil {
				return err
			}
			spec.Extra[key] = encrypted
		}
	}
	return nil
}

func validateSecretboxClientValue(ctx context.Context, value, path string) error {
	if !strings.HasPrefix(strings.TrimSpace(value), secretbox.EncryptedPrefix) {
		return nil
	}
	if _, err := secretbox.Decrypt(value); err != nil {
		return newInvalidEncryptedSecretInputError(ctx, path)
	}
	return nil
}

func decryptSessionConfigSecrets(cfg *k8s.SessionConfig) error {
	for _, spec := range []*k8s.SessionStorageSpec{cfg.Checkpoint, cfg.IMAP} {
		if spec == nil {
			continue
		}
		if strings.TrimSpace(spec.SecretKey) != "" {
			decrypted, err := secretbox.Decrypt(spec.SecretKey)
			if err != nil {
				return err
			}
			spec.SecretKey = decrypted
		}
		for key, value := range spec.Extra {
			if !audit.IsSensitiveKey(key) || strings.TrimSpace(value) == "" {
				continue
			}
			decrypted, err := secretbox.Decrypt(value)
			if err != nil {
				return err
			}
			spec.Extra[key] = decrypted
		}
	}
	return nil
}

func applicationConfigJSONForStorage(ctx context.Context, cfg *k8s.ApplicationTemplateConfig) (map[string]interface{}, error) {
	if cfg == nil {
		return nil, nil
	}
	clone := *cfg
	if cfg.ExtraSecretData != nil {
		clone.ExtraSecretData = make(map[string]string, len(cfg.ExtraSecretData))
		for key, value := range cfg.ExtraSecretData {
			clone.ExtraSecretData[key] = value
		}
	}
	if err := encryptApplicationConfigSecrets(ctx, &clone); err != nil {
		return nil, err
	}
	return structToJSONMap(&clone)
}

func encryptApplicationConfigSecrets(ctx context.Context, cfg *k8s.ApplicationTemplateConfig) error {
	for key, value := range cfg.ExtraSecretData {
		if strings.TrimSpace(value) == "" {
			continue
		}
		if err := validateSecretboxClientValue(ctx, value, "kubernetes_application.extra_secret_data."+key); err != nil {
			return err
		}
		encrypted, err := secretbox.Encrypt(value)
		if err != nil {
			return err
		}
		cfg.ExtraSecretData[key] = encrypted
	}
	return nil
}

func decryptApplicationConfigSecrets(cfg *k8s.ApplicationTemplateConfig) error {
	for key, value := range cfg.ExtraSecretData {
		if strings.TrimSpace(value) == "" {
			continue
		}
		decrypted, err := secretbox.Decrypt(value)
		if err != nil {
			return err
		}
		cfg.ExtraSecretData[key] = decrypted
	}
	return nil
}

func mergeMaskedK8sConfigSecrets(ctx context.Context, existing, incoming ClusterConfig) (ClusterConfig, error) {
	merged := cloneClusterConfig(incoming)
	if merged == nil {
		return nil, nil
	}
	if rawNext, ok := merged["kubernetes"]; ok {
		next, err := k8s.ParseSessionConfig(rawNext)
		if err != nil {
			return nil, err
		}
		var previous *k8s.SessionConfig
		if existing != nil {
			if rawPrevious, exists := existing["kubernetes"]; exists {
				if parsed, parseErr := k8s.ParseSessionConfig(rawPrevious); parseErr == nil {
					if err := decryptSessionConfigSecrets(parsed); err != nil {
						return nil, err
					}
					previous = parsed
				}
			}
		}
		if err := preserveSessionStorageSecret(next.Checkpoint, previousStorageSpec(previous, func(cfg *k8s.SessionConfig) *k8s.SessionStorageSpec { return cfg.Checkpoint }), "kubernetes.checkpoint.secret_key"); err != nil {
			return nil, err
		}
		if err := preserveSessionStorageSecret(next.IMAP, previousStorageSpec(previous, func(cfg *k8s.SessionConfig) *k8s.SessionStorageSpec { return cfg.IMAP }), "kubernetes.imap.secret_key"); err != nil {
			return nil, err
		}
		stored, err := sessionConfigJSONForStorage(ctx, next)
		if err != nil {
			return nil, err
		}
		merged["kubernetes"] = stored
	}
	if rawNext, ok := merged["kubernetes_application"]; ok {
		next, err := k8s.ParseApplicationTemplateConfig(rawNext)
		if err != nil {
			return nil, err
		}
		var previous *k8s.ApplicationTemplateConfig
		if existing != nil {
			if rawPrevious, exists := existing["kubernetes_application"]; exists {
				if parsed, parseErr := k8s.ParseApplicationTemplateConfig(rawPrevious); parseErr == nil {
					if err := decryptApplicationConfigSecrets(parsed); err != nil {
						return nil, err
					}
					previous = parsed
				}
			}
		}
		var previousSecrets map[string]string
		if previous != nil {
			previousSecrets = previous.ExtraSecretData
		}
		next.ExtraSecretData = preserveAppExtraSecretData(previousSecrets, next.ExtraSecretData, next.SecretRef)
		for key, value := range next.ExtraSecretData {
			if value != "******" {
				continue
			}
			if previousSecrets == nil || strings.TrimSpace(previousSecrets[key]) == "" {
				return nil, fmt.Errorf("%w: kubernetes_application.extra_secret_data.%s", audit.ErrMaskedSecretCannotBeRestored, key)
			}
		}
		stored, err := applicationConfigJSONForStorage(ctx, next)
		if err != nil {
			return nil, err
		}
		merged["kubernetes_application"] = stored
	}
	return merged, nil
}

func previousStorageSpec(cfg *k8s.SessionConfig, selectSpec func(*k8s.SessionConfig) *k8s.SessionStorageSpec) *k8s.SessionStorageSpec {
	if cfg == nil || selectSpec == nil {
		return nil
	}
	return selectSpec(cfg)
}

func preserveSessionStorageSecret(next, previous *k8s.SessionStorageSpec, path string) error {
	if next == nil {
		return nil
	}
	secret := strings.TrimSpace(next.SecretKey)
	if secret == "" || secret == "******" {
		if previous != nil && strings.TrimSpace(previous.SecretKey) != "" {
			next.SecretKey = previous.SecretKey
		} else if secret == "******" {
			return fmt.Errorf("%w: %s", audit.ErrMaskedSecretCannotBeRestored, path)
		}
	}
	for key, value := range next.Extra {
		if !audit.IsSensitiveKey(key) {
			continue
		}
		trimmed := strings.TrimSpace(value)
		if trimmed != "" && trimmed != "******" {
			continue
		}
		if previous != nil && strings.TrimSpace(previous.Extra[key]) != "" {
			next.Extra[key] = previous.Extra[key]
			continue
		}
		if trimmed == "******" {
			return fmt.Errorf("%w: %s.extra.%s", audit.ErrMaskedSecretCannotBeRestored, path, key)
		}
	}
	return nil
}

func cloneClusterConfig(config ClusterConfig) ClusterConfig {
	if config == nil {
		return nil
	}
	raw, err := json.Marshal(config)
	if err != nil {
		return cloneJSONMap(map[string]interface{}(config))
	}
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return cloneJSONMap(map[string]interface{}(config))
	}
	return ClusterConfig(out)
}

func maskClusterEntityConfigForResponse(cluster *Cluster) *Cluster {
	if cluster == nil {
		return nil
	}
	clone := *cluster
	clone.Config = maskK8sClusterConfigSecrets(cluster.Config)
	return &clone
}

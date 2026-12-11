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
	"errors"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/utils/secretbox"
)

func TestSessionConfigStorageEncryptsAndAccessorsDecrypt(t *testing.T) {
	cfg := &k8s.SessionConfig{
		HostID:     1,
		Namespace:  "ns",
		Checkpoint: &k8s.SessionStorageSpec{Enabled: true, SecretKey: "checkpoint-secret"},
		IMAP:       &k8s.SessionStorageSpec{Enabled: true, SecretKey: "imap-secret"},
	}
	stored, err := sessionConfigJSONForStorage(context.Background(), cfg)
	if err != nil {
		t.Fatalf("sessionConfigJSONForStorage: %v", err)
	}
	checkpoint := stored["checkpoint"].(map[string]interface{})
	imap := stored["imap"].(map[string]interface{})
	if !strings.HasPrefix(checkpoint["secret_key"].(string), secretbox.EncryptedPrefix) || !strings.HasPrefix(imap["secret_key"].(string), secretbox.EncryptedPrefix) {
		t.Fatalf("session secrets were not encrypted: %+v", stored)
	}
	cluster := &Cluster{InfraType: string(infra.TypeK8sSession), Config: ClusterConfig{"kubernetes": stored}}
	parsed := cluster.K8sSessionConfig()
	if parsed.Checkpoint.SecretKey != "checkpoint-secret" || parsed.IMAP.SecretKey != "imap-secret" {
		t.Fatalf("session accessor did not decrypt secrets: %+v", parsed)
	}
	info := cluster.ToClusterInfo()
	infoCheckpoint := info.Config["kubernetes"].(map[string]interface{})["checkpoint"].(map[string]interface{})
	if infoCheckpoint["secret_key"] != "******" {
		t.Fatalf("cluster info did not mask checkpoint secret: %+v", infoCheckpoint)
	}
	if !strings.HasPrefix(checkpoint["secret_key"].(string), secretbox.EncryptedPrefix) {
		t.Fatalf("masking mutated stored cluster config: %+v", checkpoint)
	}
}

func TestApplicationConfigStorageEncryptsAndClusterInfoMasks(t *testing.T) {
	cfg := &k8s.ApplicationTemplateConfig{
		HostID:          1,
		Namespace:       "ns",
		ExtraSecretData: map[string]string{"password": "app-secret"},
	}
	stored, err := applicationConfigJSONForStorage(context.Background(), cfg)
	if err != nil {
		t.Fatalf("applicationConfigJSONForStorage: %v", err)
	}
	extra := stored["extra_secret_data"].(map[string]interface{})
	if !strings.HasPrefix(extra["password"].(string), secretbox.EncryptedPrefix) {
		t.Fatalf("application secret was not encrypted: %+v", extra)
	}
	cluster := &Cluster{InfraType: string(infra.TypeK8sAppTemplate), Config: ClusterConfig{"kubernetes_application": stored}}
	parsed := cluster.K8sApplicationConfig()
	if parsed.ExtraSecretData["password"] != "app-secret" {
		t.Fatalf("application accessor did not decrypt secrets: %+v", parsed.ExtraSecretData)
	}
	info := cluster.ToClusterInfo()
	infoExtra := info.Config["kubernetes_application"].(map[string]interface{})["extra_secret_data"].(map[string]interface{})
	if infoExtra["password"] != "******" {
		t.Fatalf("cluster info did not mask application secret: %+v", infoExtra)
	}
}

func TestMergeMaskedK8sConfigSecretsPreservesSessionSecret(t *testing.T) {
	previous := &k8s.SessionConfig{
		HostID:     1,
		Namespace:  "ns",
		Checkpoint: &k8s.SessionStorageSpec{Enabled: true, SecretKey: "checkpoint-secret"},
	}
	previousStored, err := sessionConfigJSONForStorage(context.Background(), previous)
	if err != nil {
		t.Fatalf("sessionConfigJSONForStorage: %v", err)
	}
	incoming := ClusterConfig{"kubernetes": map[string]interface{}{
		"host_id":   float64(1),
		"namespace": "ns",
		"checkpoint": map[string]interface{}{
			"enabled":    true,
			"secret_key": "******",
		},
	}}
	merged, err := mergeMaskedK8sConfigSecrets(context.Background(), ClusterConfig{"kubernetes": previousStored}, incoming)
	if err != nil {
		t.Fatalf("mergeMaskedK8sConfigSecrets: %v", err)
	}
	cluster := &Cluster{InfraType: string(infra.TypeK8sSession), Config: merged}
	if got := cluster.K8sSessionConfig().Checkpoint.SecretKey; got != "checkpoint-secret" {
		t.Fatalf("expected preserved checkpoint secret, got %q", got)
	}
	rawSecret := merged["kubernetes"].(map[string]interface{})["checkpoint"].(map[string]interface{})["secret_key"].(string)
	if !strings.HasPrefix(rawSecret, secretbox.EncryptedPrefix) {
		t.Fatalf("merged session secret was not encrypted: %q", rawSecret)
	}
}

func TestLegacyPlaintextK8sSecretsStillDecryptAsPlaintext(t *testing.T) {
	cluster := &Cluster{InfraType: string(infra.TypeK8sSession), Config: ClusterConfig{"kubernetes": map[string]interface{}{
		"host_id":   float64(1),
		"namespace": "ns",
		"checkpoint": map[string]interface{}{
			"enabled":    true,
			"secret_key": "legacy-checkpoint-secret",
		},
	}}}
	if got := cluster.K8sSessionConfig().Checkpoint.SecretKey; got != "legacy-checkpoint-secret" {
		t.Fatalf("legacy plaintext session secret was not preserved, got %q", got)
	}
	appCluster := &Cluster{InfraType: string(infra.TypeK8sAppTemplate), Config: ClusterConfig{"kubernetes_application": map[string]interface{}{
		"host_id":           float64(1),
		"namespace":         "ns",
		"extra_secret_data": map[string]interface{}{"password": "legacy-app-secret"},
	}}}
	if got := appCluster.K8sApplicationConfig().ExtraSecretData["password"]; got != "legacy-app-secret" {
		t.Fatalf("legacy plaintext application secret was not preserved, got %q", got)
	}
}

func TestApplicationTemplateRejectsUnrestorableMaskedExtraSecret(t *testing.T) {
	_, err := appTemplateConfigFromRequest(&K8sAppTemplateRequest{
		HostID:          1,
		Namespace:       "ns",
		ExtraSecretData: map[string]string{"password": "******"},
	}, "", nil)
	if !errors.Is(err, audit.ErrMaskedSecretCannotBeRestored) {
		t.Fatalf("expected ErrMaskedSecretCannotBeRestored, got %v", err)
	}
}
func TestSessionStorageExtraSecretsAreEncryptedMaskedAndPreserved(t *testing.T) {
	cfg := &k8s.SessionConfig{
		HostID:    1,
		Namespace: "ns",
		Checkpoint: &k8s.SessionStorageSpec{Enabled: true, Extra: map[string]string{
			"fs.s3a.secret.key": "extra-secret",
			"endpoint":          "s3.example.com",
		}},
	}
	stored, err := sessionConfigJSONForStorage(context.Background(), cfg)
	if err != nil {
		t.Fatalf("sessionConfigJSONForStorage: %v", err)
	}
	checkpoint := stored["checkpoint"].(map[string]interface{})
	extra := checkpoint["extra"].(map[string]interface{})
	if !strings.HasPrefix(extra["fs.s3a.secret.key"].(string), secretbox.EncryptedPrefix) {
		t.Fatalf("storage extension credential was not encrypted: %+v", extra)
	}
	if extra["endpoint"] != "s3.example.com" {
		t.Fatalf("ordinary storage extension changed: %+v", extra)
	}
	cluster := &Cluster{InfraType: string(infra.TypeK8sSession), Config: ClusterConfig{"kubernetes": stored}}
	if got := cluster.K8sSessionConfig().Checkpoint.Extra["fs.s3a.secret.key"]; got != "extra-secret" {
		t.Fatalf("storage extension credential did not decrypt, got %q", got)
	}
	info := cluster.ToClusterInfo()
	infoExtra := info.Config["kubernetes"].(map[string]interface{})["checkpoint"].(map[string]interface{})["extra"].(map[string]interface{})
	if infoExtra["fs.s3a.secret.key"] != "******" {
		t.Fatalf("storage extension credential was not masked: %+v", infoExtra)
	}
	incoming := ClusterConfig{"kubernetes": map[string]interface{}{
		"host_id":   float64(1),
		"namespace": "ns",
		"checkpoint": map[string]interface{}{
			"enabled": true,
			"extra": map[string]interface{}{
				"fs.s3a.secret.key": "******",
				"endpoint":          "s3.example.com",
			},
		},
	}}
	merged, err := mergeMaskedK8sConfigSecrets(context.Background(), ClusterConfig{"kubernetes": stored}, incoming)
	if err != nil {
		t.Fatalf("merge masked storage extension credential: %v", err)
	}
	mergedCluster := &Cluster{InfraType: string(infra.TypeK8sSession), Config: merged}
	if got := mergedCluster.K8sSessionConfig().Checkpoint.Extra["fs.s3a.secret.key"]; got != "extra-secret" {
		t.Fatalf("masked storage extension credential was not preserved, got %q", got)
	}
}

func TestSessionConfigRejectsInvalidEncryptedSecretInput(t *testing.T) {
	cfg := &k8s.SessionConfig{
		HostID:     1,
		Namespace:  "ns",
		Checkpoint: &k8s.SessionStorageSpec{Enabled: true, SecretKey: secretbox.EncryptedPrefix + "bad"},
	}
	_, err := sessionConfigJSONForStorage(context.Background(), cfg)
	if !errors.Is(err, ErrInvalidEncryptedSecretInput) {
		t.Fatalf("expected ErrInvalidEncryptedSecretInput, got %v", err)
	}
}

func TestSessionConfigRejectsInvalidEncryptedStorageExtraInput(t *testing.T) {
	cfg := &k8s.SessionConfig{
		HostID:    1,
		Namespace: "ns",
		Checkpoint: &k8s.SessionStorageSpec{Enabled: true, Extra: map[string]string{
			"fs.s3a.secret.key": secretbox.EncryptedPrefix + "bad",
		}},
	}
	_, err := sessionConfigJSONForStorage(context.Background(), cfg)
	if !errors.Is(err, ErrInvalidEncryptedSecretInput) {
		t.Fatalf("expected ErrInvalidEncryptedSecretInput, got %v", err)
	}
}

func TestApplicationConfigRejectsInvalidEncryptedSecretInput(t *testing.T) {
	cfg := &k8s.ApplicationTemplateConfig{
		HostID:          1,
		Namespace:       "ns",
		ExtraSecretData: map[string]string{"password": secretbox.EncryptedPrefix + "bad"},
	}
	_, err := applicationConfigJSONForStorage(context.Background(), cfg)
	if !errors.Is(err, ErrInvalidEncryptedSecretInput) {
		t.Fatalf("expected ErrInvalidEncryptedSecretInput, got %v", err)
	}
}

func TestInvalidEncryptedSecretInputMapsToBadRequest(t *testing.T) {
	err := newInvalidEncryptedSecretInputError(context.Background(), "kubernetes.checkpoint.secret_key")
	if got := (&Handler{}).getStatusCodeForError(err); got != 400 {
		t.Fatalf("expected status 400, got %d", got)
	}
}

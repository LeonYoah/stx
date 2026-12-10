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
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/pkg/k8s"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestWriteK8sAppTemplateConfigMapFileRestoresMaskedSecrets(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}})
	svc := setupK8sAppTestService(t, cs)
	res, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:           "masked-config-tpl",
		HostID:         1,
		Namespace:      "app-ns",
		Image:          "apache/seatunnel:3.0.0",
		ServiceAccount: "seatunnel-application",
		ConfigSource:   k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceSTXManaged},
		ManagedFiles: map[string]string{"seatunnel.yaml": `seatunnel:
  engine:
    http:
      enable-http: true
      port: 8080
    checkpoint:
      storage:
        plugin-config:
          fs.s3a.secret.key: configmap-secret
`},
		JavaProxyMode: string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("CreateK8sApplicationTemplate failed: %v", err)
	}
	err = svc.WriteK8sConfigMapFile(ctx, res.Cluster, "seatunnel.yaml", `seatunnel:
  engine:
    http:
      enable-http: true
      port: 18080
    checkpoint:
      storage:
        plugin-config:
          fs.s3a.secret.key: "******"
`, false)
	if err != nil {
		t.Fatalf("WriteK8sConfigMapFile failed: %v", err)
	}
	files, err := svc.ReadK8sConfigMap(ctx, res.Cluster)
	if err != nil {
		t.Fatalf("ReadK8sConfigMap failed: %v", err)
	}
	content := files["seatunnel.yaml"]
	if !strings.Contains(content, "fs.s3a.secret.key: configmap-secret") || strings.Contains(content, "******") {
		t.Fatalf("masked configmap secret was not restored:\n%s", content)
	}
	if !strings.Contains(content, "port: 18080") {
		t.Fatalf("non-secret configmap update missing:\n%s", content)
	}
}

func TestWriteK8sAppTemplateConfigMapFileRejectsUnrestorableSecret(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}})
	svc := setupK8sAppTestService(t, cs)
	res, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:           "missing-secret-tpl",
		HostID:         1,
		Namespace:      "app-ns",
		Image:          "apache/seatunnel:3.0.0",
		ServiceAccount: "seatunnel-application",
		ConfigSource:   k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceSTXManaged},
		ManagedFiles:   map[string]string{"seatunnel.yaml": "seatunnel:\n  engine:\n    backup-count: 1\n"},
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("CreateK8sApplicationTemplate failed: %v", err)
	}
	err = svc.WriteK8sConfigMapFile(ctx, res.Cluster, "seatunnel.yaml", "seatunnel:\n  engine:\n    password: \"******\"\n", false)
	if err == nil || !strings.Contains(err.Error(), "掩码密钥") {
		t.Fatalf("expected localized masked restore error, got %v", err)
	}
}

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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRenderSeatunnelYAMLRuntimeOverrides(t *testing.T) {
	cfg := &SessionConfig{MasterHTTPPort: 8080}
	cfg.Runtime = &SessionRuntimeConfig{}
	cfg.Checkpoint = &SessionStorageSpec{
		Enabled: true, StorageType: "S3", Namespace: "ckpt", Endpoint: "https://s3.example.com", Bucket: "bkt", AccessKey: "ak", SecretKey: "sk",
	}
	out := renderSeatunnelYAML(cfg)
	// enable-http 恒 true：关闭路径已从渲染与类型中移除。
	// enable-http is always true: the disable path is removed from rendering and types.
	assert.Contains(t, out, "enable-http: true")
	// 旁路渲染已移除：event-report-http 只允许由 sync 事件通道 PatchEventReportHTTP 写入。
	// The bypass rendering is removed: event-report-http may only be written by the
	// sync event channel through PatchEventReportHTTP.
	assert.NotContains(t, out, "event-report-http")
	assert.Contains(t, out, "storage.type: s3")
	assert.Contains(t, out, "fs.s3a.endpoint: https://s3.example.com")
	assert.Contains(t, out, "s3.bucket: s3a://bkt")
	assert.Contains(t, out, "fs.s3a.connection.ssl.enabled: true")
	assert.Contains(t, out, "fs.s3a.path.style.access: true")
	assert.Contains(t, out, "namespace: ckpt")
	assert.Contains(t, out, "fs.s3a.access.key: '${STX_CHECKPOINT_STORAGE_ACCESS_KEY}'")
	assert.Contains(t, out, "fs.s3a.secret.key: '${STX_CHECKPOINT_STORAGE_SECRET_KEY}'")
	assert.NotContains(t, out, "fs.s3a.access.key: ak")
	assert.NotContains(t, out, "fs.s3a.secret.key: sk")
}

func TestRenderSeatunnelYAMLDefaultsUnchanged(t *testing.T) {
	cfg := &SessionConfig{MasterHTTPPort: 8080}
	out := renderSeatunnelYAML(cfg)
	assert.Contains(t, out, "enable-http: true")
	assert.NotContains(t, out, "event-report-http")
	assert.Contains(t, out, "fs.defaultFS: file:///tmp/")
}

func TestRenderJVMOptionsWithConfigHeap(t *testing.T) {
	out := renderJVMOptionsWithConfig(&SessionJVMConfig{Xms: "1g", Xmx: "2g", ExtraOptions: []string{"-XX:+UseZGC"}})
	assert.True(t, strings.HasPrefix(out, "-Xms1g -Xmx2g\n"))
	assert.Contains(t, out, "-XX:+UseZGC")
	defaultOut := renderJVMOptions()
	assert.True(t, strings.HasPrefix(defaultOut, "-Xms2g -Xmx2g\n"))
}

func TestRenderIMAPMapStoreYAML(t *testing.T) {
	cfg := &SessionConfig{IMAP: &SessionStorageSpec{Enabled: true, StorageType: "LOCAL_FILE"}}
	out := renderIMAPMapStoreYAML(cfg)
	assert.Contains(t, out, "map-store")
	assert.Contains(t, out, "enabled: true")
	cfg2 := &SessionConfig{IMAP: &SessionStorageSpec{Enabled: false, StorageType: "DISABLED"}}
	out2 := renderIMAPMapStoreYAML(cfg2)
	assert.Contains(t, out2, "enabled: false")
	assert.Empty(t, renderIMAPMapStoreYAML(&SessionConfig{}))
}

func TestSessionConfigFilesHybrid(t *testing.T) {
	cfg := &SessionConfig{MasterHTTPPort: 8080, Namespace: "default", HazelcastPort: 5801, DeploymentMode: "hybrid"}
	files := sessionConfigFiles(cfg, "demo")
	assert.Contains(t, files, "hazelcast.yaml")
	assert.Contains(t, files, "jvm_options")
	assert.NotContains(t, files, "hazelcast-master.yaml")
	keys := sessionConfigMountKeys(cfg)
	assert.Contains(t, keys, "hazelcast.yaml")
	assert.NotContains(t, keys, "hazelcast-master.yaml")
	sep := sessionConfigFiles(&SessionConfig{MasterHTTPPort: 8080, Namespace: "default", HazelcastPort: 5801}, "demo")
	assert.Contains(t, sep, "hazelcast-master.yaml")
}

func TestRenderStorageCredentialsUseSecretEnvironmentReferences(t *testing.T) {
	cfg := &SessionConfig{
		Checkpoint: &SessionStorageSpec{Enabled: true, StorageType: "S3", AccessKey: "checkpoint-ak", SecretKey: "checkpoint-sk"},
		IMAP:       &SessionStorageSpec{Enabled: true, StorageType: "OSS", AccessKey: "imap-ak", SecretKey: "imap-sk"},
	}
	seatunnelYAML := renderSeatunnelYAML(cfg)
	hazelcastYAML := renderIMAPMapStoreYAML(cfg)
	assert.Contains(t, seatunnelYAML, "fs.s3a.access.key: '${STX_CHECKPOINT_STORAGE_ACCESS_KEY}'")
	assert.Contains(t, hazelcastYAML, "fs.oss.accessKeyId: '${STX_IMAP_STORAGE_ACCESS_KEY}'")
	for _, plaintext := range []string{"checkpoint-ak", "checkpoint-sk", "imap-ak", "imap-sk"} {
		assert.NotContains(t, seatunnelYAML, plaintext)
		assert.NotContains(t, hazelcastYAML, plaintext)
	}
}

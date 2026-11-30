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
	"testing"
)

func TestParseSessionConfig_defaultsApplied(t *testing.T) {
	cfg, err := ParseSessionConfig(map[string]interface{}{
		"host_id":   7,
		"image":     "apache/seatunnel:3.1.0",
		"namespace": "seatunnel",
	})
	if err != nil {
		t.Fatalf("ParseSessionConfig error: %v", err)
	}
	if cfg.MasterHTTPPort != 8080 {
		t.Fatalf("expected default master_http_port 8080, got %d", cfg.MasterHTTPPort)
	}
	if cfg.HazelcastPort != 5801 {
		t.Fatalf("expected default hazelcast_port 5801, got %d", cfg.HazelcastPort)
	}
	if cfg.AccessMode != AccessModeInCluster {
		t.Fatalf("expected default access_mode in_cluster, got %q", cfg.AccessMode)
	}
	if cfg.ManagementSource != ManagementSourceAdopted {
		t.Fatalf("expected default management_source adopted, got %q", cfg.ManagementSource)
	}
	if cfg.JavaProxy.Mode != JavaProxyModeManaged {
		t.Fatalf("expected default java_proxy mode managed, got %q", cfg.JavaProxy.Mode)
	}
	if cfg.JavaProxy.Port != 18080 {
		t.Fatalf("expected default proxy port 18080, got %d", cfg.JavaProxy.Port)
	}
	if cfg.MasterWorkloadKind != "StatefulSet" || cfg.WorkerWorkloadKind != "StatefulSet" {
		t.Fatalf("expected StatefulSet defaults, got %q/%q", cfg.MasterWorkloadKind, cfg.WorkerWorkloadKind)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate error: %v", err)
	}
}

func TestParseSessionConfig_nilGivesDefaults(t *testing.T) {
	cfg, err := ParseSessionConfig(nil)
	if err != nil {
		t.Fatalf("ParseSessionConfig nil error: %v", err)
	}
	if cfg.Namespace != "default" {
		t.Fatalf("expected default namespace, got %q", cfg.Namespace)
	}
}

func TestExtractSemverHelpers(t *testing.T) {
	tagCases := map[string]string{
		"3.1.0":             "3.1.0",
		"v3.1.0":            "3.1.0",
		"V3.1.0":            "3.1.0",
		"3.1.0-e2e-upgrade": "3.1.0",
		"v3.1.0-alpine":     "3.1.0",
		"v3.1.0-rc1":        "3.1.0",
		"2.3.13-jdk11":      "2.3.13",
		"3.1.0+build.1":     "3.1.0",
		"latest":            "",
		"prod-202604":       "",
		"3.1":               "",
		"1.2.3.4":           "",
		"v1.2.x":            "",
		"3.1.0-":            "",
		"":                  "",
	}
	for tag, want := range tagCases {
		if got := ExtractSemverFromTag(tag); got != want {
			t.Fatalf("ExtractSemverFromTag(%q) = %q, want %q", tag, got, want)
		}
	}

	imageCases := map[string]string{
		"apache/seatunnel:3.1.0-e2e-upgrade":              "3.1.0",
		"apache/seatunnel:v3.1.0-alpine":                  "3.1.0",
		"registry.example.com:5000/seatunnel:2.3.13-jdk11": "2.3.13",
		"apache/seatunnel:latest":                         "",
		"harbor.corp/seatunnel:prod-202604":               "",
		"apache/seatunnel@sha256:abcdef":                  "",
		"registry.example.com:5000/seatunnel":             "",
		"":                                                "",
	}
	for image, want := range imageCases {
		if got := ExtractSemverFromImage(image); got != want {
			t.Fatalf("ExtractSemverFromImage(%q) = %q, want %q", image, got, want)
		}
	}
}

func TestSessionConfigValidate_portContract(t *testing.T) {
	base := func() *SessionConfig {
		cfg, _ := ParseSessionConfig(map[string]interface{}{
			"host_id": 1,
			"image":   "apache/seatunnel:3.1.0",
		})
		return cfg
	}
	t.Run("hazelcast_port out of range", func(t *testing.T) {
		cfg := base()
		cfg.HazelcastPort = 0
		if err := cfg.Validate(); err == nil {
			t.Fatal("expected error for port 0")
		}
		cfg.HazelcastPort = 65536
		if err := cfg.Validate(); err == nil {
			t.Fatal("expected error for port 65536")
		}
	})
	t.Run("master_http_port out of range", func(t *testing.T) {
		cfg := base()
		cfg.MasterHTTPPort = -1
		if err := cfg.Validate(); err == nil {
			t.Fatal("expected error for negative port")
		}
	})
	t.Run("ports must differ", func(t *testing.T) {
		cfg := base()
		cfg.HazelcastPort = 8080
		cfg.MasterHTTPPort = 8080
		if err := cfg.Validate(); err == nil {
			t.Fatal("expected error for identical ports")
		}
	})
	t.Run("host_id required", func(t *testing.T) {
		cfg := base()
		cfg.HostID = 0
		if err := cfg.Validate(); err == nil {
			t.Fatal("expected error for missing host_id")
		}
	})
	t.Run("image required for stx_deployed but optional for adopted", func(t *testing.T) {
		cfg := base()
		cfg.ManagementSource = ManagementSourceSTXDeployed
		cfg.Image = ""
		if err := cfg.Validate(); err == nil {
			t.Fatal("expected error for empty image in stx_deployed")
		}
		cfg.ManagementSource = ManagementSourceAdopted
		if err := cfg.Validate(); err != nil {
			t.Fatalf("unexpected error for adopted without image: %v", err)
		}
	})
	t.Run("external mode adopted allows NodePort or service lookup and rejects fully empty access", func(t *testing.T) {
		adopted := base()
		adopted.ManagementSource = ManagementSourceAdopted
		adopted.AccessMode = AccessModeExternal
		if err := adopted.Validate(); err == nil {
			t.Fatal("expected error when external adopted cluster has neither external_base_url, master_node_port, nor service name")
		}
		adoptedWithNodePort := base()
		adoptedWithNodePort.ManagementSource = ManagementSourceAdopted
		adoptedWithNodePort.AccessMode = AccessModeExternal
		adoptedWithNodePort.MasterNodePort = 31398
		if err := adoptedWithNodePort.Validate(); err != nil {
			t.Fatalf("unexpected error for adopted external cluster with master_node_port: %v", err)
		}
		adoptedWithService := base()
		adoptedWithService.ManagementSource = ManagementSourceAdopted
		adoptedWithService.AccessMode = AccessModeExternal
		adoptedWithService.MasterServiceName = "e2esess-master"
		if err := adoptedWithService.Validate(); err != nil {
			t.Fatalf("unexpected error for adopted external cluster with master_service_name: %v", err)
		}
		adopted.ExternalBaseURL = "http://127.0.0.1:8080"
		if err := adopted.Validate(); err != nil {
			t.Fatalf("unexpected error for adopted external cluster with url: %v", err)
		}

		deployed := base()
		deployed.ManagementSource = ManagementSourceSTXDeployed
		deployed.AccessMode = AccessModeExternal
		if err := deployed.Validate(); err != nil {
			t.Fatalf("stx_deployed external cluster should allow empty external_base_url (auto NodePort), got: %v", err)
		}
		deployed.MasterNodePort = 8080
		if err := deployed.Validate(); err == nil {
			t.Fatal("expected error for out-of-range master_node_port")
		}
		deployed.MasterNodePort = 30880
		if err := deployed.Validate(); err != nil {
			t.Fatalf("unexpected error for valid master_node_port: %v", err)
		}
	})
	t.Run("rejects deprecated apiserver_proxy mode", func(t *testing.T) {
		cfg := base()
		cfg.AccessMode = AccessMode("apiserver_proxy")
		if err := cfg.Validate(); err == nil {
			t.Fatal("expected error for unsupported apiserver_proxy access_mode")
		}
	})
	t.Run("bad management source", func(t *testing.T) {
		cfg := base()
		cfg.ManagementSource = "bogus"
		if err := cfg.Validate(); err == nil {
			t.Fatal("expected error for bad management_source")
		}
	})
	t.Run("bad proxy mode", func(t *testing.T) {
		cfg := base()
		cfg.JavaProxy.Mode = "bogus"
		if err := cfg.Validate(); err == nil {
			t.Fatal("expected error for bad java_proxy mode")
		}
	})
}

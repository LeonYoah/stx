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

package installer

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

type ownedPortsResolverStub struct {
	ports []ClusterOwnedPort
	calls int
}

func (r *ownedPortsResolverStub) ResolveClusterHostOwnedPorts(_ context.Context, _ uint, _ uint, _ string) ([]ClusterOwnedPort, error) {
	r.calls++
	return r.ports, nil
}

type portPrecheckAgent struct {
	AgentManager
	listeningPorts map[int]bool
	ownedPorts     map[string]bool
	portParams     []map[string]string
}

func (a *portPrecheckAgent) SendCommand(_ context.Context, _ string, commandType string, params map[string]string) (bool, string, error) {
	switch commandType {
	case "check_port":
		copied := make(map[string]string, len(params))
		for k, v := range params {
			copied[k] = v
		}
		a.portParams = append(a.portParams, copied)
		portStr := params["port"]
		var port int
		_ = json.Unmarshal([]byte(portStr), &port)
		if !a.listeningPorts[port] {
			return false, `{"success":false,"message":"not listening"}`, nil
		}
		details := map[string]string{"port": portStr}
		key := portStr + "|" + params["owned_kind"] + "|" + params["install_dir"] + "|" + params["role"]
		if a.ownedPorts[key] {
			details["owned_by_install_dir"] = "true"
		}
		payload, _ := json.Marshal(map[string]any{
			"success": true,
			"message": "listening",
			"details": details,
		})
		return true, string(payload), nil
	case "check_path_ready", "check_directory":
		return true, `{"success":true,"message":"Directory exists and is writable"}`, nil
	case "check_java":
		return true, `{"success":true,"message":"java","details":{"installed_version":"11","java_home_source":"detected"}}`, nil
	}
	return false, "", nil
}

func portsItemOf(t *testing.T, result *PrecheckResult) PrecheckItem {
	t.Helper()
	for _, item := range result.Items {
		if item.Name == "ports" {
			return item
		}
	}
	t.Fatalf("ports item missing: %+v", result.Items)
	return PrecheckItem{}
}

func newPortPrecheckService(t *testing.T, agent AgentManager, resolver ClusterHostOwnedPortsResolver) *Service {
	t.Helper()
	now := time.Now()
	service := NewService(t.TempDir(), agent)
	service.SetHostProvider(&javaPrecheckHostProvider{
		host: &HostInfo{ID: 10, Name: "node-a", AgentID: "agent-a", AgentStatus: "installed", LastSeen: &now},
	})
	service.SetClusterHostOwnedPortsResolver(resolver)
	return service
}

func TestRunPrecheckAllowsSelfOwnedClusterPorts(t *testing.T) {
	agent := &portPrecheckAgent{
		listeningPorts: map[int]bool{5801: true, 8080: true, 18080: true},
		ownedPorts: map[string]bool{
			"5801|seatunnel|/opt/seatunnel-2.3.13|master": true,
			"8080|seatunnel|/opt/seatunnel-2.3.13|master": true,
			"18080|java_proxy|/opt/seatunnel-2.3.13|":     true,
		},
	}
	resolver := &ownedPortsResolverStub{
		ports: []ClusterOwnedPort{
			{Port: 5801, Kind: OwnedPortKindSeaTunnel, Role: "master", InstallDir: "/opt/seatunnel-2.3.13"},
			{Port: 8080, Kind: OwnedPortKindSeaTunnel, Role: "master", InstallDir: "/opt/seatunnel-2.3.13"},
			{Port: 18080, Kind: OwnedPortKindJavaProxy, InstallDir: "/opt/seatunnel-2.3.13"},
		},
	}

	result, err := newPortPrecheckService(t, agent, resolver).RunPrecheck(context.Background(), 10, &PrecheckRequest{
		ClusterID:  99,
		InstallDir: "/opt/seatunnel-2.3.13",
		Ports:      []int{5801, 8080, 18080},
	})
	if err != nil {
		t.Fatalf("RunPrecheck: %v", err)
	}
	item := portsItemOf(t, result)
	if item.Status != CheckStatusPassed || result.OverallStatus == CheckStatusFailed {
		t.Fatalf("expected passed ports item, got status=%s overall=%s msg=%s", item.Status, result.OverallStatus, item.Message)
	}
	if !reflect.DeepEqual(item.Details["owned_ports"], []int{5801, 8080, 18080}) {
		t.Fatalf("unexpected owned_ports: %#v", item.Details["owned_ports"])
	}
	if !reflect.DeepEqual(item.Details["unavailable_ports"], []int{}) {
		t.Fatalf("unexpected unavailable_ports: %#v", item.Details["unavailable_ports"])
	}
}

func TestRunPrecheckBlocksForeignOrUnownedPortsOnRetry(t *testing.T) {
	agent := &portPrecheckAgent{
		listeningPorts: map[int]bool{5801: true, 8080: true, 5901: true},
		ownedPorts: map[string]bool{
			"5801|seatunnel|/opt/seatunnel-2.3.13|master": true,
		},
	}
	resolver := &ownedPortsResolverStub{
		ports: []ClusterOwnedPort{
			{Port: 5801, Kind: OwnedPortKindSeaTunnel, Role: "master", InstallDir: "/opt/seatunnel-2.3.13"},
			{Port: 8080, Kind: OwnedPortKindSeaTunnel, Role: "master", InstallDir: "/opt/seatunnel-2.3.13"},
		},
	}

	result, err := newPortPrecheckService(t, agent, resolver).RunPrecheck(context.Background(), 10, &PrecheckRequest{
		ClusterID:  99,
		InstallDir: "/opt/seatunnel-2.3.13",
		Ports:      []int{5801, 8080, 5901},
	})
	if err != nil {
		t.Fatalf("RunPrecheck: %v", err)
	}
	item := portsItemOf(t, result)
	if item.Status != CheckStatusFailed || result.OverallStatus != CheckStatusFailed {
		t.Fatalf("expected failed precheck for foreign/new occupied ports, got status=%s overall=%s", item.Status, result.OverallStatus)
	}
	if !reflect.DeepEqual(item.Details["owned_ports"], []int{5801}) {
		t.Fatalf("unexpected owned_ports: %#v", item.Details["owned_ports"])
	}
	if !reflect.DeepEqual(item.Details["unavailable_ports"], []int{8080, 5901}) {
		t.Fatalf("unexpected unavailable_ports: %#v", item.Details["unavailable_ports"])
	}
}

func TestRunPrecheckDoesNotAllowListeningPortWithoutClusterID(t *testing.T) {
	agent := &portPrecheckAgent{
		listeningPorts: map[int]bool{5801: true},
		ownedPorts: map[string]bool{
			"5801|seatunnel|/opt/seatunnel-2.3.13|master": true,
		},
	}
	resolver := &ownedPortsResolverStub{
		ports: []ClusterOwnedPort{
			{Port: 5801, Kind: OwnedPortKindSeaTunnel, Role: "master", InstallDir: "/opt/seatunnel-2.3.13"},
		},
	}

	result, err := newPortPrecheckService(t, agent, resolver).RunPrecheck(context.Background(), 10, &PrecheckRequest{
		InstallDir: "/opt/seatunnel-2.3.13",
		Ports:      []int{5801},
	})
	if err != nil {
		t.Fatalf("RunPrecheck: %v", err)
	}
	if resolver.calls != 0 {
		t.Fatalf("expected resolver not to be called when cluster_id=0, got %d calls", resolver.calls)
	}
	item := portsItemOf(t, result)
	if item.Status != CheckStatusFailed || result.OverallStatus != CheckStatusFailed {
		t.Fatalf("expected failed precheck without cluster_id, got status=%s overall=%s", item.Status, result.OverallStatus)
	}
}

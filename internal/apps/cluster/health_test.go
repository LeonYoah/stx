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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"

	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

type healthHostProvider struct{}

func (healthHostProvider) GetHostByID(_ context.Context, id uint) (*HostInfo, error) {
	return &HostInfo{ID: id, AgentID: fmt.Sprintf("agent-%d", id)}, nil
}

type healthMemberSender struct {
	counts map[string]int
	calls  int
}

func (s *healthMemberSender) SendCommand(_ context.Context, agentID, commandType string, _ map[string]string) (bool, string, error) {
	s.calls++
	if commandType != "check_cluster_members" {
		return false, "unexpected", nil
	}
	count := s.counts[agentID]
	if count == 0 {
		return false, `{"success":false,"message":"unsupported sub_command"}`, nil
	}
	return true, fmt.Sprintf(`{"success":true,"details":{"member_count":"%d"}}`, count), nil
}

func healthTestCluster(status ClusterStatus, ids ...uint) (*Cluster, *ClusterStatusInfo) {
	cluster := &Cluster{ID: 1, Status: status}
	info := &ClusterStatusInfo{ClusterID: 1, TotalNodes: len(ids)}
	for _, id := range ids {
		cluster.Nodes = append(cluster.Nodes, ClusterNode{ID: id, HostID: id, HazelcastPort: 5801})
		info.Nodes = append(info.Nodes, &NodeStatusInfo{NodeID: id, HostID: id, HostName: fmt.Sprintf("n%d", id), IsOnline: true, Status: NodeStatusRunning})
	}
	return cluster, info
}

func newHealthTestService(sender AgentCommandSender) *Service {
	s := &Service{hostProvider: healthHostProvider{}}
	if sender != nil {
		s.agentSender = sender
	}
	return s
}

func TestEvaluateClusterHealth_AllRunningAndAgreeingIsHealthy(t *testing.T) {
	sender := &healthMemberSender{counts: map[string]int{"agent-1": 3, "agent-2": 3, "agent-3": 3}}
	cluster, info := healthTestCluster(ClusterStatusRunning, 1, 2, 3)
	newHealthTestService(sender).evaluateClusterHealth(context.Background(), cluster, info)
	if info.HealthStatus != HealthStatusHealthy || len(info.HealthReasons) != 0 || info.RunningNodes != 3 {
		t.Fatalf("expected healthy, got %s %v running=%d", info.HealthStatus, info.HealthReasons, info.RunningNodes)
	}
	if info.Nodes[0].MemberCount == nil || *info.Nodes[0].MemberCount != 3 {
		t.Fatalf("expected member count to be exposed, got %+v", info.Nodes[0].MemberCount)
	}
}

func TestEvaluateClusterHealth_StoppedProcessOnOnlineHostIsUnhealthy(t *testing.T) {
	cluster, info := healthTestCluster(ClusterStatusRunning, 1, 2, 3)
	info.Nodes[1].Status = NodeStatusStopped
	newHealthTestService(nil).evaluateClusterHealth(context.Background(), cluster, info)
	if info.HealthStatus != HealthStatusUnhealthy {
		t.Fatalf("expected unhealthy, got %s", info.HealthStatus)
	}
	if len(info.HealthReasons) != 1 || !strings.Contains(info.HealthReasons[0], "n2") {
		t.Fatalf("expected one reason naming n2, got %v", info.HealthReasons)
	}
	if len(info.HealthReasonDetails) != 1 ||
		info.HealthReasonDetails[0].Code != ClusterHealthReasonProcessNotRunning ||
		info.HealthReasonDetails[0].Status != string(NodeStatusStopped) {
		t.Fatalf("expected process_not_running detail, got %+v", info.HealthReasonDetails)
	}
}

func TestEvaluateClusterHealth_SplitMembersIsUnhealthy(t *testing.T) {
	sender := &healthMemberSender{counts: map[string]int{"agent-1": 2, "agent-2": 2, "agent-3": 1}}
	cluster, info := healthTestCluster(ClusterStatusRunning, 1, 2, 3)
	newHealthTestService(sender).evaluateClusterHealth(context.Background(), cluster, info)
	if info.HealthStatus != HealthStatusUnhealthy || len(info.HealthReasons) != 3 {
		t.Fatalf("expected 3 split-brain reasons, got %s %v", info.HealthStatus, info.HealthReasons)
	}
	for i, detail := range info.HealthReasonDetails {
		if detail.Code != ClusterHealthReasonMemberSplitBrain ||
			detail.ExpectedMembers != 3 || detail.ObservedMembers != []int{2, 2, 1}[i] {
			t.Fatalf("expected member_split_brain detail at %d, got %+v", i, detail)
		}
	}
}

func TestEvaluateClusterHealth_UnknownMemberCountDoesNotAlarm(t *testing.T) {
	sender := &healthMemberSender{counts: map[string]int{}}
	cluster, info := healthTestCluster(ClusterStatusRunning, 1, 2)
	svc := newHealthTestService(sender)
	svc.evaluateClusterHealth(context.Background(), cluster, info)
	if info.HealthStatus != HealthStatusHealthy {
		t.Fatalf("unknown member counts must not mark unhealthy, got %s %v", info.HealthStatus, info.HealthReasons)
	}
	calls := sender.calls
	_, info = healthTestCluster(ClusterStatusRunning, 1, 2)
	svc.evaluateClusterHealth(context.Background(), cluster, info)
	if sender.calls != calls {
		t.Fatalf("expected cached probes, calls %d -> %d", calls, sender.calls)
	}
}

func TestEvaluateClusterHealth_StoppedClusterDoesNotRequireProcesses(t *testing.T) {
	cluster, info := healthTestCluster(ClusterStatusStopped, 1, 2)
	for _, node := range info.Nodes {
		node.Status = NodeStatusStopped
	}
	newHealthTestService(nil).evaluateClusterHealth(context.Background(), cluster, info)
	if info.HealthStatus != HealthStatusHealthy {
		t.Fatalf("a stopped cluster with online hosts should not be unhealthy, got %s %v", info.HealthStatus, info.HealthReasons)
	}

	info.Nodes[0].IsOnline = false
	newHealthTestService(nil).evaluateClusterHealth(context.Background(), cluster, info)
	if info.HealthStatus != HealthStatusUnhealthy {
		t.Fatalf("an offline host is always unhealthy, got %s", info.HealthStatus)
	}
}

type healthEngineSender struct {
	payloads    map[string]string
	engineCalls int
}

func (s *healthEngineSender) SendCommand(_ context.Context, agentID, commandType string, _ map[string]string) (bool, string, error) {
	if commandType != "check_engine_health" {
		return false, "unexpected", nil
	}
	s.engineCalls++
	payload := s.payloads[agentID]
	if payload == "" {
		return false, `{"success":false,"message":"unsupported sub_command"}`, nil
	}
	return true, payload, nil
}

func TestEvaluateClusterHealth_EngineNotReadyIsUnhealthy(t *testing.T) {
	sender := &healthEngineSender{payloads: map[string]string{
		"agent-1": `{"success":false,"details":{"known":"true","healthy":"false","reason":"coordinatorService is null"}}`,
	}}
	cluster, info := healthTestCluster(ClusterStatusRunning, 1)
	cluster.Nodes[0].Role = NodeRoleMasterWorker
	cluster.Version = "3.0.0"
	cluster.Config = ClusterConfig{"runtime": map[string]any{"enable_http": true}}
	cluster.Nodes[0].APIPort = 28080
	cluster.Nodes[0].HazelcastPort = 15801
	newHealthTestService(sender).evaluateClusterHealth(context.Background(), cluster, info)
	if info.HealthStatus != HealthStatusUnhealthy {
		t.Fatalf("expected unhealthy, got %s %v", info.HealthStatus, info.HealthReasons)
	}
	if len(info.HealthReasons) != 1 || !strings.Contains(info.HealthReasons[0], "coordinatorService is null") {
		t.Fatalf("expected engine reason, got %v", info.HealthReasons)
	}
	if len(info.HealthReasonDetails) != 1 ||
		info.HealthReasonDetails[0].Code != ClusterHealthReasonEngineNotReady ||
		info.HealthReasonDetails[0].Detail != "coordinatorService is null" ||
		info.HealthReasonDetails[0].NodeID != cluster.Nodes[0].ID ||
		info.HealthReasonDetails[0].MetricsPort != 28080 || info.HealthReasonDetails[0].MetricsPath != "/metrics" {
		t.Fatalf("expected engine_not_ready detail, got %+v", info.HealthReasonDetails)
	}
}

func TestEvaluateClusterHealth_EngineHealthyStaysHealthy(t *testing.T) {
	sender := &healthEngineSender{payloads: map[string]string{
		"agent-1": `{"success":true,"details":{"known":"true","healthy":"true"}}`,
	}}
	cluster, info := healthTestCluster(ClusterStatusRunning, 1)
	cluster.Nodes[0].Role = NodeRoleMasterWorker
	newHealthTestService(sender).evaluateClusterHealth(context.Background(), cluster, info)
	if info.HealthStatus != HealthStatusHealthy || len(info.HealthReasons) != 0 {
		t.Fatalf("expected healthy, got %s %v", info.HealthStatus, info.HealthReasons)
	}
}

func TestEvaluateClusterHealth_UnknownEngineStateDoesNotAlarm(t *testing.T) {
	sender := &healthEngineSender{payloads: map[string]string{
		"agent-1": `{"success":false,"details":{"known":"false","healthy":"false","reason":"connection refused"}}`,
	}}
	cluster, info := healthTestCluster(ClusterStatusRunning, 1, 2)
	cluster.Nodes[0].Role = NodeRoleMasterWorker
	cluster.Nodes[1].Role = NodeRoleWorker
	svc := newHealthTestService(sender)
	svc.evaluateClusterHealth(context.Background(), cluster, info)
	if info.HealthStatus != HealthStatusHealthy {
		t.Fatalf("unknown engine state must not mark unhealthy, got %s %v", info.HealthStatus, info.HealthReasons)
	}
	if sender.engineCalls != 1 {
		t.Fatalf("worker-only node must not be probed, got %d calls", sender.engineCalls)
	}
	_, info = healthTestCluster(ClusterStatusRunning, 1, 2)
	svc.evaluateClusterHealth(context.Background(), cluster, info)
	if sender.engineCalls != 1 {
		t.Fatalf("expected cached probe, calls %d -> %d", 1, sender.engineCalls)
	}
}

func TestEvaluateClusterHealth_HealthReasonDetailsAligned(t *testing.T) {
	sender := &healthMemberSender{counts: map[string]int{"agent-2": 1}}
	cluster, info := healthTestCluster(ClusterStatusRunning, 1, 2, 3, 4)
	info.Nodes[0].IsOnline = false
	info.Nodes[3].Status = NodeStatusStopped
	newHealthTestService(sender).evaluateClusterHealth(context.Background(), cluster, info)

	if info.HealthStatus != HealthStatusUnhealthy {
		t.Fatalf("expected unhealthy, got %s", info.HealthStatus)
	}
	if len(info.HealthReasonDetails) != len(info.HealthReasons) {
		t.Fatalf("details must align 1:1 with reasons, got %d details vs %d reasons",
			len(info.HealthReasonDetails), len(info.HealthReasons))
	}
	wantCodes := []ClusterHealthReasonCode{
		ClusterHealthReasonNodeOffline,
		ClusterHealthReasonProcessNotRunning,
		ClusterHealthReasonMemberSplitBrain,
	}
	gotCodes := make([]ClusterHealthReasonCode, 0, len(info.HealthReasonDetails))
	for _, detail := range info.HealthReasonDetails {
		gotCodes = append(gotCodes, detail.Code)
	}
	for i, want := range wantCodes {
		if i >= len(gotCodes) || gotCodes[i] != want {
			t.Fatalf("expected codes %v, got %v", wantCodes, gotCodes)
		}
	}
}

func TestParseMemberCount(t *testing.T) {
	if n, ok := parseMemberCount(`{"details":{"member_count":"3"}}`); !ok || n != 3 {
		t.Fatalf("got %d %v", n, ok)
	}
	for _, raw := range []string{"", "not json", `{"details":{}}`, `{"details":{"member_count":"0"}}`} {
		if _, ok := parseMemberCount(raw); ok {
			t.Fatalf("expected unknown for %q", raw)
		}
	}
}

func TestEvaluateClusterHealth_MemberGraceSuppressesSplitBrain(t *testing.T) {
	sender := &healthMemberSender{counts: map[string]int{"agent-1": 1, "agent-2": 1, "agent-3": 1}}
	svc := newHealthTestService(sender)
	svc.beginMemberGrace(1)

	cluster, info := healthTestCluster(ClusterStatusRunning, 1, 2, 3)
	svc.evaluateClusterHealth(context.Background(), cluster, info)
	if info.HealthStatus != HealthStatusHealthy || len(info.HealthReasons) != 0 {
		t.Fatalf("grace window must suppress split-brain alarms, got %s %v", info.HealthStatus, info.HealthReasons)
	}

	svc.memberGraceUntil.Store(uint(1), time.Now().Add(-time.Second))
	svc.memberProbes = memberProbeCache{}
	_, info = healthTestCluster(ClusterStatusRunning, 1, 2, 3)
	svc.evaluateClusterHealth(context.Background(), cluster, info)
	if info.HealthStatus != HealthStatusUnhealthy || len(info.HealthReasons) != 3 {
		t.Fatalf("expired grace must report split brain again, got %s %v", info.HealthStatus, info.HealthReasons)
	}
}

func TestEvaluateK8sClusterHealth_NonRunningZeroPodsAndServiceFallback(t *testing.T) {
	var overviewPaths []string
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		overviewPaths = append(overviewPaths, r.URL.Path)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"projectVersion":"3.1.0"}`))
	}))
	defer apiServer.Close()

	newK8sSvc := func(pods ...*corev1.Pod) *Service {
		objs := make([]*corev1.Pod, 0, len(pods))
		objs = append(objs, pods...)
		client := fake.NewSimpleClientset()
		for _, p := range objs {
			_, _ = client.CoreV1().Pods(p.Namespace).Create(context.Background(), p, metav1.CreateOptions{})
		}
		mgr := k8s.NewClientManagerWithFactory(
			func(_ context.Context, _ uint) (*k8s.Credentials, error) {
				return &k8s.Credentials{
					AuthMode: k8s.AuthModeToken,
					APIURL:   apiServer.URL,
					Token:    "test-token",
				}, nil
			},
			func(_ *rest.Config) (kubernetes.Interface, error) {
				return client, nil
			},
		)
		return &Service{k8sManager: mgr}
	}

	makeCluster := func(status ClusterStatus, masterReplicas, workerReplicas int) *Cluster {
		return &Cluster{
			ID:          7,
			ClusterCode: "demo",
			Status:      status,
			InfraType:   string(infra.TypeK8sSession),
			Config: ClusterConfig{
				"kubernetes": map[string]interface{}{
					"host_id":              1,
					"namespace":            "seatunnel",
					"access_mode":          "external",
					"external_base_url":    apiServer.URL,
					"cluster_service_name": "adopted-svc",
					"master_http_port":     8080,
					"master_replicas":      masterReplicas,
					"worker_replicas":      workerReplicas,
					"label_selector":       "app=seatunnel",
				},
			},
		}
	}

	infoCreated := &ClusterStatusInfo{ClusterID: 7}
	newK8sSvc().evaluateClusterHealth(context.Background(), makeCluster(ClusterStatusCreated, 1, 2), infoCreated)
	if infoCreated.HealthStatus != HealthStatusUnknown {
		t.Fatalf("created k8s cluster with 0 pods must be unknown, got %s %v", infoCreated.HealthStatus, infoCreated.HealthReasons)
	}

	infoZero := &ClusterStatusInfo{ClusterID: 7}
	newK8sSvc().evaluateClusterHealth(context.Background(), makeCluster(ClusterStatusRunning, 1, 2), infoZero)
	if infoZero.HealthStatus != HealthStatusUnhealthy || len(infoZero.HealthReasonDetails) != 1 ||
		infoZero.HealthReasonDetails[0].Code != ClusterHealthReasonK8sPodsNotReady || infoZero.HealthReasonDetails[0].Status != "0/3" {
		t.Fatalf("running k8s cluster with 0 pods must be unhealthy (k8s_pods_not_ready 0/3), got %s %+v", infoZero.HealthStatus, infoZero.HealthReasonDetails)
	}

	startingPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "seatunnel-master-0",
			Namespace: "seatunnel",
			Labels:    map[string]string{"app": "seatunnel"},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodPending,
			ContainerStatuses: []corev1.ContainerStatus{
				{
					Name: "master",
					State: corev1.ContainerState{
						Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"},
					},
				},
			},
		},
	}
	infoStarting := &ClusterStatusInfo{ClusterID: 7}
	newK8sSvc(startingPod).evaluateClusterHealth(context.Background(), makeCluster(ClusterStatusDeploying, 1, 2), infoStarting)
	if infoStarting.HealthStatus != HealthStatusUnknown || len(infoStarting.HealthReasonDetails) != 1 ||
		infoStarting.HealthReasonDetails[0].Code != ClusterHealthReasonK8sPodsStarting || infoStarting.HealthReasonDetails[0].Status != "0/3" {
		t.Fatalf("deploying k8s cluster with ContainerCreating must be unknown/k8s_pods_starting, got %s %+v", infoStarting.HealthStatus, infoStarting.HealthReasonDetails)
	}

	brokenPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "seatunnel-master-0",
			Namespace: "seatunnel",
			Labels:    map[string]string{"app": "seatunnel"},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodPending,
			ContainerStatuses: []corev1.ContainerStatus{
				{
					Name: "master",
					State: corev1.ContainerState{
						Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"},
					},
				},
			},
		},
	}
	infoBroken := &ClusterStatusInfo{ClusterID: 7}
	newK8sSvc(brokenPod).evaluateClusterHealth(context.Background(), makeCluster(ClusterStatusDeploying, 1, 2), infoBroken)
	if infoBroken.HealthStatus != HealthStatusUnhealthy || len(infoBroken.HealthReasonDetails) != 1 ||
		infoBroken.HealthReasonDetails[0].Code != ClusterHealthReasonK8sBootFailed {
		t.Fatalf("deploying k8s cluster with ImagePullBackOff must be unhealthy/k8s_boot_failed, got %s %+v", infoBroken.HealthStatus, infoBroken.HealthReasonDetails)
	}

	readyPod := func(name string) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: "seatunnel",
				Labels:    map[string]string{"app": "seatunnel"},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodRunning,
				Conditions: []corev1.PodCondition{
					{Type: corev1.PodReady, Status: corev1.ConditionTrue},
				},
			},
		}
	}
	infoHealthy := &ClusterStatusInfo{ClusterID: 7}
	newK8sSvc(readyPod("seatunnel-master-0"), readyPod("seatunnel-worker-0")).
		evaluateClusterHealth(context.Background(), makeCluster(ClusterStatusRunning, 1, 1), infoHealthy)
	if infoHealthy.HealthStatus != HealthStatusHealthy || infoHealthy.RunningNodes != 2 {
		t.Fatalf("expected healthy with 2 ready pods, got %s running=%d reasons=%v", infoHealthy.HealthStatus, infoHealthy.RunningNodes, infoHealthy.HealthReasons)
	}
	wantPath := "/overview"
	if len(overviewPaths) != 1 || overviewPaths[0] != wantPath {
		t.Fatalf("expected /overview probe via external base url %q, got %v", wantPath, overviewPaths)
	}
}

func TestEvaluateK8sClusterHealth_UsesLiveWorkloadReplicas(t *testing.T) {
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"projectVersion":"3.1.0"}`))
	}))
	defer apiServer.Close()

	ctx := context.Background()
	client := fake.NewSimpleClientset()
	one := int32(1)
	for _, name := range []string{"demo-master", "demo-worker"} {
		sts := &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "seatunnel"},
			Spec:       appsv1.StatefulSetSpec{Replicas: &one},
		}
		if _, err := client.AppsV1().StatefulSets("seatunnel").Create(ctx, sts, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	readyPod := func(name string) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: "seatunnel",
				Labels:    map[string]string{"app": "seatunnel"},
			},
			Status: corev1.PodStatus{
				Phase:      corev1.PodRunning,
				Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			},
		}
	}
	for _, name := range []string{"demo-master-0", "demo-worker-0"} {
		if _, err := client.CoreV1().Pods("seatunnel").Create(ctx, readyPod(name), metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	mgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: apiServer.URL, Token: "test-token"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return client, nil
		},
	)
	svc := &Service{k8sManager: mgr}

	cluster := &Cluster{
		ID:          9,
		ClusterCode: "demo",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              1,
				"namespace":            "seatunnel",
				"access_mode":          "external",
				"external_base_url":    apiServer.URL,
				"cluster_service_name": "demo",
				"master_http_port":     8080,
				"master_replicas":      1,
				"worker_replicas":      2,
				"label_selector":       "app=seatunnel",
				"master_workload_name": "demo-master",
				"worker_workload_name": "demo-worker",
			},
		},
	}
	info := &ClusterStatusInfo{ClusterID: 9}
	svc.evaluateClusterHealth(ctx, cluster, info)
	if info.HealthStatus != HealthStatusHealthy {
		t.Fatalf("scaled-down cluster with all live pods ready must be healthy, got %s %v", info.HealthStatus, info.HealthReasons)
	}
}

func TestScaleK8sComponentPersistsReplicas(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	three := int32(3)
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-worker", Namespace: "seatunnel"},
		Spec:       appsv1.StatefulSetSpec{Replicas: &three},
	}
	if _, err := client.AppsV1().StatefulSets("seatunnel").Create(ctx, sts, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	mgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://unused", Token: "test-token"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return client, nil
		},
	)

	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	repo := NewRepository(db)
	svc := &Service{k8sManager: mgr, repo: repo}

	cluster := &Cluster{
		Name:        "scale-persist",
		ClusterCode: "demo",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              1,
				"namespace":            "seatunnel",
				"access_mode":          "in_cluster",
				"management_source":    "stx_deployed",
				"image":                "apache/seatunnel:3.1.0",
				"master_replicas":      1,
				"worker_replicas":      3,
				"master_workload_name": "demo-master",
				"worker_workload_name": "demo-worker",
			},
		},
	}
	if err := repo.Create(ctx, cluster); err != nil {
		t.Fatalf("create cluster: %v", err)
	}

	if err := svc.ScaleK8sComponent(ctx, cluster, "worker", 1); err != nil {
		t.Fatalf("scale: %v", err)
	}
	reloaded, err := repo.GetByID(ctx, cluster.ID, false)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	cfg := reloaded.K8sSessionConfig()
	if cfg == nil {
		t.Fatal("missing k8s session config after scale")
	}
	if cfg.WorkerReplicas != 1 {
		t.Fatalf("persisted worker replicas must be 1 after downscale, got %d", cfg.WorkerReplicas)
	}
	if cfg.MasterReplicas != 1 {
		t.Fatalf("master replicas must stay 1, got %d", cfg.MasterReplicas)
	}
}

func TestEvaluateK8sClusterHealth_NodeCounts(t *testing.T) {
	client := fake.NewSimpleClientset()
	mgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://unused", Token: "t"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return client, nil
		},
	)
	svc := &Service{k8sManager: mgr}
	cluster := &Cluster{
		ID:          9,
		ClusterCode: "demo",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":           1,
				"namespace":         "seatunnel",
				"access_mode":       "in_cluster",
				"management_source": "stx_deployed",
				"master_replicas":   1,
				"worker_replicas":   2,
			},
		},
	}
	info := &ClusterStatusInfo{}
	svc.evaluateK8sClusterHealth(context.Background(), cluster, info)
	if info.TotalNodes != 3 {
		t.Fatalf("TotalNodes = %d, want 3", info.TotalNodes)
	}
	if info.OnlineNodes != info.RunningNodes {
		t.Fatalf("OnlineNodes = %d must equal RunningNodes = %d", info.OnlineNodes, info.RunningNodes)
	}
	if info.OfflineNodes != info.TotalNodes-info.OnlineNodes {
		t.Fatalf("OfflineNodes = %d inconsistent with total %d online %d", info.OfflineNodes, info.TotalNodes, info.OnlineNodes)
	}
	cluster.Status = ClusterStatusStopped
	info2 := &ClusterStatusInfo{}
	svc.evaluateK8sClusterHealth(context.Background(), cluster, info2)
	if info2.TotalNodes != 3 {
		t.Fatalf("stopped TotalNodes = %d, want 3", info2.TotalNodes)
	}
}

func TestEvaluateK8sClusterHealth_PopulatesStatusNodes(t *testing.T) {
	ctx := context.Background()
	pods := []corev1.Pod{
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "demo-master-0",
				Namespace: "seatunnel",
				Labels:    map[string]string{"app": "seatunnel"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "demo-master"},
				},
			},
			Status: corev1.PodStatus{
				Phase:      corev1.PodRunning,
				PodIP:      "10.244.0.10",
				Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "demo-worker-0",
				Namespace: "seatunnel",
				Labels:    map[string]string{"app": "seatunnel"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "demo-worker"},
				},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodRunning,
				PodIP: "10.244.0.11",
				ContainerStatuses: []corev1.ContainerStatus{
					{
						Name:  "seatunnel",
						State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
					},
				},
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "demo-worker-1",
				Namespace: "seatunnel",
				Labels:    map[string]string{"app": "seatunnel"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "demo-worker"},
				},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodPending,
				ContainerStatuses: []corev1.ContainerStatus{
					{
						Name:  "seatunnel",
						State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}},
					},
				},
			},
		},
	}

	client := fake.NewSimpleClientset(&pods[0], &pods[1], &pods[2])
	mgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://unused", Token: "t"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return client, nil
		},
	)
	svc := &Service{k8sManager: mgr}
	clusterObj := &Cluster{
		ID:          14,
		ClusterCode: "demo",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              15,
				"namespace":            "seatunnel",
				"access_mode":          "in_cluster",
				"management_source":    "stx_deployed",
				"master_replicas":      1,
				"worker_replicas":      2,
				"master_workload_name": "demo-master",
				"worker_workload_name": "demo-worker",
				"label_selector":       "app=seatunnel",
			},
		},
	}

	info := &ClusterStatusInfo{ClusterID: 14}
	svc.evaluateK8sClusterHealth(ctx, clusterObj, info)
	if len(info.Nodes) != 3 {
		t.Fatalf("expected 3 nodes in statusInfo.Nodes, got %d", len(info.Nodes))
	}

	byName := make(map[string]*NodeStatusInfo, len(info.Nodes))
	for _, n := range info.Nodes {
		byName[n.HostName] = n
	}

	master := byName["demo-master-0"]
	if master == nil || master.HostID != 15 || master.HostIP != "10.244.0.10" || master.Role != NodeRoleMaster || !master.IsOnline || master.Status != NodeStatusRunning || master.WaitingReason != "" {
		t.Fatalf("unexpected master node projection: %#v", master)
	}
	worker0 := byName["demo-worker-0"]
	if worker0 == nil || worker0.HostID != 15 || worker0.HostIP != "10.244.0.11" || worker0.Role != NodeRoleWorker || worker0.IsOnline || worker0.Status != NodeStatusError || worker0.WaitingReason != "CrashLoopBackOff" {
		t.Fatalf("unexpected worker-0 node projection: %#v", worker0)
	}
	worker1 := byName["demo-worker-1"]
	if worker1 == nil || worker1.Role != NodeRoleWorker || worker1.IsOnline || worker1.Status != NodeStatusPending || worker1.WaitingReason != "ContainerCreating" {
		t.Fatalf("unexpected worker-1 node projection: %#v", worker1)
	}

	hybridPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "hyb-hybrid-0",
			Namespace: "seatunnel",
			Labels:    map[string]string{"app": "seatunnel-hybrid", k8s.LabelComponentKey: "hybrid"},
			OwnerReferences: []metav1.OwnerReference{
				{Kind: "StatefulSet", Name: "hyb-hybrid"},
			},
		},
		Status: corev1.PodStatus{
			Phase:      corev1.PodRunning,
			PodIP:      "10.244.0.20",
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
		},
	}
	hybridClient := fake.NewSimpleClientset(hybridPod)
	hybridMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://unused", Token: "t"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return hybridClient, nil
		},
	)
	hybridSvc := &Service{k8sManager: hybridMgr}
	hybridCluster := &Cluster{
		ID:             15,
		ClusterCode:    "hyb",
		DeploymentMode: DeploymentModeHybrid,
		Status:         ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              15,
				"namespace":            "seatunnel",
				"deployment_mode":      "hybrid",
				"access_mode":          "in_cluster",
				"management_source":    "stx_deployed",
				"hybrid_replicas":      1,
				"hybrid_workload_name": "hyb-hybrid",
				"label_selector":       "app=seatunnel-hybrid",
			},
		},
	}
	hybridInfo := &ClusterStatusInfo{ClusterID: 15}
	hybridSvc.evaluateK8sClusterHealth(ctx, hybridCluster, hybridInfo)
	if len(hybridInfo.Nodes) != 1 || hybridInfo.Nodes[0].Role != NodeRoleMasterWorker || !hybridInfo.Nodes[0].IsOnline || hybridInfo.Nodes[0].Status != NodeStatusRunning {
		t.Fatalf("unexpected hybrid node projection: %#v", hybridInfo.Nodes)
	}
}

func TestStandaloneMetricsEndpointRespectsClusterOverrides(t *testing.T) {
	c := &Cluster{Version: "3.0.0", Config: ClusterConfig{"ports": map[string]interface{}{"master_api_port": 28722}, "runtime": map[string]any{"enable_http": true}}}
	node := &NodeInfo{Role: NodeRoleMaster, HazelcastPort: 15801}
	if endpoint := c.StandaloneMetricsEndpoint(node); endpoint.Port != 28722 {
		t.Fatalf("expected configured master API port, got %d", endpoint.Port)
	}
	node.APIPort = 19123
	if endpoint := c.StandaloneMetricsEndpoint(node); endpoint.Port != 19123 {
		t.Fatalf("expected node port, got %d", endpoint.Port)
	}
	c.Config["runtime"] = map[string]interface{}{"enable_http": false}
	if endpoint := c.StandaloneMetricsEndpoint(node); endpoint.Port != 15801 {
		t.Fatalf("HTTP disabled, got %d", endpoint.Port)
	}
	node = &NodeInfo{Role: NodeRoleWorker, WorkerPort: 19902}
	if endpoint := c.StandaloneMetricsEndpoint(node); endpoint.Port != 19902 {
		t.Fatalf("expected worker port, got %d", endpoint.Port)
	}
	for _, path := range []string{"/metrics?key=private", "/metrics#private"} {
		if (MetricsEndpoint{Path: path}).DiagnosticPath() != "/metrics" {
			t.Fatal("diagnostic path exposed query or fragment")
		}
	}
}

func TestStandaloneMetricsRoutePreferenceAndRestrictions(t *testing.T) {
	for _, tc := range []struct {
		name, version       string
		enabled             any
		role                NodeRole
		port, first, second int
	}{
		{"unknown default", "2.3.13", nil, NodeRoleMaster, 8080, 5801, 8080},
		{"unknown custom", "2.3.9", nil, NodeRoleMasterWorker, 28080, 5801, 28080},
		{"explicit", "2.3.12", true, NodeRoleMasterWorker, 28080, 28080, 5801},
		{"disabled", "3.0.0", false, NodeRoleMaster, 8080, 5801, 0},
		{"legacy", "2.3.8", true, NodeRoleMaster, 8080, 5801, 0},
		{"unknown version", "unknown", true, NodeRoleMaster, 8080, 5801, 0},
		{"invalid", "3.0.0", true, NodeRoleMaster, 65536, 5801, 0},
		{"worker", "3.0.0", true, NodeRoleWorker, 8080, 5801, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := Cluster{ID: 7, Version: tc.version, Config: ClusterConfig{"runtime": map[string]any{"enable_http": tc.enabled}}}
			route := c.StandaloneMetricsRoute(&NodeInfo{HostIP: "::1", Role: tc.role, HazelcastPort: 5801, APIPort: tc.port})
			if route.Instance != "[::1]:5801" || route.Primary.Port != tc.first || route.Alternate.Port != tc.second {
				t.Fatalf("unexpected metrics route: %+v", route)
			}
		})
	}
}

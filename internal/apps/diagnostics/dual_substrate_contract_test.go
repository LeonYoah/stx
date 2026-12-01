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

package diagnostics

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

type dualSubstrateDiagAgentSender struct {
	mu       sync.Mutex
	commands []string
	handler  func(agentID, commandType string, params map[string]string) (bool, string, error)
}

func (s *dualSubstrateDiagAgentSender) SendCommand(_ context.Context, agentID, commandType string, params map[string]string) (bool, string, error) {
	s.mu.Lock()
	s.commands = append(s.commands, commandType)
	s.mu.Unlock()
	if s.handler != nil {
		return s.handler(agentID, commandType, params)
	}
	return true, `{"status":"succeeded"}`, nil
}

func (s *dualSubstrateDiagAgentSender) recordedCommands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.commands))
	copy(out, s.commands)
	return out
}

func dualSubstrateDiagnosticsMatrix() []infra.Type {
	return []infra.Type{
		infra.TypeBareMetal,
		infra.TypeK8sSession,
		infra.TypeK8sAppTemplate,
		infra.TypeYarnSession,
	}
}

func newDualSubstrateBareMetalDiagCluster(id uint) *cluster.Cluster {
	return &cluster.Cluster{
		ID:             id,
		Name:           "diag-bm",
		ClusterCode:    "diagbm",
		DeploymentMode: cluster.DeploymentModeHybrid,
		Version:        "3.1.0",
		Status:         cluster.ClusterStatusRunning,
		InstallDir:     "/opt/seatunnel",
		InfraType:      string(infra.TypeBareMetal),
		Nodes: []cluster.ClusterNode{
			{
				ID:         101,
				ClusterID:  id,
				HostID:     11,
				Role:       cluster.NodeRoleMasterWorker,
				InstallDir: "/opt/seatunnel",
				Status:     cluster.NodeStatusRunning,
				ProcessPID: 2048,
			},
		},
	}
}

func TestDualSubstrate_ErrorCollectionRouting(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)

	for _, substrate := range dualSubstrateDiagnosticsMatrix() {
		t.Run(string(substrate), func(t *testing.T) {
			repo, _ := newFullDiagnosticsTestDB(t)
			ctx := t.Context()

			bmCluster := newDualSubstrateBareMetalDiagCluster(10)
			k8sSession := newK8sSessionClusterFixture(14, 15, "diag-sess", "diagsess", "seatunnel-diag")
			appTpl := newK8sAppTemplateClusterFixture(18, 15, "diag-app-tpl", "diagapp", "seatunnel-diag", k8s.ConfigSourceImageDefault, "")
			appInst := newK8sAppInstanceClusterFixture(23, 18, 15, 301, "seatunnel-diag", "diag-app-run-1", cluster.ClusterStatusError, now, now.Format(time.RFC3339))
			yarnSess := &cluster.Cluster{
				ID:        30,
				Name:      "diag-yarn",
				InfraType: string(infra.TypeYarnSession),
				Status:    cluster.ClusterStatusRunning,
			}

			var targetList []*cluster.Cluster
			switch substrate {
			case infra.TypeBareMetal:
				targetList = []*cluster.Cluster{bmCluster}
			case infra.TypeK8sSession:
				targetList = []*cluster.Cluster{k8sSession}
			case infra.TypeK8sAppTemplate:
				targetList = []*cluster.Cluster{appTpl, appInst}
			case infra.TypeYarnSession:
				targetList = []*cluster.Cluster{yarnSess}
			}

			clusters := &fakeMultiClusterReader{clusters: targetList}
			svc := NewServiceWithRepository(repo, clusters, nil, nil)
			accessor := &fakeK8sRuntimeAccessor{
				podsByClusterID: map[uint][]*k8s.PodInfo{
					14: {
						{Name: "diagsess-master-0", Role: "master", Ready: true, Phase: "Running", PodIP: "10.42.0.10"},
					},
					23: {
						{Name: "diag-app-run-1-master", Role: "master", Ready: false, Phase: "Failed", PodIP: "10.42.0.23"},
					},
				},
				podLogsFn: func(_ context.Context, _ *cluster.Cluster, podName string, _ int64, _ *time.Time) (string, error) {
					return "2026-12-01 09:29:50,123 ERROR [JobMaster] [pool-1] - Job 77100 failed on " + podName + ": java.lang.IllegalStateException: synthetic error\n\tat org.apache.seatunnel.Demo.run(Demo.java:10)\n", nil
				},
			}
			svc.SetK8sRuntimeAccessor(accessor)

			collector := newK8sErrorLogCollectorWithAccessor(svc, clusters, accessor)
			collector.nowFn = func() time.Time { return now }
			require.NoError(t, collector.CollectOnce(ctx))

			switch substrate {
			case infra.TypeBareMetal:
				assert.False(t, bmCluster.Capabilities().SupportsPodErrorCollection)
				assert.Empty(t, accessor.podLogCalls)
				groups, err := svc.ListSeatunnelErrorGroups(ctx, &SeatunnelErrorGroupFilter{ClusterID: bmCluster.ID})
				require.NoError(t, err)
				assert.Empty(t, groups.Items)

			case infra.TypeK8sSession:
				assert.True(t, k8sSession.Capabilities().SupportsPodErrorCollection)
				assert.NotEmpty(t, accessor.podLogCalls)
				groups, err := svc.ListSeatunnelErrorGroups(ctx, &SeatunnelErrorGroupFilter{ClusterID: k8sSession.ID})
				require.NoError(t, err)
				require.Len(t, groups.Items, 1)
				assert.Contains(t, groups.Items[0].Title, "IllegalStateException")

			case infra.TypeK8sAppTemplate:
				assert.False(t, appTpl.Capabilities().SupportsPodErrorCollection)
				assert.True(t, appInst.Capabilities().SupportsPodErrorCollection)
				for _, call := range accessor.podLogCalls {
					assert.NotEqual(t, appTpl.ID, call.ClusterID)
				}
				groups, err := svc.ListSeatunnelErrorGroups(ctx, &SeatunnelErrorGroupFilter{ClusterID: appTpl.ID})
				require.NoError(t, err)
				require.Len(t, groups.Items, 1)
				assert.Contains(t, groups.Items[0].Title, "IllegalStateException")

			case infra.TypeYarnSession:
				caps := infra.CapabilitiesFor(substrate)
				assert.True(t, caps.IsYarn)
				assert.False(t, caps.IsKubernetes)
				assert.False(t, caps.HasRuntimePods)
				assert.False(t, caps.SupportsPodErrorCollection)
				assert.Empty(t, accessor.podLogCalls)
			}
		})
	}
}

func TestDualSubstrate_DiagnosticTaskAndDumpBoundaries(t *testing.T) {
	for _, substrate := range dualSubstrateDiagnosticsMatrix() {
		t.Run(string(substrate), func(t *testing.T) {
			withTempDiagnosticsStorageDir(t)
			repo, _ := newFullDiagnosticsTestDB(t)
			ctx := t.Context()

			bmCluster := newDualSubstrateBareMetalDiagCluster(10)
			k8sSession := newK8sSessionClusterFixture(14, 15, "diag-sess", "diagsess", "seatunnel-diag")
			appTpl := newK8sAppTemplateClusterFixture(18, 15, "diag-app-tpl", "diagapp", "seatunnel-diag", k8s.ConfigSourceImageDefault, "")

			clusters := &fakeMultiClusterReader{
				clusters: []*cluster.Cluster{bmCluster, k8sSession, appTpl},
			}
			svc := NewServiceWithRepository(repo, clusters, nil, nil)
			svc.SetHostReader(&fakeDiagnosticTaskHostReader{
				hosts: map[uint]*cluster.HostInfo{
					11: {ID: 11, Name: "bm-master-1", IPAddress: "10.0.0.11", AgentID: "agent-bm-11"},
				},
			})

			agentSender := &dualSubstrateDiagAgentSender{
				handler: func(_ string, commandType string, _ map[string]string) (bool, string, error) {
					switch commandType {
					case "thread_dump":
						raw, _ := json.Marshal(agentThreadDumpResult{
							Status:      "succeeded",
							PID:         2048,
							Role:        "master/worker",
							InstallDir:  "/opt/seatunnel",
							Tool:        "jstack",
							OutputPath:  "/tmp/thread-dump.txt",
							SizeBytes:   64,
							Content:     "Full thread dump OpenJDK 64-Bit Server VM\n\"main\" prio=5 runnable\n",
							CollectedAt: time.Now().UTC(),
						})
						return true, string(raw), nil
					case "jvm_dump":
						raw, _ := json.Marshal(agentJVMDumpResult{
							Status:      "succeeded",
							PID:         2048,
							Role:        "master/worker",
							InstallDir:  "/opt/seatunnel",
							Tool:        "jmap",
							OutputPath:  "/tmp/heap-dump.hprof",
							SizeBytes:   1024,
							Message:     "heap dump written",
							CollectedAt: time.Now().UTC(),
						})
						return true, string(raw), nil
					default:
						return true, `{"status":"succeeded"}`, nil
					}
				},
			}
			svc.SetAgentCommandSender(agentSender)
			svc.SetK8sRuntimeAccessor(&fakeK8sRuntimeAccessor{
				podsByCluster: map[string][]*k8s.PodInfo{
					"diagsess": {
						{Name: "diagsess-master-0", Role: "master", Ready: true, Phase: "Running", PodIP: "10.42.0.10"},
					},
				},
				configMapData: map[string]string{
					"seatunnel.yaml": "seatunnel:\n  engine:\n    backup-count: 1\n",
				},
				podLogsFn: func(_ context.Context, _ *cluster.Cluster, podName string, _ int64, _ *time.Time) (string, error) {
					return "2026-12-01 09:30:00,000 INFO [SeaTunnel] - " + podName + " token=redact-me\n", nil
				},
			})

			switch substrate {
			case infra.TypeBareMetal:
				tdTask, err := svc.CreateDiagnosticResourceTask(ctx, DiagnosticResourceThreadDump, &RunDiagnosticResourceRequest{
					ClusterID: bmCluster.ID,
				}, 1, "admin", DiagnosticExecutionRequest{IsAdmin: true})
				require.NoError(t, err)
				tdDone := waitDiagnosticTaskTerminal(t, svc, tdTask.ID)
				require.Equal(t, DiagnosticTaskStatusSucceeded, tdDone.Status, "failure=%s", tdDone.FailureReason)

				artifacts, err := svc.ListDiagnosticTaskArtifacts(ctx, executionapp.Actor{UserID: 1, IsAdmin: true}, tdDone.ID)
				require.NoError(t, err)
				foundThreadDump := false
				for _, art := range artifacts {
					if strings.HasPrefix(art.Path, "thread-dumps/") {
						foundThreadDump = true
						raw, readErr := os.ReadFile(filepath.Join(tdDone.BundleDir, filepath.FromSlash(art.Path)))
						require.NoError(t, readErr)
						assert.Contains(t, string(raw), "Full thread dump")
					}
				}
				assert.True(t, foundThreadDump)

				jvmTask, err := svc.CreateDiagnosticResourceTask(ctx, DiagnosticResourceJVMDump, &RunDiagnosticResourceRequest{
					ClusterID: bmCluster.ID,
				}, 1, "admin", DiagnosticExecutionRequest{IsAdmin: true})
				require.NoError(t, err)
				jvmDone := waitDiagnosticTaskTerminal(t, svc, jvmTask.ID)
				require.Equal(t, DiagnosticTaskStatusSucceeded, jvmDone.Status, "failure=%s", jvmDone.FailureReason)
				cmds := agentSender.recordedCommands()
				assert.Contains(t, cmds, "thread_dump")
				assert.Contains(t, cmds, "jvm_dump")

			case infra.TypeK8sSession:
				logTask, err := svc.CreateDiagnosticResourceTask(ctx, DiagnosticResourceLogSample, &RunDiagnosticResourceRequest{
					ClusterID: k8sSession.ID,
				}, 1, "admin", DiagnosticExecutionRequest{IsAdmin: true})
				require.NoError(t, err)
				logDone := waitDiagnosticTaskTerminal(t, svc, logTask.ID)
				require.Equal(t, DiagnosticTaskStatusSucceeded, logDone.Status, "failure=%s", logDone.FailureReason)
				assert.Empty(t, agentSender.recordedCommands())

				for _, dumpRes := range []DiagnosticResourceCode{DiagnosticResourceThreadDump, DiagnosticResourceJVMDump} {
					dumpTask, createErr := svc.CreateDiagnosticResourceTask(ctx, dumpRes, &RunDiagnosticResourceRequest{
						ClusterID: k8sSession.ID,
					}, 1, "admin", DiagnosticExecutionRequest{IsAdmin: true})
					require.NoError(t, createErr)
					dumpDone := waitDiagnosticTaskTerminal(t, svc, dumpTask.ID)
					require.Equal(t, DiagnosticTaskStatusSucceeded, dumpDone.Status)

					var targetStep *DiagnosticTaskStep
					for i := range dumpDone.Steps {
						if (dumpRes == DiagnosticResourceThreadDump && dumpDone.Steps[i].Code == DiagnosticStepCodeCollectThreadDump) ||
							(dumpRes == DiagnosticResourceJVMDump && dumpDone.Steps[i].Code == DiagnosticStepCodeCollectJVMDump) {
							targetStep = &dumpDone.Steps[i]
							break
						}
					}
					require.NotNil(t, targetStep)
					assert.Equal(t, DiagnosticTaskStatusSkipped, targetStep.Status)
					assert.Contains(t, targetStep.Message, "STX Agent")
				}
				assert.Empty(t, agentSender.recordedCommands())

			case infra.TypeK8sAppTemplate:
				cfgTask, err := svc.CreateDiagnosticResourceTask(ctx, DiagnosticResourceConfig, &RunDiagnosticResourceRequest{
					ClusterID: appTpl.ID,
				}, 1, "admin", DiagnosticExecutionRequest{IsAdmin: true})
				require.NoError(t, err)
				cfgDone := waitDiagnosticTaskTerminal(t, svc, cfgTask.ID)
				require.Equal(t, DiagnosticTaskStatusSucceeded, cfgDone.Status, "failure=%s", cfgDone.FailureReason)

				for _, deniedRes := range []DiagnosticResourceCode{
					DiagnosticResourceLogSample,
					DiagnosticResourceThreadDump,
					DiagnosticResourceJVMDump,
				} {
					_, rejErr := svc.CreateDiagnosticResourceTask(ctx, deniedRes, &RunDiagnosticResourceRequest{
						ClusterID: appTpl.ID,
					}, 1, "admin", DiagnosticExecutionRequest{IsAdmin: true})
					require.ErrorIs(t, rejErr, ErrInvalidDiagnosticTaskRequest)
				}
				_, fullErr := svc.CreateDiagnosticTask(ctx, &CreateDiagnosticTaskRequest{
					ClusterID:     appTpl.ID,
					TriggerSource: DiagnosticTaskSourceManual,
				}, 1, "admin")
				require.ErrorIs(t, fullErr, ErrInvalidDiagnosticTaskRequest)
				assert.Empty(t, agentSender.recordedCommands())

			case infra.TypeYarnSession:
				caps := infra.CapabilitiesFor(substrate)
				assert.True(t, caps.IsYarn)
				assert.True(t, caps.HasPersistentNodes)
				assert.False(t, caps.HasRuntimePods)
				assert.False(t, caps.SupportsConfigMapSnapshot)
				assert.False(t, caps.SupportsAgentMonitorConfig)
			}
		})
	}
}

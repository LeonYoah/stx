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
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

func newFakeAppClientManager(cs *fake.Clientset) *ClientManager {
	return NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*Credentials, error) {
			return &Credentials{
				AuthMode: AuthModeToken,
				APIURL:   "https://127.0.0.1:6443",
				Token:    "test-token",
			}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return cs, nil
		},
	)
}

func decodeJavaPropertiesForTest(raw string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
			continue
		}
		var keyBuf, valBuf strings.Builder
		inKey := true
		escaped := false
		for _, r := range line {
			if escaped {
				var decoded rune
				switch r {
				case 't':
					decoded = '\t'
				case 'n':
					decoded = '\n'
				case 'r':
					decoded = '\r'
				case 'f':
					decoded = '\f'
				default:
					decoded = r
				}
				if inKey {
					keyBuf.WriteRune(decoded)
				} else {
					valBuf.WriteRune(decoded)
				}
				escaped = false
				continue
			}
			if r == '\\' {
				escaped = true
				continue
			}
			if inKey && (r == '=' || r == ':') {
				inKey = false
				continue
			}
			if inKey {
				keyBuf.WriteRune(r)
			} else {
				valBuf.WriteRune(r)
			}
		}
		out[keyBuf.String()] = valBuf.String()
	}
	return out
}

func sampleAppTemplate() *ApplicationTemplateConfig {
	httpPort := 8080
	deadline := int64(3600)
	cfg := &ApplicationTemplateConfig{
		HostID:                1,
		Namespace:             "analytics",
		AccessMode:            AccessModeInCluster,
		Image:                 "apache/seatunnel:3.0.0",
		ImagePullPolicy:       "IfNotPresent",
		ImagePullSecrets:      []string{"registry-one", "registry-two"},
		ServiceAccount:        "seatunnel-application",
		CheckpointPVC:         "existing-checkpoints",
		MasterMemoryMB:        2048,
		MasterCPUCores:        2,
		MasterPort:            5801,
		MasterHTTPPort:        &httpPort,
		WorkerCount:           3,
		WorkerMemoryMB:        4096,
		WorkerCPUCores:        2,
		WorkerSlots:           4,
		StartupTimeoutMillis:  120000,
		RetentionSeconds:      86400,
		ActiveDeadlineSeconds: &deadline,
		ConfigSource: ApplicationConfigSource{
			Mode:          ConfigSourceExternalRef,
			ConfigMapName: "seatunnel-runtime",
			Files:         []string{"seatunnel.yaml"},
		},
		MasterLabels:       map[string]string{"workload": "control"},
		WorkerLabels:       map[string]string{"workload": "data"},
		MasterAnnotations:  map[string]string{"owner": "platform"},
		WorkerAnnotations:  map[string]string{"owner": "runtime"},
		MasterNodeSelector: map[string]string{"pool": "master"},
		WorkerNodeSelector: map[string]string{"pool": "worker"},
		MasterTolerations:  []ApplicationToleration{{Key: "dedicated", Value: "seatunnel", Effect: "NoSchedule"}},
		WorkerTolerations:  []ApplicationToleration{{Key: "batch", Effect: "NoExecute"}, {Key: "spot", Value: "true"}},
		Env: []ApplicationEnvVar{
			{Name: "ENV_LITERAL", Value: "hello"},
			{Name: "DB_PASS", SecretRef: "db-secret", Key: "password"},
		},
		EnvFrom: []ApplicationEnvFrom{{Source: "configmap", Name: "shared-env"}},
	}
	cfg.ApplyDefaults()
	return cfg
}

func TestAssembleApplicationResourcesGolden(t *testing.T) {
	restoreID := int64(999888)
	req := &ApplicationSubmitRequest{
		Template:        sampleAppTemplate(),
		ApplicationID:   "orders-sync-0123456789ab",
		ApplicationName: "orders-sync",
		JobID:           123456789,
		RestoreJobID:    &restoreID,
		JobConfig:       "env { job.mode = BATCH }\nsource { FakeSource { password = \"top-secret\" } }\n",
	}

	assembled, err := AssembleApplicationResources(req)
	if err != nil {
		t.Fatalf("AssembleApplicationResources failed: %v", err)
	}

	job := assembled.Job
	if job.Spec.Suspend == nil || !*job.Spec.Suspend {
		t.Fatalf("owner job must start suspended")
	}
	if job.Spec.BackoffLimit == nil || *job.Spec.BackoffLimit != 0 {
		t.Fatalf("owner job backoffLimit must be 0")
	}
	if job.Spec.Completions == nil || *job.Spec.Completions != 1 || job.Spec.Parallelism == nil || *job.Spec.Parallelism != 1 {
		t.Fatalf("owner job completions and parallelism must both be 1")
	}
	if job.Labels[AppLabelApplicationID] != req.ApplicationID || job.Labels[AppLabelRole] != AppRoleMaster {
		t.Fatalf("unexpected owner job labels: %v", job.Labels)
	}
	if job.Spec.TTLSecondsAfterFinished == nil || *job.Spec.TTLSecondsAfterFinished != 86400 {
		t.Fatalf("unexpected ttlSecondsAfterFinished: %v", job.Spec.TTLSecondsAfterFinished)
	}
	if job.Spec.ActiveDeadlineSeconds == nil || *job.Spec.ActiveDeadlineSeconds != 3600 {
		t.Fatalf("unexpected activeDeadlineSeconds: %v", job.Spec.ActiveDeadlineSeconds)
	}

	podSpec := job.Spec.Template.Spec
	if podSpec.ServiceAccountName != "seatunnel-application" {
		t.Fatalf("expected serviceAccount seatunnel-application, got %q", podSpec.ServiceAccountName)
	}
	if podSpec.AutomountServiceAccountToken == nil || !*podSpec.AutomountServiceAccountToken {
		t.Fatalf("master pod must automount serviceAccountToken")
	}
	if podSpec.RestartPolicy != corev1.RestartPolicyNever {
		t.Fatalf("expected restartPolicy Never, got %s", podSpec.RestartPolicy)
	}
	if podSpec.TerminationGracePeriodSeconds == nil || *podSpec.TerminationGracePeriodSeconds != 120 {
		t.Fatalf("expected terminationGracePeriodSeconds=120")
	}
	if len(podSpec.Containers) != 1 {
		t.Fatalf("expected 1 container, got %d", len(podSpec.Containers))
	}
	c := podSpec.Containers[0]
	if c.Name != AppContainerName {
		t.Fatalf("expected container name %q, got %q", AppContainerName, c.Name)
	}

	cmdJoined := strings.Join(c.Command, " ")
	for _, want := range []string{
		"java",
		"-Xms1536m",
		"-Xmx1536m",
		"-XX:+ExitOnOutOfMemoryError",
		"--add-opens=java.base/java.lang=ALL-UNNAMED",
		"--add-exports=java.security.jgss/sun.security.krb5=ALL-UNNAMED",
		"-Dhazelcast.logging.type=log4j2",
		"-Dseatunnel.home=/opt/seatunnel",
		"-Dseatunnel.config=/opt/seatunnel/config/seatunnel.yaml",
		"-Dlog4j2.configurationFile=/opt/seatunnel/config/log4j2_client.properties",
		"@/opt/seatunnel/config/jvm_options",
		"@/opt/seatunnel/config/jvm_master_options",
		AppMainClass,
		req.ApplicationID,
	} {
		if !strings.Contains(cmdJoined, want) {
			t.Fatalf("master command missing %q: %s", want, cmdJoined)
		}
	}
	if c.StartupProbe == nil || c.StartupProbe.FailureThreshold != 24 || c.StartupProbe.PeriodSeconds != 5 {
		t.Fatalf("unexpected startup probe: %+v", c.StartupProbe)
	}
	wantMemBytes := int64(2048) * 1024 * 1024
	if c.Resources.Requests.Memory().Value() != wantMemBytes || !c.Resources.Requests.Memory().Equal(*c.Resources.Limits.Memory()) {
		t.Fatalf("expected Guaranteed 2048Mi memory, got req=%v lim=%v", c.Resources.Requests.Memory(), c.Resources.Limits.Memory())
	}

	var encodedSpec string
	for _, ev := range c.Env {
		if ev.Name == AppSpecEnvName {
			encodedSpec = ev.Value
		}
	}
	if encodedSpec == "" {
		t.Fatalf("missing %s env var", AppSpecEnvName)
	}
	decodedBytes, err := base64.StdEncoding.DecodeString(encodedSpec)
	if err != nil {
		t.Fatalf("spec is not valid base64: %v", err)
	}
	decodedStr := string(decodedBytes)
	if strings.Contains(decodedStr, "top-secret") {
		t.Fatalf("job secret leaked into SEATUNNEL_APPLICATION_SPECIFICATION!")
	}
	props := decodeJavaPropertiesForTest(decodedStr)
	wantProps := map[string]string{
		"format.version":                                    "V1",
		"application.name":                                  "orders-sync",
		"application.job-id":                                "123456789",
		"application.restore-job-id":                        "999888",
		"application.worker-count":                          "3",
		"application.worker.memory-mb":                      "4096",
		"application.worker.cpu-cores":                      "2",
		"application.worker.slots":                          "4",
		"application.master.memory-mb":                      "2048",
		"application.master.cpu-cores":                      "2",
		"application.master.port":                           "5801",
		"application.master.http-port":                      "8080",
		"kubernetes.namespace":                              "analytics",
		"kubernetes.service-account":                        "seatunnel-application",
		"kubernetes.job-config-file":                        "/etc/seatunnel-secrets/application/job.conf",
		"kubernetes.secret.data.job.conf":                   "",
		"kubernetes.checkpoint-pvc":                         "existing-checkpoints",
		"kubernetes.configmap.runtime.ref":                  "seatunnel-runtime",
		"kubernetes.configmap.runtime.mount.seatunnel.yaml": "/opt/seatunnel/config/seatunnel.yaml",
		"kubernetes.master.tolerations":                     "dedicated=seatunnel:NoSchedule",
		"kubernetes.worker.tolerations":                     "batch:NoExecute;spot=true",
		"kubernetes.env.DB_PASS":                            "secret:db-secret/password",
		"kubernetes.env-from.configmap":                     "shared-env",
	}
	for k, want := range wantProps {
		if got, ok := props[k]; !ok || got != want {
			t.Fatalf("spec property %q = %q (exists=%v), want %q", k, got, ok, want)
		}
	}
	if _, leaked := props["job.config"]; leaked {
		t.Fatalf("inline job.config must be omitted when kubernetes.job-config-file is set")
	}

	if assembled.Secret == nil || assembled.Secret.StringData["job.conf"] != req.JobConfig {
		t.Fatalf("expected application secret carrying job.conf")
	}
	if assembled.Service == nil || assembled.Service.Spec.ClusterIP != corev1.ClusterIPNone || !assembled.Service.Spec.PublishNotReadyAddresses {
		t.Fatalf("expected headless service with publishNotReadyAddresses=true")
	}
	if len(assembled.Service.Spec.Ports) != 2 || assembled.Service.Spec.Ports[0].Name != "hazelcast" || assembled.Service.Spec.Ports[1].Name != "http" {
		t.Fatalf("expected hazelcast + http ports on headless service, got %+v", assembled.Service.Spec.Ports)
	}
}

func TestApplicationTemplateConfigRequiresServiceAccount(t *testing.T) {
	cfg := &ApplicationTemplateConfig{
		HostID:    1,
		Namespace: "seatunnel",
		Image:     "apache/seatunnel:3.0.0",
	}
	cfg.ApplyDefaults()
	if cfg.ServiceAccount != "" {
		t.Fatalf("ApplyDefaults must not silently default ServiceAccount, got %q", cfg.ServiceAccount)
	}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "service_account") {
		t.Fatalf("expected validation error requiring service_account, got %v", err)
	}
}

func TestSubmitApplicationAtomicAndCompensationRollback(t *testing.T) {
	ctx := context.Background()
	t.Run("happy path creates suspended job, owned secret+service, then unsuspends", func(t *testing.T) {
		cs := fake.NewSimpleClientset(
			&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "analytics"}},
			&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-runtime", Namespace: "analytics"}, Data: map[string]string{"seatunnel.yaml": "seatunnel: {}"}},
			&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "shared-env", Namespace: "analytics"}, Data: map[string]string{"A": "B"}},
			&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "db-secret", Namespace: "analytics"}, Data: map[string][]byte{"password": []byte("pw")}},
		)
		cs.PrependReactor("create", "jobs", func(action k8stesting.Action) (bool, runtime.Object, error) {
			j := action.(k8stesting.CreateAction).GetObject().(*batchv1.Job).DeepCopy()
			j.UID = types.UID("job-uid-12345")
			return false, j, nil
		})
		mgr := NewApplicationManager(newFakeAppClientManager(cs))
		res, err := mgr.SubmitApplication(ctx, &ApplicationSubmitRequest{
			Template:        sampleAppTemplate(),
			ApplicationID:   "orders-abc123456789",
			ApplicationName: "orders",
			JobID:           1001,
			JobConfig:       "env {}",
		})
		if err != nil {
			t.Fatalf("SubmitApplication failed: %v", err)
		}
		if res.ApplicationID != "orders-abc123456789" {
			t.Fatalf("unexpected application id: %q", res.ApplicationID)
		}
		job, err := cs.BatchV1().Jobs("analytics").Get(ctx, res.ApplicationID, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get job failed: %v", err)
		}
		if job.Spec.Suspend != nil && *job.Spec.Suspend {
			t.Fatalf("expected job to be unsuspended after submit")
		}
		sec, err := cs.CoreV1().Secrets("analytics").Get(ctx, res.ApplicationID, metav1.GetOptions{})
		if err != nil || len(sec.OwnerReferences) != 1 || sec.OwnerReferences[0].Name != res.ApplicationID {
			t.Fatalf("expected owned secret, err=%v refs=%+v", err, sec)
		}
		svc, err := cs.CoreV1().Services("analytics").Get(ctx, res.ApplicationID, metav1.GetOptions{})
		if err != nil || len(svc.OwnerReferences) != 1 || svc.OwnerReferences[0].Name != res.ApplicationID {
			t.Fatalf("expected owned headless service, err=%v refs=%+v", err, svc)
		}
	})

	t.Run("failure creating service compensates by deleting owner job", func(t *testing.T) {
		cs := fake.NewSimpleClientset(
			&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "analytics"}},
			&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-runtime", Namespace: "analytics"}, Data: map[string]string{"seatunnel.yaml": "seatunnel: {}"}},
			&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "shared-env", Namespace: "analytics"}, Data: map[string]string{"A": "B"}},
			&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "db-secret", Namespace: "analytics"}, Data: map[string][]byte{"password": []byte("pw")}},
		)
		cs.PrependReactor("create", "services", func(action k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, errors.New("quota exceeded")
		})
		mgr := NewApplicationManager(newFakeAppClientManager(cs))
		_, err := mgr.SubmitApplication(ctx, &ApplicationSubmitRequest{
			Template:        sampleAppTemplate(),
			ApplicationID:   "rollback-abc123456789",
			ApplicationName: "rollback",
			JobID:           1002,
			JobConfig:       "env {}",
		})
		if err == nil {
			t.Fatalf("expected error on service create failure")
		}
		if _, getErr := cs.BatchV1().Jobs("analytics").Get(ctx, "rollback-abc123456789", metav1.GetOptions{}); !apierrors.IsNotFound(getErr) {
			t.Fatalf("expected owner job to be compensated/deleted, got err=%v", getErr)
		}
	})

	t.Run("403 on pre-validation degrades to warning instead of failing submit", func(t *testing.T) {
		cs := fake.NewSimpleClientset()
		cs.PrependReactor("get", "serviceaccounts", func(action k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "serviceaccounts"}, "seatunnel-application", errors.New("forbidden"))
		})
		tpl := &ApplicationTemplateConfig{
			HostID:         1,
			Namespace:      "analytics",
			Image:          "apache/seatunnel:3.0.0",
			ServiceAccount: "seatunnel-application",
		}
		tpl.ApplyDefaults()
		mgr := NewApplicationManager(newFakeAppClientManager(cs))
		res, err := mgr.SubmitApplication(ctx, &ApplicationSubmitRequest{
			Template:        tpl,
			ApplicationID:   "warn-abc123456789",
			ApplicationName: "warn",
			JobID:           1003,
			JobConfig:       "env {}",
		})
		if err != nil {
			t.Fatalf("expected 403 precheck to degrade to warning, got err=%v", err)
		}
		if len(res.Warnings) == 0 {
			t.Fatalf("expected warning when serviceaccount get returns 403")
		}
	})
}

func TestApplicationStatusEventsAndManagedConfigMap(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-run-1",
				Namespace: "ns1",
				Labels:    map[string]string{AppLabelApplicationID: "app-run-1", AppLabelRole: AppRoleMaster},
			},
			Status: batchv1.JobStatus{Active: 1},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-run-1-master",
				Namespace: "ns1",
				Labels:    map[string]string{AppLabelApplicationID: "app-run-1", AppLabelRole: AppRoleMaster},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodRunning,
				PodIP: "10.0.0.10",
				Conditions: []corev1.PodCondition{
					{Type: corev1.PodReady, Status: corev1.ConditionTrue},
				},
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-run-1-worker-0",
				Namespace: "ns1",
				Labels:    map[string]string{AppLabelApplicationID: "app-run-1", AppLabelRole: AppRoleWorker},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.0.11"},
		},
		&corev1.Event{
			ObjectMeta:     metav1.ObjectMeta{Name: "ev-1", Namespace: "ns1"},
			InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "app-run-1-master"},
			Type:           "Normal",
			Reason:         "Scheduled",
			Message:        "Successfully assigned",
			Count:          1,
		},
	)
	mgr := NewApplicationManager(newFakeAppClientManager(cs))

	st, err := mgr.GetApplicationStatus(ctx, 1, "ns1", "app-run-1")
	if err != nil {
		t.Fatalf("GetApplicationStatus failed: %v", err)
	}
	if st.State != AppStateRunning || st.MasterPodIP != "10.0.0.10" || st.RunningWorkers != 1 {
		t.Fatalf("unexpected runtime status: %+v", st)
	}

	events, err := mgr.GetApplicationEvents(ctx, 1, "ns1", "app-run-1")
	if err != nil || len(events) != 1 || events[0].Reason != "Scheduled" {
		t.Fatalf("unexpected events: err=%v events=%+v", err, events)
	}

	if err := mgr.EnsureManagedAppConfigMap(ctx, 1, "ns1", "stx-app-cfg-demo", "demo", 9, map[string]string{"seatunnel.yaml": "seatunnel:\n  engine:\n    backup-count: 0\n"}); err != nil {
		t.Fatalf("EnsureManagedAppConfigMap failed: %v", err)
	}
	files, err := mgr.ReadConfigMapByName(ctx, 1, "ns1", "stx-app-cfg-demo")
	if err != nil || !strings.Contains(files["seatunnel.yaml"], "backup-count: 0") {
		t.Fatalf("ReadConfigMapByName mismatch: err=%v files=%+v", err, files)
	}
	if err := mgr.DeleteManagedAppConfigMap(ctx, 1, "ns1", "stx-app-cfg-demo", "demo"); err != nil {
		t.Fatalf("DeleteManagedAppConfigMap failed: %v", err)
	}
}

func TestCancelApplicationZeroDeleteSuspendFallback(t *testing.T) {
	ctx := context.Background()
	suspended := false
	cs := fake.NewSimpleClientset(&batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "app-zd-1",
			Namespace: "ns1",
			Labels:    map[string]string{AppLabelApplicationID: "app-zd-1"},
		},
		Spec: batchv1.JobSpec{Suspend: &suspended},
	})
	cs.PrependReactor("delete", "jobs", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "batch", Resource: "jobs"}, "app-zd-1", nil)
	})
	cs.PrependReactor("delete-collection", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "", nil)
	})

	mgr := NewApplicationManager(newFakeAppClientManager(cs))
	if err := mgr.CancelApplication(ctx, 1, "ns1", "app-zd-1"); err != nil {
		t.Fatalf("CancelApplication under zero-delete RBAC should terminate via activeDeadlineSeconds instead of failing: %v", err)
	}
	job, err := cs.BatchV1().Jobs("ns1").Get(ctx, "app-zd-1", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get job after activeDeadlineSeconds fallback: %v", err)
	}
	if job.Spec.ActiveDeadlineSeconds == nil || *job.Spec.ActiveDeadlineSeconds != 1 {
		t.Fatalf("expected job.Spec.ActiveDeadlineSeconds=1 after forbidden delete fallback, got %v", job.Spec.ActiveDeadlineSeconds)
	}
	if job.Spec.Suspend == nil || *job.Spec.Suspend {
		t.Fatalf("expected job.Spec.Suspend=false so Job Controller reaches Failed/DeadlineExceeded for TTL GC, got %v", job.Spec.Suspend)
	}
	if job.Annotations[AppCanceledAnnotationKey] != "true" {
		t.Fatalf("expected %s=true annotation on zero-delete canceled job, got %+v", AppCanceledAnnotationKey, job.Annotations)
	}
}

func TestBuildApplicationRuntimeStatusCanceledVsFailed(t *testing.T) {
	ctx := context.Background()
	deadlineOne := int64(1)
	cs := fake.NewSimpleClientset(
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:        "app-canceled-zd",
				Namespace:   "ns1",
				Labels:      map[string]string{AppLabelApplicationID: "app-canceled-zd"},
				Annotations: map[string]string{AppCanceledAnnotationKey: "true"},
			},
			Spec: batchv1.JobSpec{ActiveDeadlineSeconds: &deadlineOne},
			Status: batchv1.JobStatus{
				Failed: 1,
				Conditions: []batchv1.JobCondition{{
					Type:    batchv1.JobFailed,
					Status:  corev1.ConditionTrue,
					Reason:  "DeadlineExceeded",
					Message: "Job was active longer than specified deadline",
				}},
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-canceled-zd-master",
				Namespace: "ns1",
				Labels:    map[string]string{AppLabelApplicationID: "app-canceled-zd", AppLabelRole: AppRoleMaster},
			},
			Status: corev1.PodStatus{Phase: corev1.PodFailed},
		},
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-timeout-real",
				Namespace: "ns1",
				Labels:    map[string]string{AppLabelApplicationID: "app-timeout-real"},
			},
			Spec: batchv1.JobSpec{ActiveDeadlineSeconds: &deadlineOne},
			Status: batchv1.JobStatus{
				Failed: 1,
				Conditions: []batchv1.JobCondition{{
					Type:    batchv1.JobFailed,
					Status:  corev1.ConditionTrue,
					Reason:  "DeadlineExceeded",
					Message: "Job was active longer than specified deadline",
				}},
			},
		},
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:        "app-canceled-after-fail",
				Namespace:   "ns1",
				Labels:      map[string]string{AppLabelApplicationID: "app-canceled-after-fail"},
				Annotations: map[string]string{AppCanceledAnnotationKey: "true"},
			},
			Status: batchv1.JobStatus{
				Failed: 1,
				Conditions: []batchv1.JobCondition{{
					Type:    batchv1.JobFailed,
					Status:  corev1.ConditionTrue,
					Reason:  "BackoffLimitExceeded",
					Message: "Job has reached the specified backoff limit",
				}},
			},
		},
	)

	mgr := NewApplicationManager(newFakeAppClientManager(cs))

	canceledStatus, err := mgr.GetApplicationStatus(ctx, 1, "ns1", "app-canceled-zd")
	if err != nil {
		t.Fatalf("GetApplicationStatus canceled failed: %v", err)
	}
	if canceledStatus.State != AppStateCanceled || canceledStatus.FailureReason != "" {
		t.Fatalf("expected AppStateCanceled with empty failure reason, got %+v", canceledStatus)
	}

	timeoutStatus, err := mgr.GetApplicationStatus(ctx, 1, "ns1", "app-timeout-real")
	if err != nil {
		t.Fatalf("GetApplicationStatus real timeout failed: %v", err)
	}
	if timeoutStatus.State != AppStateFailed || !strings.Contains(timeoutStatus.FailureReason, "DeadlineExceeded") {
		t.Fatalf("expected AppStateFailed with DeadlineExceeded for unannotated timeout, got %+v", timeoutStatus)
	}

	backoffStatus, err := mgr.GetApplicationStatus(ctx, 1, "ns1", "app-canceled-after-fail")
	if err != nil {
		t.Fatalf("GetApplicationStatus backoff failed: %v", err)
	}
	if backoffStatus.State != AppStateFailed || !strings.Contains(backoffStatus.FailureReason, "BackoffLimitExceeded") {
		t.Fatalf("expected AppStateFailed for BackoffLimitExceeded even with canceled annotation, got %+v", backoffStatus)
	}

	byID, err := mgr.ListApplications(ctx, 1, "ns1", "")
	if err != nil {
		t.Fatalf("ListApplications failed: %v", err)
	}
	if byID["app-canceled-zd"] == nil || byID["app-canceled-zd"].State != AppStateCanceled || byID["app-canceled-zd"].FailureReason != "" {
		t.Fatalf("expected listed app-canceled-zd as CANCELED without failure reason, got %+v", byID["app-canceled-zd"])
	}
	if byID["app-timeout-real"] == nil || byID["app-timeout-real"].State != AppStateFailed {
		t.Fatalf("expected listed app-timeout-real as FAILED, got %+v", byID["app-timeout-real"])
	}
}

func TestSerializeEnvVarValueSlashAndLegacyCompatibility(t *testing.T) {
	cases := []struct {
		name string
		env  ApplicationEnvVar
		want string
	}{
		{
			name: "structured secret ref uses slash",
			env:  ApplicationEnvVar{Name: "DB_PASS", SecretRef: "db-secret", Key: "password"},
			want: "secret:db-secret/password",
		},
		{
			name: "structured configmap ref uses slash",
			env:  ApplicationEnvVar{Name: "APP_MODE", ConfigMapRef: "app-cfg", Key: "mode"},
			want: "configmap:app-cfg/mode",
		},
		{
			name: "legacy colon secret value normalizes to slash",
			env:  ApplicationEnvVar{Name: "DB_PASS", Value: "secret:db-secret:password"},
			want: "secret:db-secret/password",
		},
		{
			name: "legacy colon configmap value normalizes to slash",
			env:  ApplicationEnvVar{Name: "APP_MODE", Value: "configmap:app-cfg:mode"},
			want: "configmap:app-cfg/mode",
		},
		{
			name: "official slash string value preserved",
			env:  ApplicationEnvVar{Name: "TOKEN", Value: "secret:auth-sec/api_token"},
			want: "secret:auth-sec/api_token",
		},
		{
			name: "legacy colon inside secret_ref field normalizes to slash",
			env:  ApplicationEnvVar{Name: "TOKEN", SecretRef: "auth-sec:api_token"},
			want: "secret:auth-sec/api_token",
		},
		{
			name: "literal value containing colon stays verbatim",
			env:  ApplicationEnvVar{Name: "ENDPOINT", Value: "http://stx:17800"},
			want: "http://stx:17800",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := serializeEnvVarValue(tc.env); got != tc.want {
				t.Fatalf("serializeEnvVarValue(%+v) = %q, want %q", tc.env, got, tc.want)
			}
		})
	}

	tpl := sampleAppTemplate()
	tpl.Env = []ApplicationEnvVar{
		{Name: "LEGACY_SEC", Value: "secret:legacy-sec:pw"},
		{Name: "LEGACY_CM", Value: "configmap:legacy-cm:key1"},
	}
	assembled, err := AssembleApplicationResources(&ApplicationSubmitRequest{
		Template:        tpl,
		ApplicationID:   "env-compat-0123456789ab",
		ApplicationName: "env-compat",
		JobID:           2001,
		JobConfig:       "env {}",
	})
	if err != nil {
		t.Fatalf("AssembleApplicationResources failed: %v", err)
	}
	var specEncoded string
	var gotSecRef, gotCMRef bool
	for _, ev := range assembled.Job.Spec.Template.Spec.Containers[0].Env {
		switch ev.Name {
		case AppSpecEnvName:
			specEncoded = ev.Value
		case "LEGACY_SEC":
			if ev.ValueFrom != nil && ev.ValueFrom.SecretKeyRef != nil && ev.ValueFrom.SecretKeyRef.Name == "legacy-sec" && ev.ValueFrom.SecretKeyRef.Key == "pw" {
				gotSecRef = true
			}
		case "LEGACY_CM":
			if ev.ValueFrom != nil && ev.ValueFrom.ConfigMapKeyRef != nil && ev.ValueFrom.ConfigMapKeyRef.Name == "legacy-cm" && ev.ValueFrom.ConfigMapKeyRef.Key == "key1" {
				gotCMRef = true
			}
		}
	}
	if !gotSecRef || !gotCMRef {
		t.Fatalf("expected legacy colon env values to bind Master Pod SecretKeyRef/ConfigMapKeyRef, got sec=%v cm=%v", gotSecRef, gotCMRef)
	}
	decoded, _ := base64.StdEncoding.DecodeString(specEncoded)
	props := decodeJavaPropertiesForTest(string(decoded))
	if props["kubernetes.env.LEGACY_SEC"] != "secret:legacy-sec/pw" {
		t.Fatalf("expected slash format for LEGACY_SEC, got %q", props["kubernetes.env.LEGACY_SEC"])
	}
	if props["kubernetes.env.LEGACY_CM"] != "configmap:legacy-cm/key1" {
		t.Fatalf("expected slash format for LEGACY_CM, got %q", props["kubernetes.env.LEGACY_CM"])
	}
}

func TestApplicationEnvFromValidationPreventsOverwrite(t *testing.T) {
	tpl := sampleAppTemplate()
	tpl.EnvFrom = []ApplicationEnvFrom{
		{Source: "secret", Name: "sec-a"},
		{Source: "secret", Name: "sec-b"},
	}
	if err := tpl.Validate(); err == nil || !strings.Contains(err.Error(), "at most one secret") {
		t.Fatalf("expected validation error for multiple secret env_from, got %v", err)
	}

	tpl.EnvFrom = []ApplicationEnvFrom{
		{Source: "configmap", Name: "cm-a"},
		{Source: "configmap", Name: "cm-b"},
	}
	if err := tpl.Validate(); err == nil || !strings.Contains(err.Error(), "at most one configmap") {
		t.Fatalf("expected validation error for multiple configmap env_from, got %v", err)
	}

	tpl.EnvFrom = []ApplicationEnvFrom{
		{Source: "secret", Name: "sec-a"},
		{Source: "secret", Name: "sec-a"},
		{Source: "configmap", Name: "cm-a"},
	}
	if err := tpl.Validate(); err != nil {
		t.Fatalf("identical duplicate env_from should deduplicate cleanly, got %v", err)
	}
	assembled, err := AssembleApplicationResources(&ApplicationSubmitRequest{
		Template:        tpl,
		ApplicationID:   "envfrom-0123456789ab",
		ApplicationName: "envfrom",
		JobID:           2002,
		JobConfig:       "env {}",
	})
	if err != nil {
		t.Fatalf("AssembleApplicationResources failed: %v", err)
	}
	if len(assembled.Job.Spec.Template.Spec.Containers[0].EnvFrom) != 2 {
		t.Fatalf("expected 2 deduplicated EnvFrom entries on Master Pod, got %+v", assembled.Job.Spec.Template.Spec.Containers[0].EnvFrom)
	}
}

func TestSupportsAppMasterHTTPV2AndVersionAwareDefaults(t *testing.T) {
	versionCases := []struct {
		version string
		want    bool
	}{
		{"", false},
		{"latest", false},
		{"2.3.12", false},
		{"3.0.0", false},
		{"3.1", false},
		{"3.1.0", false},
		{"v3.1.0", false},
		{"3.1.0-SNAPSHOT", false},
		{"3.1.1", true},
		{"v3.1.1", true},
		{"3.1.1-SNAPSHOT", true},
		{"3.1.9", true},
		{"3.1.9-SNAPSHOT", true},
		{"3.2.0", true},
		{"v3.2.0", true},
		{"3.2.0-SNAPSHOT", true},
		{"3.2.1", true},
		{"3.3.0", true},
		{"4.0.0", true},
	}
	for _, tc := range versionCases {
		if got := SupportsAppMasterHTTPV2(tc.version); got != tc.want {
			t.Fatalf("SupportsAppMasterHTTPV2(%q) = %v, want %v", tc.version, got, tc.want)
		}
	}

	tpl31 := &ApplicationTemplateConfig{HostID: 1, Namespace: "ns", Image: "apache/seatunnel:3.1.0", ServiceAccount: "sa"}
	tpl31.ApplyDefaults()
	if tpl31.MasterHTTPPort == nil || *tpl31.MasterHTTPPort != 0 {
		t.Fatalf("expected 3.1.0 default master_http_port=0, got %v", tpl31.MasterHTTPPort)
	}

	tpl311 := &ApplicationTemplateConfig{HostID: 1, Namespace: "ns", Image: "apache/seatunnel:3.1.1", ServiceAccount: "sa"}
	tpl311.ApplyDefaults()
	if tpl311.MasterHTTPPort == nil || *tpl311.MasterHTTPPort != 8080 {
		t.Fatalf("expected 3.1.1 default master_http_port=8080, got %v", tpl311.MasterHTTPPort)
	}

	tpl32 := &ApplicationTemplateConfig{HostID: 1, Namespace: "ns", Image: "apache/seatunnel:3.2.0", ServiceAccount: "sa"}
	tpl32.ApplyDefaults()
	if tpl32.MasterHTTPPort == nil || *tpl32.MasterHTTPPort != 8080 {
		t.Fatalf("expected 3.2.0 default master_http_port=8080, got %v", tpl32.MasterHTTPPort)
	}

	explicit8080 := 8080
	tpl31Explicit := &ApplicationTemplateConfig{HostID: 1, Namespace: "ns", Version: "3.1.0", Image: "apache/seatunnel:3.1.0", ServiceAccount: "sa", MasterHTTPPort: &explicit8080}
	tpl31Explicit.ApplyDefaults()
	if *tpl31Explicit.MasterHTTPPort != 8080 {
		t.Fatalf("expected explicit master_http_port=8080 preserved on 3.1.0, got %d", *tpl31Explicit.MasterHTTPPort)
	}

	explicitZero := 0
	tpl311Disabled := &ApplicationTemplateConfig{HostID: 1, Namespace: "ns", Version: "3.1.1", Image: "apache/seatunnel:3.1.1", ServiceAccount: "sa", MasterHTTPPort: &explicitZero}
	tpl311Disabled.ApplyDefaults()
	if *tpl311Disabled.MasterHTTPPort != 0 {
		t.Fatalf("expected explicit master_http_port=0 preserved on 3.1.1, got %d", *tpl311Disabled.MasterHTTPPort)
	}
}

func TestEnableHazelcastRestV1PatchAndMasterOnlyMount(t *testing.T) {
	patched, err := PatchHazelcastMasterRestV1("hazelcast:\n  cluster-name: custom\n  network:\n    rest-api:\n      enabled: false\n", true)
	if err != nil {
		t.Fatalf("PatchHazelcastMasterRestV1 enable failed: %v", err)
	}
	if !strings.Contains(patched, "enabled: true") || !strings.Contains(patched, "CLUSTER_WRITE") || !strings.Contains(patched, "cluster-name: custom") {
		t.Fatalf("unexpected patched hazelcast yaml:\n%s", patched)
	}
	disabled, err := PatchHazelcastMasterRestV1(patched, false)
	if err != nil || !strings.Contains(disabled, "enabled: false") {
		t.Fatalf("expected rest-api disabled, err=%v yaml:\n%s", err, disabled)
	}

	trueVal := true
	falseVal := false
	tpl := &ApplicationTemplateConfig{
		HostID:                1,
		Namespace:             "analytics",
		Image:                 "apache/seatunnel:3.1.0",
		Version:               "3.1.0",
		ServiceAccount:        "seatunnel-application",
		EnableHazelcastRestV1: &trueVal,
	}
	tpl.ApplyDefaults()
	assembled, err := AssembleApplicationResources(&ApplicationSubmitRequest{
		Template:        tpl,
		ApplicationID:   "hzv1-0123456789ab",
		ApplicationName: "hzv1",
		JobID:           2003,
		JobConfig:       "env {}",
	})
	if err != nil {
		t.Fatalf("AssembleApplicationResources with EnableHazelcastRestV1 failed: %v", err)
	}
	if len(assembled.ConfigMaps) != 1 {
		t.Fatalf("expected 1 companion ConfigMap, got %d", len(assembled.ConfigMaps))
	}
	hzContent := assembled.ConfigMaps[0].Data["hazelcast-master.yaml"]
	if !strings.Contains(hzContent, "enabled: true") || !strings.Contains(hzContent, "CLUSTER_WRITE") {
		t.Fatalf("companion ConfigMap missing enabled rest-api hazelcast-master.yaml:\n%s", hzContent)
	}
	cmdJoined := strings.Join(assembled.Job.Spec.Template.Spec.Containers[0].Command, " ")
	if !strings.Contains(cmdJoined, "-Dhazelcast.config=/opt/seatunnel/config/hazelcast-master.yaml") {
		t.Fatalf("Master command missing -Dhazelcast.config: %s", cmdJoined)
	}
	var specEncoded string
	for _, ev := range assembled.Job.Spec.Template.Spec.Containers[0].Env {
		if ev.Name == AppSpecEnvName {
			specEncoded = ev.Value
		}
	}
	decoded, _ := base64.StdEncoding.DecodeString(specEncoded)
	props := decodeJavaPropertiesForTest(string(decoded))
	if props["kubernetes.master.hazelcast-config"] != "/opt/seatunnel/config/hazelcast-master.yaml" {
		t.Fatalf("missing kubernetes.master.hazelcast-config in spec: %+v", props)
	}
	if _, hasWorkerHz := props["kubernetes.worker.hazelcast-config"]; hasWorkerHz {
		t.Fatalf("EnableHazelcastRestV1 must not set kubernetes.worker.hazelcast-config")
	}
	if _, leakedWorkerMount := props["kubernetes.configmap.stx-runtime.mount.hazelcast-master.yaml"]; leakedWorkerMount {
		t.Fatalf("hazelcast-master.yaml must only mount on Master Pod, not Worker spec")
	}
	if assembled.Service == nil || assembled.Service.Spec.ClusterIP != corev1.ClusterIPNone || assembled.Service.Spec.Type != "" {
		t.Fatalf("expected Headless Service without NodePort/LoadBalancer, got %+v", assembled.Service)
	}

	tplDefault31 := &ApplicationTemplateConfig{
		HostID:         1,
		Namespace:      "analytics",
		Image:          "apache/seatunnel:3.1.0",
		Version:        "3.1.0",
		ServiceAccount: "seatunnel-application",
	}
	tplDefault31.ApplyDefaults()
	if tplDefault31.EnableHazelcastRestV1 == nil || !*tplDefault31.EnableHazelcastRestV1 || !tplDefault31.EffectiveEnableHazelcastRestV1("") {
		t.Fatalf("expected 3.1.0 nil EnableHazelcastRestV1 to default true, got %+v", tplDefault31.EnableHazelcastRestV1)
	}

	tplExplicitOff := &ApplicationTemplateConfig{
		HostID:                1,
		Namespace:             "analytics",
		Image:                 "apache/seatunnel:3.1.0",
		Version:               "3.1.0",
		ServiceAccount:        "seatunnel-application",
		EnableHazelcastRestV1: &falseVal,
	}
	tplExplicitOff.ApplyDefaults()
	if tplExplicitOff.EnableHazelcastRestV1 == nil || *tplExplicitOff.EnableHazelcastRestV1 || tplExplicitOff.EffectiveEnableHazelcastRestV1("") {
		t.Fatalf("expected explicit false EnableHazelcastRestV1 preserved on 3.1.0, got %+v", tplExplicitOff.EnableHazelcastRestV1)
	}
	assembledOff, err := AssembleApplicationResources(&ApplicationSubmitRequest{
		Template:        tplExplicitOff,
		ApplicationID:   "hzoff-0123456789ab",
		ApplicationName: "hzoff",
		JobID:           2004,
		JobConfig:       "env {}",
	})
	if err != nil {
		t.Fatalf("AssembleApplicationResources with explicit false failed: %v", err)
	}
	if len(assembledOff.ConfigMaps) != 0 {
		t.Fatalf("expected 0 companion ConfigMaps when EnableHazelcastRestV1=false without event report, got %d", len(assembledOff.ConfigMaps))
	}

	tpl311 := &ApplicationTemplateConfig{
		HostID:         1,
		Namespace:      "analytics",
		Image:          "apache/seatunnel:3.1.1",
		Version:        "3.1.1",
		ServiceAccount: "seatunnel-application",
	}
	tpl311.ApplyDefaults()
	if tpl311.EnableHazelcastRestV1 == nil || *tpl311.EnableHazelcastRestV1 || tpl311.EffectiveEnableHazelcastRestV1("") {
		t.Fatalf("expected 3.1.1 nil EnableHazelcastRestV1 to default false, got %+v", tpl311.EnableHazelcastRestV1)
	}

	tplWithEventAndRestV1 := &ApplicationTemplateConfig{
		HostID:         1,
		Namespace:      "analytics",
		Image:          "apache/seatunnel:3.1.0",
		Version:        "3.1.0",
		ServiceAccount: "seatunnel-application",
	}
	tplWithEventAndRestV1.ApplyDefaults()
	assembledMerged, err := AssembleApplicationResources(&ApplicationSubmitRequest{
		Template:        tplWithEventAndRestV1,
		ApplicationID:   "merged-0123456789ab",
		ApplicationName: "merged",
		JobID:           2005,
		JobConfig:       "env {}",
		EventReport: &ApplicationEventReportConfig{
			CallbackURL:       "http://stx.example:17800/api/v1/sync/engine-events/9",
			AuthToken:         "tok",
			ReportNonTerminal: true,
		},
	})
	if err != nil {
		t.Fatalf("AssembleApplicationResources merged companion failed: %v", err)
	}
	if len(assembledMerged.ConfigMaps) != 1 {
		t.Fatalf("expected 1 merged companion ConfigMap, got %d", len(assembledMerged.ConfigMaps))
	}
	mergedData := assembledMerged.ConfigMaps[0].Data
	if !strings.Contains(mergedData["seatunnel.yaml"], "event-report-http") || !strings.Contains(mergedData["hazelcast-master.yaml"], "enabled: true") {
		t.Fatalf("expected companion ConfigMap to hold both seatunnel.yaml and hazelcast-master.yaml, got %+v", mergedData)
	}

	tplCustomExtra := &ApplicationTemplateConfig{
		HostID:         1,
		Namespace:      "analytics",
		Image:          "apache/seatunnel:3.1.0",
		Version:        "3.1.0",
		ServiceAccount: "seatunnel-application",
		ExtraConfigMaps: []ApplicationConfigMapEntry{
			{
				Entry:      "user-hz",
				Ref:        "custom-hz-cm",
				MountPaths: map[string]string{"hazelcast-master.yaml": "/opt/seatunnel/config/hazelcast-master.yaml"},
			},
		},
	}
	tplCustomExtra.ApplyDefaults()
	assembledCustomExtra, err := AssembleApplicationResources(&ApplicationSubmitRequest{
		Template:        tplCustomExtra,
		ApplicationID:   "custhz-0123456789ab",
		ApplicationName: "custhz",
		JobID:           2006,
		JobConfig:       "env {}",
		EventReport: &ApplicationEventReportConfig{
			CallbackURL:       "http://stx.example:17800/api/v1/sync/engine-events/9",
			AuthToken:         "tok",
			ReportNonTerminal: true,
		},
	})
	if err != nil {
		t.Fatalf("AssembleApplicationResources with user extra hazelcast ConfigMap failed: %v", err)
	}
	if len(assembledCustomExtra.ConfigMaps) != 1 || assembledCustomExtra.ConfigMaps[0].Data["hazelcast-master.yaml"] != "" {
		t.Fatalf("expected companion ConfigMap NOT to override user custom hazelcast-master.yaml, got %+v", assembledCustomExtra.ConfigMaps)
	}
	if !strings.Contains(assembledCustomExtra.ConfigMaps[0].Data["seatunnel.yaml"], "event-report-http") {
		t.Fatalf("expected seatunnel.yaml still injected when custom hazelcast ConfigMap skipped")
	}
	customMountCount := 0
	for _, vm := range assembledCustomExtra.Job.Spec.Template.Spec.Containers[0].VolumeMounts {
		if vm.MountPath == "/opt/seatunnel/config/hazelcast-master.yaml" {
			customMountCount++
		}
	}
	if customMountCount != 1 {
		t.Fatalf("expected exactly 1 mount at /opt/seatunnel/config/hazelcast-master.yaml from user ConfigMap, got %d", customMountCount)
	}

	tplCustomExternal := &ApplicationTemplateConfig{
		HostID:         1,
		Namespace:      "analytics",
		Image:          "apache/seatunnel:3.1.0",
		Version:        "3.1.0",
		ServiceAccount: "seatunnel-application",
		ConfigSource: ApplicationConfigSource{
			Mode:          ConfigSourceExternalRef,
			ConfigMapName: "ext-user-cm",
			Files:         []string{"seatunnel.yaml", "hazelcast-master.yaml"},
		},
	}
	tplCustomExternal.ApplyDefaults()
	assembledExternal, err := AssembleApplicationResources(&ApplicationSubmitRequest{
		Template:        tplCustomExternal,
		ApplicationID:   "exthz-0123456789ab",
		ApplicationName: "exthz",
		JobID:           2007,
		JobConfig:       "env {}",
	})
	if err != nil {
		t.Fatalf("AssembleApplicationResources external hazelcast ConfigMap failed: %v", err)
	}
	if len(assembledExternal.ConfigMaps) != 0 {
		t.Fatalf("expected 0 companion ConfigMaps when external_ref already covers hazelcast-master.yaml, got %+v", assembledExternal.ConfigMaps)
	}
	if refs := assembledExternal.ReferencedConfigMaps["ext-user-cm"]; len(refs) != 2 {
		t.Fatalf("expected external_ref hazelcast-master.yaml mount preserved without conflict, got %+v", refs)
	}
}

func TestSubmitApplicationEventReportCompanionConfigMapAndOwnerRef(t *testing.T) {
	ctx := context.Background()

	t.Run("image_default injects event-report-http into job-owned companion ConfigMap", func(t *testing.T) {
		cs := fake.NewSimpleClientset(
			&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "analytics"}},
		)
		cs.PrependReactor("create", "jobs", func(action k8stesting.Action) (bool, runtime.Object, error) {
			j := action.(k8stesting.CreateAction).GetObject().(*batchv1.Job)
			j.UID = types.UID("uid-ev-1")
			return false, j, nil
		})
		tpl := &ApplicationTemplateConfig{
			HostID:         1,
			Namespace:      "analytics",
			Image:          "apache/seatunnel:3.1.0",
			Version:        "3.1.0",
			ServiceAccount: "seatunnel-application",
			ConfigSource:   ApplicationConfigSource{Mode: ConfigSourceImageDefault},
		}
		tpl.ApplyDefaults()
		mgr := NewApplicationManager(newFakeAppClientManager(cs))
		res, err := mgr.SubmitApplication(ctx, &ApplicationSubmitRequest{
			Template:        tpl,
			ApplicationID:   "evapp-0123456789ab",
			ApplicationName: "evapp",
			JobID:           3001,
			JobConfig:       "env {}",
			EventReport: &ApplicationEventReportConfig{
				CallbackURL:       "http://stx.example:17800/api/v1/sync/engine-events/7",
				AuthToken:         "secret-tok",
				ReportNonTerminal: true,
			},
		})
		if err != nil {
			t.Fatalf("SubmitApplication failed: %v", err)
		}
		cm, err := cs.CoreV1().ConfigMaps("analytics").Get(ctx, res.ApplicationID+"-runtime", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("expected companion ConfigMap created: %v", err)
		}
		if len(cm.OwnerReferences) != 1 || cm.OwnerReferences[0].UID != types.UID("uid-ev-1") {
			t.Fatalf("expected Job ownerReference on companion ConfigMap, got %+v", cm.OwnerReferences)
		}
		stYAML := cm.Data["seatunnel.yaml"]
		if !strings.Contains(stYAML, "event-report-http") || !strings.Contains(stYAML, "http://stx.example:17800/api/v1/sync/engine-events/7") || !strings.Contains(stYAML, "Bearer secret-tok") || !strings.Contains(stYAML, "report-non-terminal-job-state: true") {
			t.Fatalf("unexpected injected seatunnel.yaml:\n%s", stYAML)
		}
		createdJob, err := cs.BatchV1().Jobs("analytics").Get(ctx, res.ApplicationID, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get created job failed: %v", err)
		}
		var specEncoded string
		for _, ev := range createdJob.Spec.Template.Spec.Containers[0].Env {
			if ev.Name == AppSpecEnvName {
				specEncoded = ev.Value
			}
		}
		decodedSpec, _ := base64.StdEncoding.DecodeString(specEncoded)
		specProps := decodeJavaPropertiesForTest(string(decodedSpec))
		if specProps["kubernetes.configmap.stx-runtime.ref"] != res.ApplicationID+"-runtime" {
			t.Fatalf("expected legal stx-runtime companion ConfigMap entry, got spec: %+v", specProps)
		}
		for k := range specProps {
			if strings.Contains(k, "stx_runtime") {
				t.Fatalf("unexpected legacy stx_runtime key in spec: %s", k)
			}
		}
	})

	t.Run("stx_managed merges base seatunnel.yaml without duplicate mountPath", func(t *testing.T) {
		cs := fake.NewSimpleClientset(
			&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "analytics"}},
			&corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: "stx-app-cfg-demo", Namespace: "analytics"},
				Data: map[string]string{
					"seatunnel.yaml":          "seatunnel:\n  engine:\n    backup-count: 0\n",
					"log4j2_client.properties": "rootLogger.level=INFO\n",
				},
			},
		)
		cs.PrependReactor("create", "jobs", func(action k8stesting.Action) (bool, runtime.Object, error) {
			j := action.(k8stesting.CreateAction).GetObject().(*batchv1.Job).DeepCopy()
			j.UID = types.UID("uid-ev-2")
			return false, j, nil
		})
		tpl := &ApplicationTemplateConfig{
			HostID:         1,
			Namespace:      "analytics",
			Image:          "apache/seatunnel:3.1.0",
			Version:        "3.1.0",
			ServiceAccount: "seatunnel-application",
			ConfigSource: ApplicationConfigSource{
				Mode:          ConfigSourceSTXManaged,
				ConfigMapName: "stx-app-cfg-demo",
				Files:         []string{"seatunnel.yaml", "log4j2_client.properties"},
			},
		}
		tpl.ApplyDefaults()
		mgr := NewApplicationManager(newFakeAppClientManager(cs))
		res, err := mgr.SubmitApplication(ctx, &ApplicationSubmitRequest{
			Template:        tpl,
			ApplicationID:   "evmanaged-0123456789ab",
			ApplicationName: "evmanaged",
			JobID:           3002,
			JobConfig:       "env {}",
			EventReport: &ApplicationEventReportConfig{
				CallbackURL:       "http://stx.example:17800/api/v1/sync/engine-events/8",
				AuthToken:         "Bearer already-prefixed",
				ReportNonTerminal: true,
			},
		})
		if err != nil {
			t.Fatalf("SubmitApplication failed: %v", err)
		}
		cm, err := cs.CoreV1().ConfigMaps("analytics").Get(ctx, res.ApplicationID+"-runtime", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("expected companion ConfigMap: %v", err)
		}
		if !strings.Contains(cm.Data["seatunnel.yaml"], "backup-count: 0") || !strings.Contains(cm.Data["seatunnel.yaml"], "Bearer already-prefixed") || strings.Contains(cm.Data["seatunnel.yaml"], "Bearer Bearer") {
			t.Fatalf("expected merged base seatunnel.yaml without double Bearer:\n%s", cm.Data["seatunnel.yaml"])
		}
		job, err := cs.BatchV1().Jobs("analytics").Get(ctx, res.ApplicationID, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get job: %v", err)
		}
		seenPaths := map[string]int{}
		for _, m := range job.Spec.Template.Spec.Containers[0].VolumeMounts {
			seenPaths[m.MountPath]++
		}
		if seenPaths["/opt/seatunnel/config/seatunnel.yaml"] != 1 {
			t.Fatalf("expected exactly one seatunnel.yaml mount, got %+v", seenPaths)
		}
		if seenPaths["/opt/seatunnel/config/log4j2_client.properties"] != 1 {
			t.Fatalf("expected base log4j2_client.properties mount preserved, got %+v", seenPaths)
		}
	})
}

func TestApplicationExtraConfigMapsAndSecretProtocol(t *testing.T) {
	ctx := context.Background()

	t.Run("extra configmaps ref + inline data + extra_secret_data", func(t *testing.T) {
		cs := fake.NewSimpleClientset(
			&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "analytics"}},
			&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "hadoop-cm", Namespace: "analytics"}, Data: map[string]string{"core-site.xml": "<configuration/>"}},
		)
		cs.PrependReactor("create", "jobs", func(action k8stesting.Action) (bool, runtime.Object, error) {
			j := action.(k8stesting.CreateAction).GetObject().(*batchv1.Job)
			j.UID = types.UID("uid-extra-1")
			return false, j, nil
		})
		tpl := &ApplicationTemplateConfig{
			HostID:         1,
			Namespace:      "analytics",
			Image:          "apache/seatunnel:3.2.0",
			Version:        "3.2.0",
			ServiceAccount: "seatunnel-application",
			ExtraConfigMaps: []ApplicationConfigMapEntry{
				{
					Entry:      "hadoop",
					Ref:        "hadoop-cm",
					MountPaths: map[string]string{"core-site.xml": "/etc/hadoop/core-site.xml"},
				},
				{
					Entry:      "custom",
					Data:       map[string]string{"extra.properties": "k=v\n"},
					MountPaths: map[string]string{"extra.properties": "/opt/seatunnel/config/extra.properties"},
				},
			},
			ExtraSecretData: map[string]string{
				"API_TOKEN": "super-secret-value",
			},
		}
		tpl.ApplyDefaults()
		mgr := NewApplicationManager(newFakeAppClientManager(cs))
		res, err := mgr.SubmitApplication(ctx, &ApplicationSubmitRequest{
			Template:        tpl,
			ApplicationID:   "extra-0123456789ab",
			ApplicationName: "extra",
			JobID:           4001,
			JobConfig:       "env {}",
		})
		if err != nil {
			t.Fatalf("SubmitApplication failed: %v", err)
		}
		createdCM, err := cs.CoreV1().ConfigMaps("analytics").Get(ctx, "extra-0123456789ab-cfg-custom", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("expected inline data ConfigMap created: %v", err)
		}
		if len(createdCM.OwnerReferences) != 1 || createdCM.OwnerReferences[0].UID != types.UID("uid-extra-1") {
			t.Fatalf("expected Job ownerReference on inline extra ConfigMap, got %+v", createdCM.OwnerReferences)
		}
		sec, err := cs.CoreV1().Secrets("analytics").Get(ctx, res.ApplicationID, metav1.GetOptions{})
		if err != nil || sec.StringData["API_TOKEN"] != "super-secret-value" || sec.StringData[AppJobConfigKey] != "env {}" {
			t.Fatalf("expected job secret carrying job.conf and API_TOKEN, err=%v data=%+v", err, sec)
		}
		job, err := cs.BatchV1().Jobs("analytics").Get(ctx, res.ApplicationID, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get job: %v", err)
		}
		var specEncoded string
		for _, ev := range job.Spec.Template.Spec.Containers[0].Env {
			if ev.Name == AppSpecEnvName {
				specEncoded = ev.Value
			}
		}
		decoded, _ := base64.StdEncoding.DecodeString(specEncoded)
		if strings.Contains(string(decoded), "super-secret-value") {
			t.Fatalf("extra_secret_data value leaked into SEATUNNEL_APPLICATION_SPECIFICATION")
		}
		props := decodeJavaPropertiesForTest(string(decoded))
		if props["kubernetes.configmap.hadoop.ref"] != "hadoop-cm" || props["kubernetes.configmap.hadoop.mount.core-site.xml"] != "/etc/hadoop/core-site.xml" {
			t.Fatalf("missing hadoop extra configmap props: %+v", props)
		}
		if props["kubernetes.configmap.custom.ref"] != "extra-0123456789ab-cfg-custom" || props["kubernetes.configmap.custom.mount.extra.properties"] != "/opt/seatunnel/config/extra.properties" {
			t.Fatalf("missing custom extra configmap props: %+v", props)
		}
		if val, ok := props["kubernetes.secret.data.API_TOKEN"]; !ok || val != "" {
			t.Fatalf("expected empty marker for kubernetes.secret.data.API_TOKEN, ok=%v val=%q", ok, val)
		}
	})

	t.Run("secret_ref mounts external secret and separates job.conf secret", func(t *testing.T) {
		tpl := &ApplicationTemplateConfig{
			HostID:         1,
			Namespace:      "analytics",
			Image:          "apache/seatunnel:3.2.0",
			Version:        "3.2.0",
			ServiceAccount: "seatunnel-application",
			SecretRef:      "corp-runtime-secret",
		}
		tpl.ApplyDefaults()
		assembled, err := AssembleApplicationResources(&ApplicationSubmitRequest{
			Template:        tpl,
			ApplicationID:   "secref-0123456789ab",
			ApplicationName: "secref",
			JobID:           4002,
			JobConfig:       "env {}",
		})
		if err != nil {
			t.Fatalf("AssembleApplicationResources failed: %v", err)
		}
		if _, ok := assembled.ReferencedSecrets["corp-runtime-secret"]; !ok {
			t.Fatalf("expected corp-runtime-secret in ReferencedSecrets, got %+v", assembled.ReferencedSecrets)
		}
		var specEncoded string
		for _, ev := range assembled.Job.Spec.Template.Spec.Containers[0].Env {
			if ev.Name == AppSpecEnvName {
				specEncoded = ev.Value
			}
		}
		decoded, _ := base64.StdEncoding.DecodeString(specEncoded)
		props := decodeJavaPropertiesForTest(string(decoded))
		if props["kubernetes.secret-ref"] != "corp-runtime-secret" {
			t.Fatalf("expected kubernetes.secret-ref=corp-runtime-secret, got %q", props["kubernetes.secret-ref"])
		}
		if _, hasSecretData := props["kubernetes.secret.data.job.conf"]; hasSecretData {
			t.Fatalf("kubernetes.secret-ref must not coexist with kubernetes.secret.data.*")
		}
		if props["kubernetes.job-config-file"] != "/etc/seatunnel-secrets/application-job/job.conf" {
			t.Fatalf("unexpected job-config-file path: %q", props["kubernetes.job-config-file"])
		}
	})

	t.Run("validation rejects secret_ref + extra_secret_data and invalid extra_configmaps", func(t *testing.T) {
		tpl := sampleAppTemplate()
		tpl.SecretRef = "ext-sec"
		tpl.ExtraSecretData = map[string]string{"K": "V"}
		if err := tpl.Validate(); err == nil || !strings.Contains(err.Error(), "secret_ref") {
			t.Fatalf("expected mutual exclusion error, got %v", err)
		}

		tpl.SecretRef = ""
		tpl.ExtraSecretData = map[string]string{AppJobConfigKey: "bad"}
		if err := tpl.Validate(); err == nil || !strings.Contains(err.Error(), AppJobConfigKey) {
			t.Fatalf("expected job.conf override rejection, got %v", err)
		}

		tpl.ExtraSecretData = nil
		tpl.ExtraConfigMaps = []ApplicationConfigMapEntry{{Entry: "runtime", Ref: "x", MountPaths: map[string]string{"a": "/a"}}}
		if err := tpl.Validate(); err == nil || !strings.Contains(err.Error(), "reserved") {
			t.Fatalf("expected reserved entry rejection, got %v", err)
		}
		tpl.ExtraConfigMaps = []ApplicationConfigMapEntry{{Entry: "stx-runtime", Ref: "x", MountPaths: map[string]string{"a": "/a"}}}
		if err := tpl.Validate(); err == nil || !strings.Contains(err.Error(), "reserved") {
			t.Fatalf("expected stx-runtime reserved entry rejection, got %v", err)
		}
		for _, badEntry := range []string{"bad_entry", "BadUpper", "bad.dot", "-leading"} {
			tpl.ExtraConfigMaps = []ApplicationConfigMapEntry{{Entry: badEntry, Ref: "x", MountPaths: map[string]string{"a": "/a"}}}
			if err := tpl.Validate(); err == nil || !strings.Contains(err.Error(), "invalid extra_configmaps entry") {
				t.Fatalf("expected invalid DNS label rejection for %q, got %v", badEntry, err)
			}
		}

		tpl.ExtraConfigMaps = []ApplicationConfigMapEntry{{Entry: "dup", Ref: "x", Data: map[string]string{"a": "1"}}}
		if err := tpl.Validate(); err == nil || !strings.Contains(err.Error(), "both ref and data") {
			t.Fatalf("expected ref+data mutual exclusion error, got %v", err)
		}

		var aliased ApplicationConfigMapEntry
		if err := json.Unmarshal([]byte(`{"entry_name":"hadoop","ref":"hadoop-cm","mount_paths":{"core-site.xml":"/etc/hadoop/core-site.xml"}}`), &aliased); err != nil {
			t.Fatalf("unmarshal entry_name alias failed: %v", err)
		}
		if aliased.Entry != "hadoop" || aliased.Ref != "hadoop-cm" {
			t.Fatalf("expected entry_name alias mapped to Entry, got %+v", aliased)
		}
	})
}

func TestApplicationCompanionRestNodePortService(t *testing.T) {
	ctx := context.Background()
	trueVal := true
	falseVal := false

	t.Run("tri-state default enables NodePort in external mode and disables in in_cluster mode, honoring explicit false", func(t *testing.T) {
		if !DefaultAppExposeMasterNodePort(string(AccessModeExternal)) {
			t.Fatalf("DefaultAppExposeMasterNodePort(external) must be true")
		}
		if DefaultAppExposeMasterNodePort(string(AccessModeInCluster)) || DefaultAppExposeMasterNodePort("") {
			t.Fatalf("DefaultAppExposeMasterNodePort(in_cluster/empty) must be false")
		}
		if EffectiveExposeMasterNodePort(nil) {
			t.Fatalf("EffectiveExposeMasterNodePort(nil) must be false")
		}
		if !EffectiveExposeMasterNodePort(&ApplicationTemplateConfig{AccessMode: AccessModeExternal}) {
			t.Fatalf("EffectiveExposeMasterNodePort(external, nil) must default true")
		}
		if EffectiveExposeMasterNodePort(&ApplicationTemplateConfig{AccessMode: AccessModeExternal, ExposeMasterNodePort: &falseVal}) {
			t.Fatalf("EffectiveExposeMasterNodePort(external, explicit false) must be false")
		}
		if EffectiveExposeMasterNodePort(&ApplicationTemplateConfig{AccessMode: AccessModeInCluster}) {
			t.Fatalf("EffectiveExposeMasterNodePort(in_cluster, nil) must default false")
		}
		if !EffectiveExposeMasterNodePort(&ApplicationTemplateConfig{AccessMode: AccessModeInCluster, ExposeMasterNodePort: &trueVal}) {
			t.Fatalf("EffectiveExposeMasterNodePort(in_cluster, explicit true) must preserve true")
		}

		extDefault := &ApplicationTemplateConfig{
			HostID:         1,
			Namespace:      "analytics",
			AccessMode:     AccessModeExternal,
			Image:          "apache/seatunnel:3.1.0",
			ServiceAccount: "seatunnel-application",
		}
		extDefault.ApplyDefaults()
		if extDefault.ExposeMasterNodePort == nil || !*extDefault.ExposeMasterNodePort {
			t.Fatalf("external mode ExposeMasterNodePort must default true, got %+v", extDefault.ExposeMasterNodePort)
		}
		assembledDefault, err := AssembleApplicationResources(&ApplicationSubmitRequest{
			Template:        extDefault,
			ApplicationID:   "exton-0123456789ab",
			ApplicationName: "exton",
			JobID:           5000,
			JobConfig:       "env {}",
		})
		if err != nil {
			t.Fatalf("AssembleApplicationResources failed: %v", err)
		}
		if assembledDefault.RestNodePortService == nil || assembledDefault.RestNodePortAPIMode != "v1" || assembledDefault.RestNodePortTargetPort != 5801 {
			t.Fatalf("expected default external mode to create companion NodePort service, got %+v", assembledDefault.RestNodePortService)
		}

		extExplicitOff := &ApplicationTemplateConfig{
			HostID:               1,
			Namespace:            "analytics",
			AccessMode:           AccessModeExternal,
			Image:                "apache/seatunnel:3.1.0",
			ServiceAccount:       "seatunnel-application",
			ExposeMasterNodePort: &falseVal,
		}
		extExplicitOff.ApplyDefaults()
		if extExplicitOff.ExposeMasterNodePort == nil || *extExplicitOff.ExposeMasterNodePort {
			t.Fatalf("explicit false ExposeMasterNodePort must be preserved, got %+v", extExplicitOff.ExposeMasterNodePort)
		}
		assembledOff, err := AssembleApplicationResources(&ApplicationSubmitRequest{
			Template:        extExplicitOff,
			ApplicationID:   "extoff-0123456789ab",
			ApplicationName: "extoff",
			JobID:           5001,
			JobConfig:       "env {}",
		})
		if err != nil {
			t.Fatalf("AssembleApplicationResources failed: %v", err)
		}
		if assembledOff.RestNodePortService != nil {
			t.Fatalf("expected no RestNodePortService when ExposeMasterNodePort is explicitly false, got %+v", assembledOff.RestNodePortService)
		}
		if assembledOff.Service == nil || assembledOff.Service.Spec.ClusterIP != corev1.ClusterIPNone {
			t.Fatalf("expected Headless Service unchanged, got %+v", assembledOff.Service)
		}

		inClusterDefault := &ApplicationTemplateConfig{
			HostID:         1,
			Namespace:      "analytics",
			AccessMode:     AccessModeInCluster,
			Image:          "apache/seatunnel:3.1.1",
			ServiceAccount: "seatunnel-application",
		}
		inClusterDefault.ApplyDefaults()
		if inClusterDefault.ExposeMasterNodePort == nil || *inClusterDefault.ExposeMasterNodePort {
			t.Fatalf("in_cluster mode ExposeMasterNodePort must default false, got %+v", inClusterDefault.ExposeMasterNodePort)
		}
	})

	t.Run("in_cluster mode never creates companion NodePort service even if flag is true", func(t *testing.T) {
		tpl := &ApplicationTemplateConfig{
			HostID:               1,
			Namespace:            "analytics",
			AccessMode:           AccessModeInCluster,
			Image:                "apache/seatunnel:3.1.1",
			ServiceAccount:       "seatunnel-application",
			ExposeMasterNodePort: &trueVal,
		}
		tpl.ApplyDefaults()
		assembled, err := AssembleApplicationResources(&ApplicationSubmitRequest{
			Template:        tpl,
			ApplicationID:   "incl-0123456789ab",
			ApplicationName: "incl",
			JobID:           5002,
			JobConfig:       "env {}",
		})
		if err != nil {
			t.Fatalf("AssembleApplicationResources failed: %v", err)
		}
		if assembled.RestNodePortService != nil {
			t.Fatalf("in_cluster must not create companion NodePort service, got %+v", assembled.RestNodePortService)
		}
	})

	t.Run("external 3.1.0 with rest v1 enabled creates <appID>-rest NodePort targeting 5801 and keeps headless service", func(t *testing.T) {
		cs := fake.NewSimpleClientset(
			&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "analytics"}},
		)
		cs.PrependReactor("create", "jobs", func(action k8stesting.Action) (bool, runtime.Object, error) {
			j := action.(k8stesting.CreateAction).GetObject().(*batchv1.Job)
			j.UID = types.UID("job-uid-v1")
			return false, j, nil
		})
		tpl := &ApplicationTemplateConfig{
			HostID:               1,
			Namespace:            "analytics",
			AccessMode:           AccessModeExternal,
			Image:                "apache/seatunnel:3.1.0",
			ServiceAccount:       "seatunnel-application",
			ExposeMasterNodePort: &trueVal,
		}
		tpl.ApplyDefaults()
		mgr := NewApplicationManager(newFakeAppClientManager(cs))
		res, err := mgr.SubmitApplication(ctx, &ApplicationSubmitRequest{
			Template:        tpl,
			ApplicationID:   "extv1-0123456789ab",
			ApplicationName: "extv1",
			JobID:           5003,
			JobConfig:       "env {}",
		})
		if err != nil {
			t.Fatalf("SubmitApplication failed: %v", err)
		}
		wantRestSvc := ApplicationRestNodePortServiceName(res.ApplicationID)
		if res.RestNodePortService != wantRestSvc || res.RestNodePortAPIMode != "v1" || res.RestNodePortTargetPort != 5801 {
			t.Fatalf("unexpected RestNodePort result: %+v", res)
		}
		headless, err := cs.CoreV1().Services("analytics").Get(ctx, res.ApplicationID, metav1.GetOptions{})
		if err != nil || headless.Spec.ClusterIP != corev1.ClusterIPNone || !headless.Spec.PublishNotReadyAddresses {
			t.Fatalf("expected Headless Service untouched, err=%v svc=%+v", err, headless)
		}
		restSvc, err := cs.CoreV1().Services("analytics").Get(ctx, wantRestSvc, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("expected companion NodePort service %q: %v", wantRestSvc, err)
		}
		if restSvc.Spec.Type != corev1.ServiceTypeNodePort || len(restSvc.Spec.Ports) != 1 || restSvc.Spec.Ports[0].Port != 5801 || restSvc.Spec.Ports[0].Name != "hazelcast" {
			t.Fatalf("unexpected companion v1 service spec: %+v", restSvc.Spec)
		}
		if restSvc.Spec.Selector[AppLabelApplicationID] != res.ApplicationID || restSvc.Spec.Selector[AppLabelRole] != AppRoleMaster {
			t.Fatalf("unexpected companion selector: %+v", restSvc.Spec.Selector)
		}
		if len(restSvc.OwnerReferences) != 1 || restSvc.OwnerReferences[0].Kind != "Job" || restSvc.OwnerReferences[0].UID != types.UID("job-uid-v1") {
			t.Fatalf("expected Master Job ownerReference on companion service, got %+v", restSvc.OwnerReferences)
		}

		restSvc.Spec.Ports[0].NodePort = 31580
		if _, err := cs.CoreV1().Services("analytics").Update(ctx, restSvc, metav1.UpdateOptions{}); err != nil {
			t.Fatalf("update nodeport failed: %v", err)
		}
		epExt, targetPort, portName, err := mgr.ResolveRestNodePortEndpoint(ctx, 1, "analytics", wantRestSvc, "https://203.0.113.10:17800/stx")
		if err != nil || epExt != "http://203.0.113.10:31580" || targetPort != 5801 || portName != "hazelcast" {
			t.Fatalf("ResolveRestNodePortEndpoint with external_base_url mismatch: ep=%q port=%d name=%q err=%v", epExt, targetPort, portName, err)
		}
		epAPI, _, _, err := mgr.ResolveRestNodePortEndpoint(ctx, 1, "analytics", wantRestSvc, "")
		if err != nil || epAPI != "http://127.0.0.1:31580" {
			t.Fatalf("ResolveRestNodePortEndpoint fallback to APIHost mismatch: ep=%q err=%v", epAPI, err)
		}

		if err := mgr.DeleteRestNodePortService(ctx, 1, "analytics", wantRestSvc); err != nil {
			t.Fatalf("DeleteRestNodePortService failed: %v", err)
		}
		if _, err := cs.CoreV1().Services("analytics").Get(ctx, wantRestSvc, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			t.Fatalf("expected companion service deleted, got err=%v", err)
		}
		if err := mgr.DeleteRestNodePortService(ctx, 1, "analytics", wantRestSvc); err != nil {
			t.Fatalf("DeleteRestNodePortService must be idempotent on NotFound: %v", err)
		}
		if err := mgr.DeleteApplicationService(ctx, 1, "analytics", res.ApplicationID); err != nil {
			t.Fatalf("DeleteApplicationService failed: %v", err)
		}
		if _, err := cs.CoreV1().Services("analytics").Get(ctx, res.ApplicationID, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			t.Fatalf("expected headless service deleted, got err=%v", err)
		}
		if err := mgr.DeleteApplicationService(ctx, 1, "analytics", res.ApplicationID); err != nil {
			t.Fatalf("DeleteApplicationService must be idempotent on NotFound: %v", err)
		}
	})

	t.Run("DeleteApplicationService ignores Forbidden for zero-delete RBAC hosts", func(t *testing.T) {
		cs := fake.NewSimpleClientset()
		cs.PrependReactor("delete", "services", func(_ k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "services"}, "app-1", errors.New("forbidden"))
		})
		mgr := NewApplicationManager(newFakeAppClientManager(cs))
		if err := mgr.DeleteApplicationService(ctx, 1, "analytics", "app-1"); err != nil {
			t.Fatalf("DeleteApplicationService must ignore Forbidden, got %v", err)
		}
	})

	t.Run("external 3.1.1+ creates <appID>-rest NodePort targeting 8080 V2", func(t *testing.T) {
		tpl := &ApplicationTemplateConfig{
			HostID:               1,
			Namespace:            "analytics",
			AccessMode:           AccessModeExternal,
			Image:                "apache/seatunnel:3.1.1",
			ServiceAccount:       "seatunnel-application",
			ExposeMasterNodePort: &trueVal,
		}
		tpl.ApplyDefaults()
		assembled, err := AssembleApplicationResources(&ApplicationSubmitRequest{
			Template:        tpl,
			ApplicationID:   "extv2-0123456789ab",
			ApplicationName: "extv2",
			JobID:           5004,
			JobConfig:       "env {}",
		})
		if err != nil {
			t.Fatalf("AssembleApplicationResources failed: %v", err)
		}
		if assembled.RestNodePortService == nil || assembled.RestNodePortAPIMode != "v2" || assembled.RestNodePortTargetPort != 8080 {
			t.Fatalf("expected v2 8080 companion service, got svc=%+v mode=%q port=%d", assembled.RestNodePortService, assembled.RestNodePortAPIMode, assembled.RestNodePortTargetPort)
		}
		if len(assembled.RestNodePortService.Spec.Ports) != 1 || assembled.RestNodePortService.Spec.Ports[0].Port != 8080 || assembled.RestNodePortService.Spec.Ports[0].Name != "http" {
			t.Fatalf("unexpected v2 companion ports: %+v", assembled.RestNodePortService.Spec.Ports)
		}
	})

	t.Run("external 3.1.0 with rest v1 explicitly disabled creates no companion NodePort service", func(t *testing.T) {
		tpl := &ApplicationTemplateConfig{
			HostID:                1,
			Namespace:             "analytics",
			AccessMode:            AccessModeExternal,
			Image:                 "apache/seatunnel:3.1.0",
			ServiceAccount:        "seatunnel-application",
			EnableHazelcastRestV1: &falseVal,
			ExposeMasterNodePort:  &trueVal,
		}
		tpl.ApplyDefaults()
		assembled, err := AssembleApplicationResources(&ApplicationSubmitRequest{
			Template:        tpl,
			ApplicationID:   "extnone-0123456789ab",
			ApplicationName: "extnone",
			JobID:           5005,
			JobConfig:       "env {}",
		})
		if err != nil {
			t.Fatalf("AssembleApplicationResources failed: %v", err)
		}
		if assembled.RestNodePortService != nil {
			t.Fatalf("expected nil RestNodePortService when neither V2 nor V1 is enabled, got %+v", assembled.RestNodePortService)
		}
	})
}

func TestTemplateRuntimeConfigMapReuseAndConcurrency(t *testing.T) {
	ctx := context.Background()

	t.Run("TemplateRuntimeConfigMapName normalizes to legal DNS label", func(t *testing.T) {
		cases := []struct {
			in   string
			want string
		}{
			{in: "prodapp", want: "stx-app-runtime-prodapp"},
			{in: " My_Prod.App! ", want: "stx-app-runtime-my-prod-app"},
			{in: "", want: "stx-app-runtime-seatunnel"},
			{in: "---", want: "stx-app-runtime-seatunnel"},
			{in: strings.Repeat("a", 80), want: "stx-app-runtime-" + strings.Repeat("a", 47)},
		}
		for _, tc := range cases {
			got := TemplateRuntimeConfigMapName(tc.in)
			if got != tc.want {
				t.Fatalf("TemplateRuntimeConfigMapName(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if len(got) > 63 || !reConfigMapEntry.MatchString(got) {
				t.Fatalf("TemplateRuntimeConfigMapName(%q) produced invalid DNS label %q", tc.in, got)
			}
		}
	})

	t.Run("reuses single template-level runtime ConfigMap across jobs without OwnerReference", func(t *testing.T) {
		cs := fake.NewSimpleClientset(
			&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "analytics"}},
		)
		var uidSeq atomic.Int32
		cs.PrependReactor("create", "jobs", func(action k8stesting.Action) (bool, runtime.Object, error) {
			j := action.(k8stesting.CreateAction).GetObject().(*batchv1.Job).DeepCopy()
			j.UID = types.UID(fmt.Sprintf("uid-tpl-%d", uidSeq.Add(1)))
			return false, j, nil
		})
		tpl := &ApplicationTemplateConfig{
			HostID:         1,
			Namespace:      "analytics",
			Image:          "apache/seatunnel:3.1.0",
			Version:        "3.1.0",
			ServiceAccount: "seatunnel-application",
			ConfigSource:   ApplicationConfigSource{Mode: ConfigSourceImageDefault},
		}
		tpl.ApplyDefaults()
		mgr := NewApplicationManager(newFakeAppClientManager(cs))

		for i, appID := range []string{"tpljob-111111111111", "tpljob-222222222222"} {
			res, err := mgr.SubmitApplication(ctx, &ApplicationSubmitRequest{
				Template:            tpl,
				ApplicationID:       appID,
				ApplicationName:     "tpljob",
				JobID:               int64(6000 + i),
				JobConfig:           "env {}",
				TemplateClusterID:   42,
				TemplateClusterCode: "prodapp",
				SyncJobInstanceID:   uint(900 + i),
				EventReport: &ApplicationEventReportConfig{
					CallbackURL:       "http://stx.example:17800/api/v1/sync/engine-events/42",
					AuthToken:         "tok-1",
					ReportNonTerminal: true,
				},
			})
			if err != nil {
				t.Fatalf("SubmitApplication #%d failed: %v", i, err)
			}
			if _, err := cs.CoreV1().ConfigMaps("analytics").Get(ctx, res.ApplicationID+"-runtime", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
				t.Fatalf("expected no per-job runtime ConfigMap %s-runtime, got err=%v", res.ApplicationID, err)
			}
		}

		cmList, err := cs.CoreV1().ConfigMaps("analytics").List(ctx, metav1.ListOptions{})
		if err != nil {
			t.Fatalf("list configmaps: %v", err)
		}
		if len(cmList.Items) != 1 || cmList.Items[0].Name != "stx-app-runtime-prodapp" {
			t.Fatalf("expected exactly one template runtime ConfigMap stx-app-runtime-prodapp, got %+v", cmList.Items)
		}
		cm := cmList.Items[0]
		if len(cm.OwnerReferences) != 0 {
			t.Fatalf("template runtime ConfigMap must not have Job OwnerReferences, got %+v", cm.OwnerReferences)
		}
		if cm.Labels[LabelManagedByKey] != LabelManagedByValue ||
			cm.Labels[LabelComponentKey] != AppComponentRuntimeConfig ||
			cm.Labels[LabelClusterCodeKey] != "prodapp" ||
			cm.Labels[AppLabelSTXTemplateID] != "42" {
			t.Fatalf("unexpected template runtime ConfigMap labels: %+v", cm.Labels)
		}
		if _, hasApp := cm.Labels[AppLabelApplicationID]; hasApp {
			t.Fatalf("template runtime ConfigMap must not carry %s label", AppLabelApplicationID)
		}
		if _, hasJob := cm.Labels[AppLabelSTXJobInstanceID]; hasJob {
			t.Fatalf("template runtime ConfigMap must not carry %s label", AppLabelSTXJobInstanceID)
		}
		if !strings.Contains(cm.Data["seatunnel.yaml"], "tok-1") || !strings.Contains(cm.Data["hazelcast-master.yaml"], "enabled: true") {
			t.Fatalf("unexpected template runtime ConfigMap data: %+v", cm.Data)
		}

		_, err = mgr.SubmitApplication(ctx, &ApplicationSubmitRequest{
			Template:            tpl,
			ApplicationID:       "tpljob-333333333333",
			ApplicationName:     "tpljob",
			JobID:               6003,
			JobConfig:           "env {}",
			TemplateClusterID:   42,
			TemplateClusterCode: "prodapp",
			EventReport: &ApplicationEventReportConfig{
				CallbackURL:       "http://stx.example:17800/api/v1/sync/engine-events/42",
				AuthToken:         "tok-updated",
				ReportNonTerminal: true,
			},
		})
		if err != nil {
			t.Fatalf("SubmitApplication update sync failed: %v", err)
		}
		updatedCM, err := cs.CoreV1().ConfigMaps("analytics").Get(ctx, "stx-app-runtime-prodapp", metav1.GetOptions{})
		if err != nil || !strings.Contains(updatedCM.Data["seatunnel.yaml"], "tok-updated") {
			t.Fatalf("expected template runtime ConfigMap updated in place, err=%v data=%+v", err, updatedCM.Data)
		}
	})

	t.Run("retries on Create AlreadyExists and Update Conflict and handles concurrent submissions", func(t *testing.T) {
		cs := fake.NewSimpleClientset(
			&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "analytics"}},
		)
		var injectedAlreadyExists atomic.Bool
		var injectedConflict atomic.Bool
		cs.PrependReactor("create", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
			cm := action.(k8stesting.CreateAction).GetObject().(*corev1.ConfigMap).DeepCopy()
			if cm.Name == "stx-app-runtime-racecode" && injectedAlreadyExists.CompareAndSwap(false, true) {
				existing := cm.DeepCopy()
				existing.Data = map[string]string{"seatunnel.yaml": "old-content"}
				_ = cs.Tracker().Add(existing)
				return true, nil, apierrors.NewAlreadyExists(schema.GroupResource{Resource: "configmaps"}, cm.Name)
			}
			return false, nil, nil
		})
		cs.PrependReactor("update", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
			cm := action.(k8stesting.UpdateAction).GetObject().(*corev1.ConfigMap)
			if cm.Name == "stx-app-runtime-racecode" && injectedConflict.CompareAndSwap(false, true) {
				return true, nil, apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, cm.Name, errors.New("rv mismatch"))
			}
			return false, nil, nil
		})

		tpl := &ApplicationTemplateConfig{
			HostID:         1,
			Namespace:      "analytics",
			Image:          "apache/seatunnel:3.1.0",
			Version:        "3.1.0",
			ServiceAccount: "seatunnel-application",
		}
		tpl.ApplyDefaults()
		mgr := NewApplicationManager(newFakeAppClientManager(cs))

		var wg sync.WaitGroup
		errCh := make(chan error, 5)
		for i := 0; i < 5; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				_, err := mgr.SubmitApplication(ctx, &ApplicationSubmitRequest{
					Template:            tpl,
					ApplicationID:       fmt.Sprintf("racejob-%012d", idx),
					ApplicationName:     "racejob",
					JobID:               int64(7000 + idx),
					JobConfig:           "env {}",
					TemplateClusterID:   77,
					TemplateClusterCode: "racecode",
					EventReport: &ApplicationEventReportConfig{
						CallbackURL:       "http://stx.example:17800/api/v1/sync/engine-events/77",
						AuthToken:         "race-token",
						ReportNonTerminal: true,
					},
				})
				if err != nil {
					errCh <- err
				}
			}(i)
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("concurrent SubmitApplication failed: %v", err)
		}
		if !injectedAlreadyExists.Load() || !injectedConflict.Load() {
			t.Fatalf("expected both AlreadyExists and Conflict retry paths exercised")
		}
		cm, err := cs.CoreV1().ConfigMaps("analytics").Get(ctx, "stx-app-runtime-racecode", metav1.GetOptions{})
		if err != nil || !strings.Contains(cm.Data["seatunnel.yaml"], "race-token") {
			t.Fatalf("expected final synced template runtime ConfigMap, err=%v cm=%+v", err, cm)
		}
	})
}

func TestIsStartupWaitingReasonAndApplicationStatus(t *testing.T) {
	if !IsStartupWaitingReason("ContainerCreating") || !IsStartupWaitingReason("PodInitializing") {
		t.Fatalf("expected ContainerCreating and PodInitializing to be startup waiting reasons")
	}
	if IsStartupWaitingReason("ImagePullBackOff") || IsStartupWaitingReason("CrashLoopBackOff") {
		t.Fatalf("expected ImagePullBackOff and CrashLoopBackOff not to be startup waiting reasons")
	}

	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-starting-1",
				Namespace: "ns1",
				Labels:    map[string]string{AppLabelApplicationID: "app-starting-1"},
			},
			Status: batchv1.JobStatus{Active: 1},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-starting-1-master",
				Namespace: "ns1",
				Labels: map[string]string{
					AppLabelApplicationID: "app-starting-1",
					AppLabelRole:          AppRoleMaster,
				},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodPending,
				ContainerStatuses: []corev1.ContainerStatus{
					{
						Name: "seatunnel",
						State: corev1.ContainerState{
							Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"},
						},
					},
				},
			},
		},
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-pullfail-1",
				Namespace: "ns1",
				Labels:    map[string]string{AppLabelApplicationID: "app-pullfail-1"},
			},
			Status: batchv1.JobStatus{Active: 1},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-pullfail-1-master",
				Namespace: "ns1",
				Labels: map[string]string{
					AppLabelApplicationID: "app-pullfail-1",
					AppLabelRole:          AppRoleMaster,
				},
			},
			Status: corev1.PodStatus{
				Phase: corev1.PodPending,
				ContainerStatuses: []corev1.ContainerStatus{
					{
						Name: "seatunnel",
						State: corev1.ContainerState{
							Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "pull failed"},
						},
					},
				},
			},
		},
	)

	mgr := NewApplicationManager(newFakeAppClientManager(cs))

	starting, err := mgr.GetApplicationStatus(ctx, 1, "ns1", "app-starting-1")
	if err != nil {
		t.Fatalf("GetApplicationStatus starting failed: %v", err)
	}
	if starting.State != AppStateDeploying || starting.FailureReason != "" {
		t.Fatalf("expected deploying with empty failure reason for ContainerCreating, got %+v", starting)
	}

	pullFail, err := mgr.GetApplicationStatus(ctx, 1, "ns1", "app-pullfail-1")
	if err != nil {
		t.Fatalf("GetApplicationStatus pullFail failed: %v", err)
	}
	if !strings.Contains(pullFail.FailureReason, "ImagePullBackOff") {
		t.Fatalf("expected ImagePullBackOff failure reason, got %+v", pullFail)
	}
}

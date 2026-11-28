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
	"errors"
	"strings"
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
		"kubernetes.env.DB_PASS":                            "secret:db-secret:password",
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

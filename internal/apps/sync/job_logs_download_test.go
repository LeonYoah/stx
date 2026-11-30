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

package sync

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	fakerest "k8s.io/client-go/rest/fake"

	"github.com/LeonYoah/stx/internal/apps/auth"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

type capturedPodLogCall struct {
	podName    string
	tailLines  *int64
	limitBytes *int64
	container  string
}

type windowAwarePodLogClientset struct {
	kubernetes.Interface
	mu    sync.Mutex
	logs  map[string]string
	calls []capturedPodLogCall
}

func (c *windowAwarePodLogClientset) CoreV1() corev1client.CoreV1Interface {
	return &windowAwarePodLogCoreV1{CoreV1Interface: c.Interface.CoreV1(), parent: c}
}

func (c *windowAwarePodLogClientset) lastCall() capturedPodLogCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.calls) == 0 {
		return capturedPodLogCall{}
	}
	return c.calls[len(c.calls)-1]
}

type windowAwarePodLogCoreV1 struct {
	corev1client.CoreV1Interface
	parent *windowAwarePodLogClientset
}

func (c *windowAwarePodLogCoreV1) Pods(namespace string) corev1client.PodInterface {
	return &windowAwarePodLogPods{PodInterface: c.CoreV1Interface.Pods(namespace), namespace: namespace, parent: c.parent}
}

type windowAwarePodLogPods struct {
	corev1client.PodInterface
	namespace string
	parent    *windowAwarePodLogClientset
}

func (c *windowAwarePodLogPods) GetLogs(name string, opts *corev1.PodLogOptions) *rest.Request {
	call := capturedPodLogCall{podName: name}
	if opts != nil {
		call.container = opts.Container
		if opts.TailLines != nil {
			v := *opts.TailLines
			call.tailLines = &v
		}
		if opts.LimitBytes != nil {
			v := *opts.LimitBytes
			call.limitBytes = &v
		}
	}
	c.parent.mu.Lock()
	c.parent.calls = append(c.parent.calls, call)
	raw, exists := c.parent.logs[name]
	c.parent.mu.Unlock()

	if !exists {
		fakeClient := &fakerest.RESTClient{
			Client: fakerest.CreateHTTPClient(func(_ *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Body:       io.NopCloser(strings.NewReader("pod not found")),
				}, nil
			}),
			NegotiatedSerializer: scheme.Codecs.WithoutConversion(),
			GroupVersion:         corev1.SchemeGroupVersion,
			VersionedAPIPath:     "/api/v1/namespaces/" + c.namespace + "/pods/" + name + "/log",
		}
		return fakeClient.Request()
	}

	body := raw
	if call.tailLines != nil && *call.tailLines > 0 {
		trimmed := strings.TrimSuffix(body, "\n")
		lines := strings.Split(trimmed, "\n")
		if int64(len(lines)) > *call.tailLines {
			lines = lines[len(lines)-int(*call.tailLines):]
			body = strings.Join(lines, "\n") + "\n"
		}
	}
	if call.limitBytes != nil && *call.limitBytes > 0 && int64(len(body)) > *call.limitBytes {
		body = body[:*call.limitBytes]
	}

	fakeClient := &fakerest.RESTClient{
		Client: fakerest.CreateHTTPClient(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}),
		NegotiatedSerializer: scheme.Codecs.WithoutConversion(),
		GroupVersion:         corev1.SchemeGroupVersion,
		VersionedAPIPath:     "/api/v1/namespaces/" + c.namespace + "/pods/" + name + "/log",
	}
	return fakeClient.Request()
}

func makeNumberedLogLines(start, count int, suffix string) string {
	var b strings.Builder
	for i := 0; i < count; i++ {
		fmt.Fprintf(&b, "2026-11-29 10:00:%02d INFO [Engine] line-%05d %s\n", i%60, start+i, suffix)
	}
	return b.String()
}

func TestSliceLogChunkByOffset_CursorResetOnShrinkAndWindowRoll(t *testing.T) {
	t.Run("parsedOffset greater than totalSize returns cursor_reset and tail slice", func(t *testing.T) {
		shortWindow := makeNumberedLogLines(2001, 20, "short")
		chunk, nextOffset, totalSize, cursorReset, _ := sliceLogChunkByOffset(shortWindow, "999999", 512)
		if !cursorReset {
			t.Fatalf("expected cursorReset=true when parsedOffset > totalSize")
		}
		if totalSize != int64(len(shortWindow)) {
			t.Fatalf("totalSize = %d, want %d", totalSize, len(shortWindow))
		}
		if chunk == "" || !strings.Contains(chunk, "line-02020") {
			t.Fatalf("expected new tail slice containing latest line, got %q", chunk)
		}
		if len(chunk) > 512 {
			t.Fatalf("tail slice exceeded limitBytes: %d", len(chunk))
		}

		eofChunk, eofNext, _, eofReset, _ := sliceLogChunkByOffset(shortWindow, nextOffset, 512)
		if eofReset || eofChunk != "" || eofNext != nextOffset {
			t.Fatalf("expected stable empty delta after reset: chunk=%q reset=%v next=%q want=%q", eofChunk, eofReset, eofNext, nextOffset)
		}
	})

	t.Run("sliding window roll with equal or larger byte length triggers cursor_reset via anchor", func(t *testing.T) {
		window1 := makeNumberedLogLines(1, 30, "aaaaaaaaaa")
		chunk1, cursor1, _, reset1, _ := sliceLogChunkByOffset(window1, "", 65536)
		if reset1 || chunk1 != window1 {
			t.Fatalf("initial fetch mismatch: reset=%v len=%d", reset1, len(chunk1))
		}

		window2 := window1 + makeNumberedLogLines(31, 5, "bbbbbbbbbb")
		chunk2, cursor2, _, reset2, _ := sliceLogChunkByOffset(window2, cursor1, 65536)
		if reset2 {
			t.Fatalf("pure append without window roll must not trigger cursor_reset")
		}
		if strings.Contains(chunk2, "line-00001") || !strings.Contains(chunk2, "line-00035") {
			t.Fatalf("expected incremental delta only, got %q", chunk2)
		}

		rolledWindow := makeNumberedLogLines(20, 35, "cccccccccccccccccccc")
		if len(rolledWindow) < len(window2) {
			t.Fatalf("test setup error: rolledWindow must be at least as large as window2")
		}
		chunk3, cursor3, _, reset3, _ := sliceLogChunkByOffset(rolledWindow, cursor2, 65536)
		if !reset3 {
			t.Fatalf("expected cursor_reset=true when sliding window head rolled forward")
		}
		if !strings.Contains(chunk3, "line-00020") || !strings.Contains(chunk3, "line-00054") {
			t.Fatalf("expected fresh replacement window after roll, got len=%d", len(chunk3))
		}

		eofChunk, _, _, eofReset, _ := sliceLogChunkByOffset(rolledWindow, cursor3, 65536)
		if eofReset || eofChunk != "" {
			t.Fatalf("expected empty delta at stable cursor after roll, got reset=%v chunk=%q", eofReset, eofChunk)
		}
	})
}

func TestGetJobLogs_K8sAppTailLinesTieredHasMoreAndTruncated(t *testing.T) {
	ctx := context.Background()
	db := newAppTestDB(t)

	bigMasterLogs := makeNumberedLogLines(1, 10500, "payload-data")
	smallWorkerLogs := makeNumberedLogLines(1, 40, "worker-ok")

	rawCS := fake.NewSimpleClientset(
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-big-master",
				Namespace: "app-ns",
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "app-big",
					k8s.AppLabelRole:          k8s.AppRoleMaster,
				},
			},
			Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: k8s.AppContainerName}}},
			Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.0.10"},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-big-worker-0",
				Namespace: "app-ns",
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "app-big",
					k8s.AppLabelRole:          k8s.AppRoleWorker,
				},
			},
			Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: k8s.AppContainerName}}},
			Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.0.11"},
		},
	)
	captureCS := &windowAwarePodLogClientset{
		Interface: rawCS,
		logs: map[string]string{
			"app-big-master":   bigMasterLogs,
			"app-big-worker-0": smallWorkerLogs,
		},
	}
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return captureCS, nil
		},
	)

	tpl := newAppTemplateCluster(18, k8s.AccessModeExternal, 8080)
	svc := NewService(NewRepository(db))
	svc.SetK8sClientManager(k8sMgr)
	svc.SetApplicationClusterProvider(&multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{18: tpl}})
	svc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, nil))

	job := &JobInstance{
		TaskID:        12,
		TaskVersion:   1,
		ClusterID:     18,
		RunType:       RunTypeRun,
		PlatformJobID: "9101",
		EngineJobID:   "9101",
		Status:        JobStatusRunning,
		SubmitSpec: JSONMap{
			"cluster_id":              18,
			submitSpecAppBackendKey:   appBackendNameK8s,
			submitSpecAppIDKey:        "app-big",
			submitSpecAppNamespaceKey: "app-ns",
		},
		ResultPreview: JSONMap{},
		CreatedBy:     1,
	}
	if err := svc.repo.CreateJobInstance(ctx, job); err != nil {
		t.Fatalf("create job: %v", err)
	}
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}

	r2000, err := svc.GetJobLogsWithAppOptions(ctx, admin, job.ID, "", 65536, "", "", "master", "", 0)
	if err != nil {
		t.Fatalf("tail 2000 failed: %v", err)
	}
	if r2000.TailLines != 2000 || !r2000.HasMore || !r2000.Truncated || r2000.CursorReset {
		t.Fatalf("unexpected tail 2000 metadata: %+v", r2000)
	}
	c2000 := captureCS.lastCall()
	if c2000.tailLines == nil || *c2000.tailLines != 2000 || c2000.limitBytes == nil || *c2000.limitBytes != 2*1024*1024 {
		t.Fatalf("unexpected k8s options for 2000: %+v", c2000)
	}

	r5000, err := svc.GetJobLogsWithAppOptions(ctx, admin, job.ID, "", 65536, "", "", "master", "", 5000)
	if err != nil {
		t.Fatalf("tail 5000 failed: %v", err)
	}
	if r5000.TailLines != 5000 || !r5000.HasMore || !r5000.Truncated || r5000.CursorReset {
		t.Fatalf("unexpected tail 5000 metadata: %+v", r5000)
	}
	if countLogLines(r5000.Logs) != 5000 {
		t.Fatalf("expected 5000 lines returned on window expand, got %d", countLogLines(r5000.Logs))
	}
	c5000 := captureCS.lastCall()
	if c5000.tailLines == nil || *c5000.tailLines != 5000 || c5000.limitBytes == nil || *c5000.limitBytes != 4*1024*1024 {
		t.Fatalf("unexpected k8s options for 5000: %+v", c5000)
	}

	r10000, err := svc.GetJobLogsWithAppOptions(ctx, admin, job.ID, "", 65536, "", "", "master", "", 10000)
	if err != nil {
		t.Fatalf("tail 10000 failed: %v", err)
	}
	if r10000.TailLines != 10000 || r10000.HasMore || !r10000.Truncated {
		t.Fatalf("unexpected tail 10000 metadata: tail=%d has_more=%v truncated=%v", r10000.TailLines, r10000.HasMore, r10000.Truncated)
	}
	if countLogLines(r10000.Logs) != 10000 {
		t.Fatalf("expected 10000 lines returned, got %d", countLogLines(r10000.Logs))
	}
	c10000 := captureCS.lastCall()
	if c10000.tailLines == nil || *c10000.tailLines != 10000 || c10000.limitBytes == nil || *c10000.limitBytes != 8*1024*1024 {
		t.Fatalf("unexpected k8s options for 10000: %+v", c10000)
	}

	rClamped, err := svc.GetJobLogsWithAppOptions(ctx, admin, job.ID, "", 65536, "", "", "master", "", 50000)
	if err != nil {
		t.Fatalf("clamped tail failed: %v", err)
	}
	if rClamped.TailLines != 10000 || rClamped.HasMore || !rClamped.Truncated {
		t.Fatalf("expected clamped tail=10000 has_more=false truncated=true, got %+v", rClamped)
	}

	rWorker, err := svc.GetJobLogsWithAppOptions(ctx, admin, job.ID, "", 65536, "", "", "worker", "", 2000)
	if err != nil {
		t.Fatalf("small worker logs failed: %v", err)
	}
	if rWorker.HasMore || rWorker.Truncated || rWorker.TailLines != 2000 {
		t.Fatalf("expected small worker pod has_more=false truncated=false tail=2000, got %+v", rWorker)
	}
}

func setupDownloadTestRouter(svc *Service, user *auth.User) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if user != nil {
			c.Set(auth.ContextKeyUser, user)
		}
		c.Next()
	})
	h := NewHandler(svc)
	r.GET("/api/v1/sync/jobs/:id/logs/download", h.DownloadJobLogs)
	return r
}

func TestDownloadJobLogs_K8sApplicationLiveStreamAndSnapshotFallback(t *testing.T) {
	ctx := context.Background()
	db := newAppTestDB(t)

	masterLog := "2026-11-29 10:00:01 INFO [Master] boot password=super-secret-value\n2026-11-29 10:00:02 INFO [Master] completed\n"
	workerLog := "2026-11-29 10:00:01 INFO [Worker] executing task\n"
	rawCS := fake.NewSimpleClientset(
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-dl-master",
				Namespace: "app-ns",
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "app-dl",
					k8s.AppLabelRole:          k8s.AppRoleMaster,
				},
			},
			Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: k8s.AppContainerName}}},
			Status: corev1.PodStatus{Phase: corev1.PodRunning},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "app-dl-worker-0",
				Namespace: "app-ns",
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "app-dl",
					k8s.AppLabelRole:          k8s.AppRoleWorker,
				},
			},
			Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: k8s.AppContainerName}}},
			Status: corev1.PodStatus{Phase: corev1.PodRunning},
		},
	)
	captureCS := &windowAwarePodLogClientset{
		Interface: rawCS,
		logs: map[string]string{
			"app-dl-master":   masterLog,
			"app-dl-worker-0": workerLog,
		},
	}
	k8sMgr := k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return captureCS, nil
		},
	)

	tpl := newAppTemplateCluster(18, k8s.AccessModeExternal, 8080)
	svc := NewService(NewRepository(db))
	svc.SetK8sClientManager(k8sMgr)
	svc.SetApplicationClusterProvider(&multiClusterProvider{clusters: map[uint]*clusterapp.Cluster{18: tpl}})
	svc.RegisterApplicationBackend(NewK8sApplicationBackend(k8sMgr, nil))

	job := &JobInstance{
		TaskID:        12,
		TaskVersion:   1,
		ClusterID:     18,
		RunType:       RunTypeRun,
		PlatformJobID: "9201",
		EngineJobID:   "9201",
		Status:        JobStatusSuccess,
		SubmitSpec: JSONMap{
			"cluster_id":              18,
			submitSpecAppBackendKey:   appBackendNameK8s,
			submitSpecAppIDKey:        "app-dl",
			submitSpecAppNamespaceKey: "app-ns",
		},
		ResultPreview: JSONMap{
			"master_pod_name":                 "app-dl-master",
			resultPreviewFinalLogsSnapshotKey: "archived-line-1\narchived-line-2\n",
		},
		CreatedBy: 1,
	}
	if err := svc.repo.CreateJobInstance(ctx, job); err != nil {
		t.Fatalf("create job: %v", err)
	}

	router := setupDownloadTestRouter(svc, &auth.User{ID: 1, IsAdmin: true})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/sync/jobs/%d/logs/download?role=master", job.ID), nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("master download status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
		t.Fatalf("Content-Type = %q, want text/plain", got)
	}
	wantDisp := fmt.Sprintf(`attachment; filename="stx-job-%d-master.log"`, job.ID)
	if got := rec.Header().Get("Content-Disposition"); got != wantDisp {
		t.Fatalf("Content-Disposition = %q, want %q", got, wantDisp)
	}
	if got := rec.Header().Get("X-STX-Log-Source"); got != "k8s-pod" {
		t.Fatalf("X-STX-Log-Source = %q, want k8s-pod", got)
	}
	body := rec.Body.String()
	if strings.Contains(body, "super-secret-value") || !strings.Contains(body, "completed") {
		t.Fatalf("expected redacted live stream logs, got %q", body)
	}
	last := captureCS.lastCall()
	if last.tailLines != nil || last.limitBytes == nil || *last.limitBytes != k8s.MaxPodLogDownloadBytes {
		t.Fatalf("download must stream without tailLines and cap at 50MB, got %+v", last)
	}

	recWorker := httptest.NewRecorder()
	reqWorker := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/sync/jobs/%d/logs/download?role=worker&pod=app-dl-worker-0", job.ID), nil)
	router.ServeHTTP(recWorker, reqWorker)
	if recWorker.Code != http.StatusOK || recWorker.Body.String() != workerLog {
		t.Fatalf("worker download failed: status=%d body=%q", recWorker.Code, recWorker.Body.String())
	}
	if got := recWorker.Header().Get("Content-Disposition"); got != fmt.Sprintf(`attachment; filename="stx-job-%d-worker.log"`, job.ID) {
		t.Fatalf("worker Content-Disposition = %q", got)
	}

	_ = rawCS.CoreV1().Pods("app-ns").Delete(ctx, "app-dl-master", metav1.DeleteOptions{})
	_ = rawCS.CoreV1().Pods("app-ns").Delete(ctx, "app-dl-worker-0", metav1.DeleteOptions{})

	recSnap := httptest.NewRecorder()
	reqSnap := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/sync/jobs/%d/logs/download?role=master", job.ID), nil)
	router.ServeHTTP(recSnap, reqSnap)
	if recSnap.Code != http.StatusOK {
		t.Fatalf("snapshot fallback status = %d body=%s", recSnap.Code, recSnap.Body.String())
	}
	if got := recSnap.Header().Get("X-STX-Log-Source"); got != appArchivedSnapshotLogSource {
		t.Fatalf("X-STX-Log-Source = %q, want %q", got, appArchivedSnapshotLogSource)
	}
	if recSnap.Body.String() != "archived-line-1\narchived-line-2\n" {
		t.Fatalf("snapshot fallback body = %q", recSnap.Body.String())
	}

	recWorkerGone := httptest.NewRecorder()
	reqWorkerGone := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/sync/jobs/%d/logs/download?role=worker", job.ID), nil)
	router.ServeHTTP(recWorkerGone, reqWorkerGone)
	if recWorkerGone.Code != http.StatusNotFound {
		t.Fatalf("worker download after pod GC must return 404, got %d body=%s", recWorkerGone.Code, recWorkerGone.Body.String())
	}

	jobNoSnap := &JobInstance{
		TaskID:        12,
		TaskVersion:   1,
		ClusterID:     18,
		RunType:       RunTypeRun,
		PlatformJobID: "9202",
		EngineJobID:   "9202",
		Status:        JobStatusFailed,
		SubmitSpec: JSONMap{
			"cluster_id":              18,
			submitSpecAppBackendKey:   appBackendNameK8s,
			submitSpecAppIDKey:        "app-dl",
			submitSpecAppNamespaceKey: "app-ns",
		},
		ResultPreview: JSONMap{},
		CreatedBy:     1,
	}
	if err := svc.repo.CreateJobInstance(ctx, jobNoSnap); err != nil {
		t.Fatalf("create jobNoSnap: %v", err)
	}
	rec404 := httptest.NewRecorder()
	req404 := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/sync/jobs/%d/logs/download", jobNoSnap.ID), nil)
	router.ServeHTTP(rec404, req404)
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when pod gone and no snapshot, got %d body=%s", rec404.Code, rec404.Body.String())
	}
}

func TestDownloadJobLogs_K8sSessionMultiAndSinglePod(t *testing.T) {
	pods := []*corev1.Pod{
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "e2esess-master-0",
				Namespace: "seatunnel-e2e-session",
				Labels:    map[string]string{k8s.LabelClusterCodeKey: "e2esess", k8s.LabelComponentKey: "master"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "e2esess-master"},
				},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.0.1"},
		},
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "e2esess-worker-0",
				Namespace: "seatunnel-e2e-session",
				Labels:    map[string]string{k8s.LabelClusterCodeKey: "e2esess", k8s.LabelComponentKey: "worker"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "e2esess-worker"},
				},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.0.2"},
		},
	}
	objs := make([]runtime.Object, 0, len(pods))
	for _, p := range pods {
		objs = append(objs, p)
	}
	rawCS := fake.NewSimpleClientset(objs...)
	captureCS := &windowAwarePodLogClientset{
		Interface: rawCS,
		logs: map[string]string{
			"e2esess-master-0": "master-full-line-1\nmaster-full-line-2\n",
			"e2esess-worker-0": "worker-full-line-1\n",
		},
	}
	svc, _, job := setupK8sSessionLogsService(t, pods, nil)
	svc.SetK8sClientManager(k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return captureCS, nil
		},
	))

	router := setupDownloadTestRouter(svc, &auth.User{ID: 1, IsAdmin: true})

	recAll := httptest.NewRecorder()
	router.ServeHTTP(recAll, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/sync/jobs/%d/logs/download", job.ID), nil))
	if recAll.Code != http.StatusOK {
		t.Fatalf("session all download status=%d body=%s", recAll.Code, recAll.Body.String())
	}
	bodyAll := recAll.Body.String()
	if !strings.Contains(bodyAll, "=== e2esess-master-0 (master) ===") || !strings.Contains(bodyAll, "master-full-line-2") ||
		!strings.Contains(bodyAll, "=== e2esess-worker-0 (worker) ===") || !strings.Contains(bodyAll, "worker-full-line-1") {
		t.Fatalf("unexpected multi-pod download body: %q", bodyAll)
	}

	recSingle := httptest.NewRecorder()
	router.ServeHTTP(recSingle, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/sync/jobs/%d/logs/download?role=worker&pod=e2esess-worker-0", job.ID), nil))
	if recSingle.Code != http.StatusOK || recSingle.Body.String() != "worker-full-line-1\n" {
		t.Fatalf("session single pod download failed: status=%d body=%q", recSingle.Code, recSingle.Body.String())
	}
	if got := recSingle.Header().Get("Content-Disposition"); got != fmt.Sprintf(`attachment; filename="stx-job-%d-worker.log"`, job.ID) {
		t.Fatalf("unexpected Content-Disposition = %q", got)
	}
}

func TestGetJobLogs_K8sSessionTailLinesTieredHasMore(t *testing.T) {
	pods := []*corev1.Pod{
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "e2esess-master-0",
				Namespace: "seatunnel-e2e-session",
				Labels:    map[string]string{k8s.LabelClusterCodeKey: "e2esess", k8s.LabelComponentKey: "master"},
				OwnerReferences: []metav1.OwnerReference{
					{Kind: "StatefulSet", Name: "e2esess-master"},
				},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.0.0.1"},
		},
	}
	rawCS := fake.NewSimpleClientset(pods[0])
	captureCS := &windowAwarePodLogClientset{
		Interface: rawCS,
		logs: map[string]string{
			"e2esess-master-0": makeNumberedLogLines(1, 2600, "Job 90012 session-entry"),
		},
	}
	svc, _, job := setupK8sSessionLogsService(t, pods, nil)
	svc.SetK8sClientManager(k8s.NewClientManagerWithFactory(
		func(_ context.Context, _ uint) (*k8s.Credentials, error) {
			return &k8s.Credentials{AuthMode: k8s.AuthModeToken, APIURL: "https://127.0.0.1:6443", Token: "tok"}, nil
		},
		func(_ *rest.Config) (kubernetes.Interface, error) {
			return captureCS, nil
		},
	))
	ctx := context.Background()
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}

	r2000, err := svc.GetJobLogsWithAppOptions(ctx, admin, job.ID, "", 65536, "", "", "master", "", 2000)
	if err != nil {
		t.Fatalf("session tail 2000 failed: %v", err)
	}
	if r2000.TailLines != 2000 || !r2000.HasMore || !r2000.Truncated {
		t.Fatalf("expected session tail=2000 has_more=true truncated=true, got %+v", r2000)
	}

	r5000, err := svc.GetJobLogsWithAppOptions(ctx, admin, job.ID, "", 65536, "", "", "master", "", 5000)
	if err != nil {
		t.Fatalf("session tail 5000 failed: %v", err)
	}
	if r5000.TailLines != 5000 || r5000.HasMore || r5000.Truncated {
		t.Fatalf("expected session tail=5000 has_more=false truncated=false for 2600 lines, got %+v", r5000)
	}
	if countLogLines(r5000.Logs) != 2600 {
		t.Fatalf("expected all 2600 session lines returned, got %d", countLogLines(r5000.Logs))
	}
}

type chunkedBareMetalAgentSender struct {
	chunks map[string]string
}

func (s *chunkedBareMetalAgentSender) SendCommand(_ context.Context, _ string, commandType string, params map[string]string) (bool, string, error) {
	if commandType != "sync_job_logs" && commandType != "sync_local_logs" {
		return false, "unsupported", nil
	}
	rawOffset := params["offset"]
	payload, ok := s.chunks[rawOffset]
	if !ok {
		body, _ := json.Marshal(map[string]any{"logs": "", "next_offset": rawOffset, "file_size": 0})
		return true, string(body), nil
	}
	return true, payload, nil
}

func TestDownloadJobLogs_BareMetalClusterChunkedStream(t *testing.T) {
	ctx := context.Background()
	db := newAppTestDB(t)
	svc := NewService(NewRepository(db))

	chunk1, _ := json.Marshal(map[string]any{
		"logs":        "line-1\nline-2 token=secret-abc",
		"path":        "/opt/seatunnel/logs/job-101.log",
		"next_offset": "30",
		"file_size":   50,
	})
	chunk2, _ := json.Marshal(map[string]any{
		"logs":        "line-3\nline-4",
		"path":        "/opt/seatunnel/logs/job-101.log",
		"next_offset": "50",
		"file_size":   50,
	})
	svc.SetAgentCommandSender(&chunkedBareMetalAgentSender{
		chunks: map[string]string{
			"0":  string(chunk1),
			"30": string(chunk2),
		},
	})

	job := &JobInstance{
		TaskID:        1,
		TaskVersion:   1,
		ClusterID:     5,
		RunType:       RunTypeRun,
		PlatformJobID: "101",
		EngineJobID:   "101",
		Status:        JobStatusSuccess,
		SubmitSpec: JSONMap{
			"execution_mode":  "cluster",
			"cluster_id":      5,
			"target_agent_id": "agent-1",
			"install_dir":     "/opt/seatunnel",
		},
		ResultPreview: JSONMap{},
		CreatedBy:     1,
	}
	if err := svc.repo.CreateJobInstance(ctx, job); err != nil {
		t.Fatalf("create job: %v", err)
	}

	router := setupDownloadTestRouter(svc, &auth.User{ID: 1, IsAdmin: true})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/sync/jobs/%d/logs/download", job.ID), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("bare metal download status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Disposition"); got != fmt.Sprintf(`attachment; filename="stx-job-%d-cluster.log"`, job.ID) {
		t.Fatalf("Content-Disposition = %q", got)
	}
	if got := rec.Header().Get("X-STX-Log-Source"); got != "agent-file" {
		t.Fatalf("X-STX-Log-Source = %q, want agent-file", got)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "line-1") || !strings.Contains(body, "line-4") || strings.Contains(body, "secret-abc") {
		t.Fatalf("unexpected bare metal downloaded logs: %q", body)
	}
}

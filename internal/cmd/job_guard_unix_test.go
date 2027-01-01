//go:build unix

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

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestJobGuardProcAttrCanStart(t *testing.T) {
	truePath, err := exec.LookPath("true")
	if err != nil {
		t.Skipf("true command not found on PATH: %v", err)
	}
	command := exec.Command(truePath)
	command.SysProcAttr = jobGuardSysProcAttr()
	if err := command.Run(); err != nil {
		t.Fatalf("setsid guard process should start: %v", err)
	}
}

func TestMain(m *testing.M) {
	if path := os.Getenv("STX_TEST_GUARD_PID_FILE"); path != "" && len(os.Args) == 2 && os.Args[1] == jobGuardCommandName {
		if err := os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
			panic(err)
		}
	}
	if len(os.Args) > 1 && (os.Args[1] == jobGuardCommandName || os.Args[1] == "sync") {
		os.Exit(ExecuteCommand(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

func TestJobGuardSurvivesSubmitterKill(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		beforeResponse, explicit bool
		ref                      string
	}{
		{"before_response", true, false, "scheduler:run:42"},
		{"while_waiting", false, false, "scheduler:run:42"},
		{"no_external_ref", true, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started := make(chan string, 1)
			canceled := make(chan jobGuardTarget, 2)
			var guardID atomic.Value
			var polls, attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v1/capabilities":
					writeSyncCapabilities(t, w, "sync.task.submit", "R2")
				case "/api/v1/sync/tasks/42/submit":
					var body jobGuardTarget
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					guardID.Store(body.GuardID)
					if tc.beforeResponse {
						started <- guardID.Load().(string)
						<-r.Context().Done()
						return
					}
					fmt.Fprint(w, `{"data":{"id":99,"task_id":42,"mode":"batch","status":"running","attach_generation":2}}`)
				case "/api/v1/sync/jobs/99/wait", "/api/v1/sync/jobs/99":
					if polls.Add(1) == 1 {
						fmt.Fprint(w, `{"data":{"id":99,"task_id":42,"mode":"batch","status":"running","attach_generation":3}}`)
						return
					}
					started <- guardID.Load().(string)
					<-r.Context().Done()
				case "/api/v1/sync/jobs/cancel-by-ref":
					if r.Header.Get("X-STX-Confirm") != "true" || r.Header.Get("Idempotency-Key") == "" {
						t.Error("missing confirmation or idempotency key")
					}
					var body jobGuardTarget
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					if tc.ref == "" && attempts.Add(1) == 1 {
						w.WriteHeader(http.StatusNotFound)
						fmt.Fprint(w, `{"error_msg":"job not found"}`)
					} else {
						fmt.Fprint(w, `{"data":{"id":99}}`)
					}
					canceled <- body
				default:
					t.Errorf("unexpected %s", r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			args := []string{"sync", "task", "submit", "42", "--wait", "--confirm", "--log-mode", "summary"}
			if tc.ref != "" {
				args = append(args, "--external-ref", tc.ref)
			}
			if tc.explicit {
				args = append(args, "--close-job=true")
			}
			child := exec.Command(os.Args[0], args...)
			child.Env = append(os.Environ(), "HOME="+t.TempDir(), "XDG_CONFIG_HOME="+t.TempDir(), "STX_DISABLE_JOB_GUARD=0", "STX_SERVER="+server.URL, "STX_TOKEN=stx_test_token")
			child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			var stderr bytes.Buffer
			child.Stderr = &stderr
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if child.ProcessState == nil {
					_ = child.Process.Kill()
					_ = child.Wait()
				}
			}()
			var id string
			select {
			case id = <-started:
			case <-time.After(15 * time.Second):
				_ = child.Process.Kill()
				_ = child.Wait()
				t.Fatalf("submitter not ready: %s", stderr.String())
			}
			if id == "" {
				t.Fatal("missing guard id at submit")
			}
			if err := syscall.Kill(-child.Process.Pid, syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
			if err := child.Wait(); err == nil {
				t.Fatal("submitter survived SIGKILL")
			}
			want := jobGuardTarget{TaskID: 42, GuardID: id, BatchOnly: !tc.explicit}
			if !tc.beforeResponse {
				want.AttachGeneration = 2
				want.ExternalRef = tc.ref
			}
			count := 1
			if tc.ref == "" {
				count = 2
			}
			for range count {
				select {
				case got := <-canceled:
					if got != want {
						t.Fatalf("cancel target %+v, want %+v", got, want)
					}
				case <-time.After(6 * time.Second):
					t.Fatal("no matching guard cancel")
				}
			}
		})
	}
}

func TestJobGuardMixedConcurrentExits(t *testing.T) {
	type run struct {
		status               string
		exit                 int
		flag                 string
		pidFile              string
		pid                  int
		child                *exec.Cmd
		stdout, stderr       bytes.Buffer
		guardID              atomic.Value
		polls, logs, cancels atomic.Int32
	}
	var runs []*run
	for range 3 {
		runs = append(runs, &run{status: "success"}, &run{status: "failed", exit: 10}, &run{status: "canceled", exit: 10}, &run{status: "kill", exit: -1})
	}
	runs = append(runs, &run{status: "stale", exit: 8, flag: "--observation-timeout=1m"}, &run{status: "unreachable", exit: 7, flag: "--unreachable-timeout=100ms"}, &run{status: "expired", exit: 3}, &run{status: "recovered"})
	ready := make(chan int, len(runs))
	release := make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/capabilities", func(w http.ResponseWriter, r *http.Request) { writeSyncCapabilities(t, w, "sync.task.submit", "R2") })
	mux.HandleFunc("POST /api/v1/sync/jobs/cancel-by-ref", func(w http.ResponseWriter, r *http.Request) {
		var target jobGuardTarget
		if err := json.NewDecoder(r.Body).Decode(&target); err != nil || target.TaskID < 1 || target.TaskID > uint(len(runs)) {
			t.Errorf("bad cancel target %+v: %v", target, err)
			w.WriteHeader(400)
			return
		}
		item := runs[target.TaskID-1]
		item.cancels.Add(1)
		if target.GuardID != item.guardID.Load() || target.AttachGeneration != 1 || !target.BatchOnly {
			t.Errorf("mismatched cancel %+v", target)
		}
		fmt.Fprint(w, `{"data":{}}`)
	})
	for i, item := range runs {
		id := i + 1
		mux.HandleFunc(fmt.Sprintf("POST /api/v1/sync/tasks/%d/submit", id), func(w http.ResponseWriter, r *http.Request) {
			var target jobGuardTarget
			if err := json.NewDecoder(r.Body).Decode(&target); err != nil || target.GuardID == "" {
				t.Errorf("missing guard on %d: %v", id, err)
			}
			item.guardID.Store(target.GuardID)
			fmt.Fprintf(w, `{"data":{"id":%d,"task_id":%d,"mode":"batch","status":"running","attach_generation":1}}`, id, id)
		})
		mux.HandleFunc(fmt.Sprintf("GET /api/v1/sync/jobs/%d/wait", id), func(w http.ResponseWriter, r *http.Request) {
			n := item.polls.Add(1)
			if n == 1 {
				ready <- i
			}
			select {
			case <-r.Context().Done():
				return
			case <-release:
			}
			status := item.status
			switch status {
			case "kill":
				<-r.Context().Done()
				return
			case "expired":
				http.Error(w, "expired", 401)
				return
			case "unreachable":
				http.Error(w, "unavailable", 503)
				return
			case "stale", "recovered":
				if n <= 4 {
					fmt.Fprintf(w, `{"data":{"id":%d,"status":"running","sync_state":"stale","sync_lag_ms":3600000}}`, id)
					return
				}
				if n == 5 {
					http.Error(w, "busy", 500)
					return
				}
				if n == 6 {
					fmt.Fprintf(w, `{"data":{"id":%d,"status":"running","sync_state":"ok"}}`, id)
					return
				}
				status = "success"
			}
			fmt.Fprintf(w, `{"data":{"id":%d,"status":%q,"result_preview":{"metrics":{"SourceReceivedCount":71,"SinkWriteCount":70}}}}`, id, status)
		})
		mux.HandleFunc(fmt.Sprintf("GET /api/v1/sync/jobs/%d/logs", id), func(w http.ResponseWriter, r *http.Request) {
			item.logs.Add(1)
			fmt.Fprint(w, `{"data":{"logs":"test-failure-tail"}}`)
		})
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		w.WriteHeader(400)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer func() {
		resume()
		cancel()
		for _, item := range runs {
			if item.child != nil && item.child.Process != nil && item.child.ProcessState == nil {
				_ = item.child.Wait()
			}
		}
	}()
	for i, item := range runs {
		dir := t.TempDir()
		item.pidFile = filepath.Join(dir, "guard.pid")
		args := []string{"sync", "task", "submit", strconv.Itoa(i + 1), "--wait", "--confirm", "--log-mode", "on-failure", "--external-ref", fmt.Sprintf("scheduler:run:%d", i+1)}
		if item.flag != "" {
			args = append(args, item.flag)
		}
		child := exec.CommandContext(ctx, os.Args[0], args...)
		item.child = child
		child.Env = append(os.Environ(), "HOME="+dir, "XDG_CONFIG_HOME="+dir, "STX_DISABLE_JOB_GUARD=0", "STX_SERVER="+server.URL, "STX_TOKEN=stx_test_token", "STX_TEST_GUARD_PID_FILE="+item.pidFile)
		child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		child.Stdout, child.Stderr = &item.stdout, &item.stderr
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
	}
	for range runs {
		select {
		case i := <-ready:
			item := runs[i]
			raw, err := os.ReadFile(item.pidFile)
			if err != nil {
				t.Fatal(err)
			}
			item.pid, err = strconv.Atoi(string(raw))
			if err != nil || item.pid <= 1 || syscall.Kill(item.pid, 0) != nil {
				t.Fatalf("missing live guard for job %d: %s", i+1, raw)
			}
		case <-ctx.Done():
			t.Fatal("not all 16 CLIs reached wait")
		}
	}
	for _, item := range runs {
		if item.status == "kill" {
			if err := syscall.Kill(-item.child.Process.Pid, syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
		}
	}
	resume()
	for i, item := range runs {
		_ = item.child.Wait()
		stderr := item.stderr.String()
		if got := item.child.ProcessState.ExitCode(); got != item.exit || ctx.Err() != nil {
			t.Errorf("job %d %s exit=%d want=%d stderr=%s", i+1, item.status, got, item.exit, stderr)
		}
		wantLogs := int32(0)
		if item.status == "failed" {
			wantLogs = 1
		}
		if item.logs.Load() != wantLogs || strings.Contains(stderr, "test-failure-tail") != (wantLogs == 1) {
			t.Errorf("job %d %s logs=%d stderr=%s", i+1, item.status, item.logs.Load(), stderr)
		}
		if item.status == "recovered" && (strings.Count(stderr, "warn: engine observation stale") != 1 || !strings.Contains(stderr, "reconnecting") || item.polls.Load() != 7) {
			t.Errorf("stale recovery: %s", stderr)
		}
		if item.exit == 0 || item.exit == 10 {
			status := item.status
			if status == "recovered" {
				status = "success"
			}
			if !strings.Contains(stderr, "STX metrics final") || !strings.Contains(stderr, "read_count:") || !strings.Contains(item.stdout.String(), "status="+status) {
				t.Errorf("job %d %s missing final state: %s %s", i+1, status, item.stdout.String(), stderr)
			}
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for _, item := range runs {
		for syscall.Kill(item.pid, 0) == nil && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		if err := syscall.Kill(item.pid, 0); err != syscall.ESRCH {
			t.Errorf("guard %d still present for %s: %v", item.pid, item.status, err)
		}
		want := int32(0)
		if item.status == "kill" {
			want = 1
		}
		if got := item.cancels.Load(); got != want {
			t.Errorf("%s got %d cancels, want %d", item.status, got, want)
		}
	}
}

func startTrackedGuardCLI(t *testing.T, ctx context.Context, serverURL, disableGuard string, args ...string) (*exec.Cmd, string, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "guard.pid")
	child := exec.CommandContext(ctx, os.Args[0], args...)
	child.Env = append(
		os.Environ(),
		"HOME="+dir,
		"XDG_CONFIG_HOME="+dir,
		"STX_DISABLE_JOB_GUARD="+disableGuard,
		"STX_SERVER="+serverURL,
		"STX_TOKEN=stx_test_token",
		"STX_TEST_GUARD_PID_FILE="+pidFile,
	)
	child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stdout, stderr bytes.Buffer
	child.Stdout = &stdout
	child.Stderr = &stderr
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if child.Process != nil && child.ProcessState == nil {
			_ = syscall.Kill(-child.Process.Pid, syscall.SIGKILL)
			_ = child.Wait()
		}
	})
	return child, pidFile, &stdout, &stderr
}

func readLiveGuardPID(t *testing.T, pidFile string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, err := os.ReadFile(pidFile)
		if err == nil && len(strings.TrimSpace(string(raw))) > 0 {
			pid, parseErr := strconv.Atoi(strings.TrimSpace(string(raw)))
			if parseErr != nil || pid <= 1 {
				t.Fatalf("invalid guard pid %q: %v", raw, parseErr)
			}
			return pid
		}
		if time.Now().After(deadline) {
			t.Fatalf("guard pid file %s not created", pidFile)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func assertGuardExited(t *testing.T, pid int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for syscall.Kill(pid, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
		t.Fatalf("guard pid %d still alive: %v", pid, err)
	}
}

func TestJobGuardStreamingProtection(t *testing.T) {
	t.Run("default_running_keeps_job", func(t *testing.T) {
		var cancelByRefCalls, directCancelCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v1/capabilities":
				writeSyncCapabilities(t, w, "sync.task.submit", "R2")
			case "/api/v1/sync/tasks/51/submit":
				fmt.Fprint(w, `{"data":{"id":510,"task_id":51,"mode":"streaming","status":"pending","attach_generation":1}}`)
			case "/api/v1/sync/jobs/510/wait", "/api/v1/sync/jobs/510":
				fmt.Fprint(w, `{"data":{"id":510,"task_id":51,"mode":"streaming","status":"running","sync_state":"ok","attach_generation":1}}`)
			case "/api/v1/sync/jobs/cancel-by-ref":
				cancelByRefCalls.Add(1)
				fmt.Fprint(w, `{"data":{}}`)
			case "/api/v1/sync/jobs/510/cancel":
				directCancelCalls.Add(1)
				fmt.Fprint(w, `{"data":{}}`)
			default:
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusBadRequest)
			}
		}))
		defer server.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		child, pidFile, stdout, stderr := startTrackedGuardCLI(
			t, ctx, server.URL, "0",
			"sync", "task", "submit", "51", "--wait", "--confirm", "--log-mode", "summary", "--external-ref", "ds:stream:51",
		)
		if err := child.Wait(); err != nil {
			t.Fatalf("streaming submit failed: %v stderr=%s stdout=%s", err, stderr.String(), stdout.String())
		}
		if child.ProcessState.ExitCode() != 0 {
			t.Fatalf("exit=%d want=0 stderr=%s", child.ProcessState.ExitCode(), stderr.String())
		}
		guardPID := readLiveGuardPID(t, pidFile)
		assertGuardExited(t, guardPID, 5*time.Second)
		if cancelByRefCalls.Load() != 0 || directCancelCalls.Load() != 0 {
			t.Fatalf("streaming running exit must not cancel: cancelByRef=%d directCancel=%d", cancelByRefCalls.Load(), directCancelCalls.Load())
		}
	})

	t.Run("before_response_kill_batch_only_no_cancel", func(t *testing.T) {
		submitted := make(chan string, 1)
		gotCancel := make(chan jobGuardTarget, 2)
		var engineStops atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v1/capabilities":
				writeSyncCapabilities(t, w, "sync.task.submit", "R2")
			case "/api/v1/sync/tasks/52/submit":
				var body jobGuardTarget
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				submitted <- body.GuardID
				<-r.Context().Done()
			case "/api/v1/sync/jobs/cancel-by-ref":
				var body jobGuardTarget
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if !body.BatchOnly {
					engineStops.Add(1)
				}
				gotCancel <- body
				fmt.Fprint(w, `{"data":null}`)
			default:
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusBadRequest)
			}
		}))
		defer server.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		child, pidFile, _, stderr := startTrackedGuardCLI(
			t, ctx, server.URL, "0",
			"sync", "task", "submit", "52", "--wait", "--confirm", "--log-mode", "summary", "--external-ref", "ds:stream:52",
		)
		var guardID string
		select {
		case guardID = <-submitted:
		case <-ctx.Done():
			t.Fatalf("submit did not arrive: %s", stderr.String())
		}
		guardPID := readLiveGuardPID(t, pidFile)
		if err := syscall.Kill(-child.Process.Pid, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		_ = child.Wait()
		select {
		case target := <-gotCancel:
			if target.GuardID != guardID || target.TaskID != 52 || !target.BatchOnly {
				t.Fatalf("expected BatchOnly=true for streaming default submit, got %+v", target)
			}
		case <-time.After(6 * time.Second):
			t.Fatal("guard did not send cancel-by-ref")
		}
		assertGuardExited(t, guardPID, 5*time.Second)
		if engineStops.Load() != 0 {
			t.Fatalf("streaming job must not be stopped when BatchOnly=true, stops=%d", engineStops.Load())
		}
	})

	t.Run("explicit_close_job_true_kill_cancels", func(t *testing.T) {
		inWait := make(chan string, 1)
		gotCancel := make(chan jobGuardTarget, 2)
		var guardID atomic.Value
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v1/capabilities":
				writeSyncCapabilities(t, w, "sync.task.submit", "R2")
			case "/api/v1/sync/tasks/53/submit":
				var body jobGuardTarget
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				guardID.Store(body.GuardID)
				fmt.Fprint(w, `{"data":{"id":530,"task_id":53,"mode":"streaming","status":"pending","attach_generation":1}}`)
			case "/api/v1/sync/jobs/530/wait", "/api/v1/sync/jobs/530":
				inWait <- guardID.Load().(string)
				<-r.Context().Done()
			case "/api/v1/sync/jobs/cancel-by-ref":
				var body jobGuardTarget
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				gotCancel <- body
				fmt.Fprint(w, `{"data":{"id":530,"status":"canceled"}}`)
			default:
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusBadRequest)
			}
		}))
		defer server.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		child, pidFile, _, stderr := startTrackedGuardCLI(
			t, ctx, server.URL, "0",
			"sync", "task", "submit", "53", "--wait", "--close-job=true", "--confirm", "--log-mode", "summary", "--external-ref", "ds:stream:53",
		)
		var id string
		select {
		case id = <-inWait:
		case <-ctx.Done():
			t.Fatalf("did not reach wait: %s", stderr.String())
		}
		guardPID := readLiveGuardPID(t, pidFile)
		if err := syscall.Kill(-child.Process.Pid, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		_ = child.Wait()
		select {
		case target := <-gotCancel:
			want := jobGuardTarget{TaskID: 53, GuardID: id, ExternalRef: "ds:stream:53", AttachGeneration: 1, BatchOnly: false}
			if target != want {
				t.Fatalf("cancel target %+v, want %+v", target, want)
			}
		case <-time.After(6 * time.Second):
			t.Fatal("guard did not cancel streaming job under --close-job=true")
		}
		assertGuardExited(t, guardPID, 5*time.Second)
	})
}

func TestJobGuardExternalRefTakeoverStaleCancelRejected(t *testing.T) {
	var mu sync.Mutex
	currentGen := 0
	currentGuard := ""
	staleRejected := make(chan jobGuardTarget, 2)
	cli1Waiting := make(chan struct{}, 1)
	cli2Waiting := make(chan struct{}, 1)
	finishJob := make(chan struct{})
	var liveCancels atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, w, "sync.task.submit", "R2")
		case "/api/v1/sync/tasks/61/submit":
			var body jobGuardTarget
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			mu.Lock()
			currentGen++
			gen := currentGen
			currentGuard = body.GuardID
			mu.Unlock()
			fmt.Fprintf(w, `{"data":{"id":610,"task_id":61,"mode":"batch","status":"running","external_ref":"ds:takeover:61","attach_generation":%d}}`, gen)
		case "/api/v1/sync/jobs/610/wait", "/api/v1/sync/jobs/610":
			mu.Lock()
			gen := currentGen
			mu.Unlock()
			if gen == 1 {
				select {
				case cli1Waiting <- struct{}{}:
				default:
				}
				<-r.Context().Done()
				return
			}
			select {
			case cli2Waiting <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
				return
			case <-finishJob:
				fmt.Fprint(w, `{"data":{"id":610,"task_id":61,"mode":"batch","status":"success","external_ref":"ds:takeover:61","attach_generation":2}}`)
			}
		case "/api/v1/sync/jobs/cancel-by-ref":
			var body jobGuardTarget
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			mu.Lock()
			isStale := body.AttachGeneration != currentGen || body.GuardID != currentGuard
			mu.Unlock()
			if isStale {
				w.WriteHeader(http.StatusConflict)
				fmt.Fprint(w, `{"error_msg":"attach generation mismatch"}`)
				staleRejected <- body
				return
			}
			liveCancels.Add(1)
			fmt.Fprint(w, `{"data":{"id":610,"status":"canceled"}}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	args := []string{"sync", "task", "submit", "61", "--wait", "--confirm", "--log-mode", "summary", "--external-ref", "ds:takeover:61"}
	cli1, pidFile1, _, stderr1 := startTrackedGuardCLI(t, ctx, server.URL, "0", args...)
	select {
	case <-cli1Waiting:
	case <-ctx.Done():
		t.Fatalf("cli1 did not reach wait: %s", stderr1.String())
	}
	guard1PID := readLiveGuardPID(t, pidFile1)

	cli2, pidFile2, _, stderr2 := startTrackedGuardCLI(t, ctx, server.URL, "0", args...)
	select {
	case <-cli2Waiting:
	case <-ctx.Done():
		t.Fatalf("cli2 did not reach wait: %s", stderr2.String())
	}
	guard2PID := readLiveGuardPID(t, pidFile2)

	if err := syscall.Kill(-cli1.Process.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = cli1.Wait()

	select {
	case rejected := <-staleRejected:
		if rejected.AttachGeneration != 1 || rejected.ExternalRef != "ds:takeover:61" {
			t.Fatalf("unexpected stale cancel payload: %+v", rejected)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("stale guard cancel was not received")
	}
	assertGuardExited(t, guard1PID, 5*time.Second)
	if liveCancels.Load() != 0 {
		t.Fatalf("stale guard must not cancel new generation job, liveCancels=%d", liveCancels.Load())
	}

	close(finishJob)
	if err := cli2.Wait(); err != nil {
		t.Fatalf("cli2 failed: %v stderr=%s", err, stderr2.String())
	}
	if cli2.ProcessState.ExitCode() != 0 {
		t.Fatalf("cli2 exit=%d want=0 stderr=%s", cli2.ProcessState.ExitCode(), stderr2.String())
	}
	assertGuardExited(t, guard2PID, 5*time.Second)
	if liveCancels.Load() != 0 {
		t.Fatalf("expected 0 live cancels, got %d", liveCancels.Load())
	}
}

func TestJobGuardCancelRetriesOn503AndDisconnect(t *testing.T) {
	inWait := make(chan struct{}, 1)
	doneCancel := make(chan int32, 1)
	var cancelAttempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/capabilities":
			w.Header().Set("Content-Type", "application/json")
			writeSyncCapabilities(t, w, "sync.task.submit", "R2")
		case "/api/v1/sync/tasks/71/submit":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":{"id":710,"task_id":71,"mode":"batch","status":"running","external_ref":"ds:retry:71","attach_generation":1}}`)
		case "/api/v1/sync/jobs/710/wait", "/api/v1/sync/jobs/710":
			select {
			case inWait <- struct{}{}:
			default:
			}
			<-r.Context().Done()
		case "/api/v1/sync/jobs/cancel-by-ref":
			n := cancelAttempts.Add(1)
			switch n {
			case 1:
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				fmt.Fprint(w, `{"error_msg":"temporary unavailable"}`)
			case 2:
				if hj, ok := w.(http.Hijacker); ok {
					conn, _, err := hj.Hijack()
					if err == nil {
						_ = conn.Close()
						return
					}
				}
				w.WriteHeader(http.StatusBadGateway)
			default:
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"data":{"id":710,"status":"canceled"}}`)
				select {
				case doneCancel <- n:
				default:
				}
			}
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	child, pidFile, _, stderr := startTrackedGuardCLI(
		t, ctx, server.URL, "0",
		"sync", "task", "submit", "71", "--wait", "--confirm", "--log-mode", "summary", "--external-ref", "ds:retry:71",
	)
	select {
	case <-inWait:
	case <-ctx.Done():
		t.Fatalf("did not reach wait: %s", stderr.String())
	}
	guardPID := readLiveGuardPID(t, pidFile)
	if err := syscall.Kill(-child.Process.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()

	select {
	case attempts := <-doneCancel:
		if attempts != 3 {
			t.Fatalf("expected cancel to succeed on attempt 3, got %d", attempts)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("guard cancel did not recover after 503 and disconnect; attempts=%d", cancelAttempts.Load())
	}
	assertGuardExited(t, guardPID, 5*time.Second)
}

func TestJobGuardControlsAndSignals(t *testing.T) {
	t.Run("batch_close_job_false_no_cancel", func(t *testing.T) {
		inWait := make(chan struct{}, 1)
		var cancelCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v1/capabilities":
				writeSyncCapabilities(t, w, "sync.task.submit", "R2")
			case "/api/v1/sync/tasks/81/submit":
				fmt.Fprint(w, `{"data":{"id":810,"task_id":81,"mode":"batch","status":"running","external_ref":"ds:ctrl:81","attach_generation":1}}`)
			case "/api/v1/sync/jobs/810/wait", "/api/v1/sync/jobs/810":
				select {
				case inWait <- struct{}{}:
				default:
				}
				<-r.Context().Done()
			case "/api/v1/sync/jobs/cancel-by-ref", "/api/v1/sync/jobs/810/cancel":
				cancelCalls.Add(1)
				fmt.Fprint(w, `{"data":{}}`)
			default:
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusBadRequest)
			}
		}))
		defer server.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		child, pidFile, _, stderr := startTrackedGuardCLI(
			t, ctx, server.URL, "0",
			"sync", "task", "submit", "81", "--wait", "--close-job=false", "--confirm", "--log-mode", "summary", "--external-ref", "ds:ctrl:81",
		)
		select {
		case <-inWait:
		case <-ctx.Done():
			t.Fatalf("did not reach wait: %s", stderr.String())
		}
		if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
			t.Fatalf("guard must not start when --close-job=false, stat err=%v", err)
		}
		if err := syscall.Kill(-child.Process.Pid, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		_ = child.Wait()
		time.Sleep(300 * time.Millisecond)
		if cancelCalls.Load() != 0 {
			t.Fatalf("--close-job=false must not cancel on SIGKILL, calls=%d", cancelCalls.Load())
		}
	})

	t.Run("batch_timeout_cancels_and_exits_8", func(t *testing.T) {
		var cancelByRefCalls, directCancelCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v1/capabilities":
				writeSyncCapabilities(t, w, "sync.task.submit", "R2")
			case "/api/v1/sync/tasks/82/submit":
				fmt.Fprint(w, `{"data":{"id":820,"task_id":82,"mode":"batch","status":"running","external_ref":"ds:ctrl:82","attach_generation":1}}`)
			case "/api/v1/sync/jobs/820/wait", "/api/v1/sync/jobs/820":
				<-r.Context().Done()
			case "/api/v1/sync/jobs/cancel-by-ref":
				cancelByRefCalls.Add(1)
				fmt.Fprint(w, `{"data":{"id":820,"status":"canceled"}}`)
			case "/api/v1/sync/jobs/820/cancel":
				directCancelCalls.Add(1)
				fmt.Fprint(w, `{"data":{"id":820,"status":"canceled"}}`)
			default:
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusBadRequest)
			}
		}))
		defer server.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		child, pidFile, _, stderr := startTrackedGuardCLI(
			t, ctx, server.URL, "0",
			"sync", "task", "submit", "82", "--wait", "--timeout", "250ms", "--confirm", "--log-mode", "summary", "--external-ref", "ds:ctrl:82",
		)
		_ = child.Wait()
		if got := child.ProcessState.ExitCode(); got != 8 {
			t.Fatalf("timeout exit=%d want=8 stderr=%s", got, stderr.String())
		}
		guardPID := readLiveGuardPID(t, pidFile)
		assertGuardExited(t, guardPID, 5*time.Second)
		if total := cancelByRefCalls.Load() + directCancelCalls.Load(); total != 1 {
			t.Fatalf("expected exactly 1 cancel on timeout, got cancelByRef=%d direct=%d", cancelByRefCalls.Load(), directCancelCalls.Load())
		}
	})

	t.Run("disable_guard_env_no_guard", func(t *testing.T) {
		var cancelCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v1/capabilities":
				writeSyncCapabilities(t, w, "sync.task.submit", "R2")
			case "/api/v1/sync/tasks/83/submit":
				var body jobGuardTarget
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if body.GuardID != "" {
					t.Errorf("expected empty guard_id when STX_DISABLE_JOB_GUARD=1, got %q", body.GuardID)
				}
				fmt.Fprint(w, `{"data":{"id":830,"task_id":83,"mode":"batch","status":"running","attach_generation":1}}`)
			case "/api/v1/sync/jobs/830/wait", "/api/v1/sync/jobs/830":
				fmt.Fprint(w, `{"data":{"id":830,"task_id":83,"mode":"batch","status":"success"}}`)
			case "/api/v1/sync/jobs/cancel-by-ref", "/api/v1/sync/jobs/830/cancel":
				cancelCalls.Add(1)
				fmt.Fprint(w, `{"data":{}}`)
			default:
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusBadRequest)
			}
		}))
		defer server.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		child, pidFile, _, stderr := startTrackedGuardCLI(
			t, ctx, server.URL, "1",
			"sync", "task", "submit", "83", "--wait", "--confirm", "--log-mode", "summary",
		)
		if err := child.Wait(); err != nil {
			t.Fatalf("submit failed: %v stderr=%s", err, stderr.String())
		}
		if child.ProcessState.ExitCode() != 0 {
			t.Fatalf("exit=%d want=0 stderr=%s", child.ProcessState.ExitCode(), stderr.String())
		}
		if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
			t.Fatalf("guard must not start when STX_DISABLE_JOB_GUARD=1, stat err=%v", err)
		}
		if cancelCalls.Load() != 0 {
			t.Fatalf("expected 0 cancels, got %d", cancelCalls.Load())
		}
	})

	t.Run("sigterm_graceful_single_cancel", func(t *testing.T) {
		inWait := make(chan struct{}, 1)
		var cancelByRefCalls, directCancelCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v1/capabilities":
				writeSyncCapabilities(t, w, "sync.task.submit", "R2")
			case "/api/v1/sync/tasks/84/submit":
				fmt.Fprint(w, `{"data":{"id":840,"task_id":84,"mode":"batch","status":"running","external_ref":"ds:ctrl:84","attach_generation":1}}`)
			case "/api/v1/sync/jobs/840/wait", "/api/v1/sync/jobs/840":
				select {
				case inWait <- struct{}{}:
				default:
				}
				<-r.Context().Done()
			case "/api/v1/sync/jobs/cancel-by-ref":
				cancelByRefCalls.Add(1)
				fmt.Fprint(w, `{"data":{"id":840,"status":"canceled"}}`)
			case "/api/v1/sync/jobs/840/cancel":
				directCancelCalls.Add(1)
				fmt.Fprint(w, `{"data":{"id":840,"status":"canceled"}}`)
			default:
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusBadRequest)
			}
		}))
		defer server.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		child, pidFile, _, stderr := startTrackedGuardCLI(
			t, ctx, server.URL, "0",
			"sync", "task", "submit", "84", "--wait", "--confirm", "--log-mode", "summary", "--external-ref", "ds:ctrl:84",
		)
		select {
		case <-inWait:
		case <-ctx.Done():
			t.Fatalf("did not reach wait: %s", stderr.String())
		}
		guardPID := readLiveGuardPID(t, pidFile)
		if err := child.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		_ = child.Wait()
		if got := child.ProcessState.ExitCode(); got != 10 {
			t.Fatalf("SIGTERM exit=%d want=10 stderr=%s", got, stderr.String())
		}
		assertGuardExited(t, guardPID, 5*time.Second)
		time.Sleep(200 * time.Millisecond)
		if total := cancelByRefCalls.Load() + directCancelCalls.Load(); total != 1 {
			t.Fatalf("SIGTERM must cancel exactly once without guard duplicate, cancelByRef=%d direct=%d", cancelByRefCalls.Load(), directCancelCalls.Load())
		}
	})

	t.Run("forbidden_403_fast_fail_exit_4", func(t *testing.T) {
		var waitCalls, cancelCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v1/capabilities":
				writeSyncCapabilities(t, w, "sync.task.submit", "R2")
			case "/api/v1/sync/tasks/85/submit":
				fmt.Fprint(w, `{"data":{"id":850,"task_id":85,"mode":"batch","status":"running","external_ref":"ds:ctrl:85","attach_generation":1}}`)
			case "/api/v1/sync/jobs/850/wait", "/api/v1/sync/jobs/850":
				waitCalls.Add(1)
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"error_msg":"permission denied"}`)
			case "/api/v1/sync/jobs/cancel-by-ref", "/api/v1/sync/jobs/850/cancel":
				cancelCalls.Add(1)
				fmt.Fprint(w, `{"data":{}}`)
			default:
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusBadRequest)
			}
		}))
		defer server.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		child, pidFile, _, stderr := startTrackedGuardCLI(
			t, ctx, server.URL, "0",
			"sync", "task", "submit", "85", "--wait", "--confirm", "--log-mode", "summary", "--external-ref", "ds:ctrl:85",
		)
		_ = child.Wait()
		if got := child.ProcessState.ExitCode(); got != 4 {
			t.Fatalf("403 exit=%d want=4 stderr=%s", got, stderr.String())
		}
		guardPID := readLiveGuardPID(t, pidFile)
		assertGuardExited(t, guardPID, 5*time.Second)
		if waitCalls.Load() != 1 || cancelCalls.Load() != 0 {
			t.Fatalf("403 must fail fast without retry or cancel: waitCalls=%d cancelCalls=%d", waitCalls.Load(), cancelCalls.Load())
		}
	})
}

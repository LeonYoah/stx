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
	// 不写死 /bin/true：新版 macOS 的 /bin 已不带该二进制，路径因平台而异。
	// Do not hardcode /bin/true: recent macOS releases no longer ship it in /bin,
	// and the location differs across platforms.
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

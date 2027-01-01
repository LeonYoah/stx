#!/usr/bin/env python3
# Licensed to the Apache Software Foundation (ASF) under one or more
# contributor license agreements.  See the NOTICE file distributed with
# this work for additional information regarding copyright ownership.
# The ASF licenses this file to You under the Apache License, Version 2.0
# (the "License"); you may not use this file except in compliance with
# the License.  You may obtain a copy of the License at
#
#    http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

from __future__ import annotations

import argparse
import http.client
import http.cookiejar
import json
import os
import re
import signal
import sqlite3
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

SUBMIT_RE = re.compile(r"^/api/v1/sync/tasks/(\d+)/submit$")
CANCEL_BY_REF_PATH = "/api/v1/sync/jobs/cancel-by-ref"


def now_iso() -> str:
    return datetime.now(timezone.utc).isoformat(timespec="milliseconds").replace("+00:00", "Z")


def http_json(
    opener: urllib.request.OpenerDirector,
    method: str,
    url: str,
    *,
    json_body: dict | None = None,
    form_body: dict[str, str] | None = None,
    headers: dict[str, str] | None = None,
    timeout: float = 30.0,
) -> tuple[int, dict]:
    req_headers = dict(headers or {})
    data: bytes | None = None
    if json_body is not None:
        data = json.dumps(json_body).encode("utf-8")
        req_headers.setdefault("Content-Type", "application/json")
    elif form_body is not None:
        data = urllib.parse.urlencode(form_body).encode("utf-8")
        req_headers.setdefault("Content-Type", "application/x-www-form-urlencoded")
    req = urllib.request.Request(url, data=data, headers=req_headers, method=method)
    try:
        with opener.open(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
            try:
                parsed = json.loads(raw) if raw else {}
            except json.JSONDecodeError:
                parsed = {"raw": raw}
            return resp.status, parsed if isinstance(parsed, dict) else {"data": parsed}
    except urllib.error.HTTPError as exc:
        raw = exc.read().decode("utf-8", errors="replace")
        try:
            parsed = json.loads(raw) if raw else {}
        except json.JSONDecodeError:
            parsed = {"raw": raw}
        return exc.code, parsed if isinstance(parsed, dict) else {"data": parsed}


def batch_ok_hocon(rows: int, delay_ms: int = 100) -> str:
    return f"""env {{
  job.mode = "BATCH"
  parallelism = 1
}}
source {{
  FakeSource {{
    plugin_output = "fake"
    row.num = {rows}
    schema = {{
      fields {{
        id = "int"
        name = "string"
      }}
    }}
  }}
}}
sink {{
  Console {{
    plugin_input = ["fake"]
    log.print.data = false
    log.print.delay.ms = {delay_ms}
  }}
}}
"""


def batch_fail_hocon(rows: int = 60, delay_ms: int = 120, fail_after_row: int = 12) -> str:
    return f"""env {{
  job.mode = "BATCH"
  parallelism = 1
}}
source {{
  FakeSource {{
    plugin_output = "fake"
    row.num = {rows}
    schema = {{
      fields {{
        id = "int"
        name = "string"
      }}
    }}
  }}
}}
transform {{
  Sql {{
    plugin_input = ["fake"]
    plugin_output = "checked"
    query = "SELECT CASE WHEN id >= {fail_after_row} THEN CAST('nightly_intentional_failure' AS INT) ELSE id END AS id, name FROM fake"
  }}
}}
sink {{
  Console {{
    plugin_input = ["checked"]
    log.print.data = false
    log.print.delay.ms = {delay_ms}
  }}
}}
"""


def streaming_hocon() -> str:
    return """env {
  job.mode = "STREAMING"
  parallelism = 1
  checkpoint.interval = 10000
}
source {
  FakeSource {
    plugin_output = "fake"
    row.num = 5
    split.num = 1
    split.read-interval = 1000
    schema = {
      fields {
        id = "int"
        name = "string"
      }
    }
  }
}
sink {
  Console {
    plugin_input = ["fake"]
    log.print.data = false
  }
}
"""


class FaultProxy:
    def __init__(self, listen_host: str, listen_port: int, upstream_port: int, log_path: str):
        self.listen_host = listen_host
        self.listen_port = listen_port
        self.upstream_host = "127.0.0.1"
        self.upstream_port = upstream_port
        self.log_path = log_path
        self.lock = threading.Lock()
        self.events: list[dict] = []
        self.rules: dict = {}
        self.inject_state = {"rule_id": None, "index": 0}
        self._server: ThreadingHTTPServer | None = None
        self._thread: threading.Thread | None = None

    def set_rules(self, rules: dict) -> None:
        with self.lock:
            self.rules = dict(rules)
            self.inject_state = {"rule_id": None, "index": 0}

    def clear_rules(self) -> None:
        self.set_rules({})

    def event_offset(self) -> int:
        with self.lock:
            return len(self.events)

    def events_since(self, offset: int) -> list[dict]:
        with self.lock:
            return list(self.events[offset:])

    def record(self, event: str, **fields) -> None:
        entry = {"t": now_iso(), "event": event, **fields}
        line = json.dumps(entry, ensure_ascii=False)
        with self.lock:
            self.events.append(entry)
            with open(self.log_path, "a", encoding="utf-8") as fh:
                fh.write(line + "\n")

    def next_injected_status(self, method: str, path: str) -> dict | None:
        with self.lock:
            inj = self.rules.get("inject_errors")
            if not isinstance(inj, dict) or not inj.get("active"):
                return None
            if method != inj.get("method", "GET"):
                return None
            pat = inj.get("path_regex") or ""
            if pat and not re.search(pat, urllib.parse.urlsplit(path).path):
                return None
            statuses = inj.get("statuses") or []
            rule_id = inj.get("rule_id")
            if self.inject_state["rule_id"] != rule_id:
                self.inject_state["rule_id"] = rule_id
                self.inject_state["index"] = 0
            idx = self.inject_state["index"]
            if idx >= len(statuses):
                return None
            self.inject_state["index"] = idx + 1
            return {
                "rule_id": rule_id,
                "seq": idx + 1,
                "total": len(statuses),
                "status": int(statuses[idx]),
                "delay_ms": int(inj.get("delay_ms") or 0),
            }

    def submit_delay_seconds(self, method: str, path: str) -> float:
        if method != "POST":
            return 0.0
        match = SUBMIT_RE.match(urllib.parse.urlsplit(path).path)
        if not match:
            return 0.0
        with self.lock:
            ds = self.rules.get("delay_submit") or {}
            delay_task = int(ds.get("task_id") or 0)
            delay_seconds = float(ds.get("delay_seconds") or 0.0)
        if delay_task > 0 and int(match.group(1)) == delay_task and delay_seconds > 0:
            return delay_seconds
        return 0.0

    def start(self) -> None:
        proxy = self

        class Handler(BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def log_message(self, fmt: str, *args) -> None:
                return

            def _safe_req_fields(self, method: str, path: str, body: bytes | None) -> dict:
                if method != "POST" or not body:
                    return {}
                try:
                    payload = json.loads(body.decode("utf-8"))
                except Exception:
                    return {}
                if not isinstance(payload, dict):
                    return {}
                parsed_path = urllib.parse.urlsplit(path).path
                out: dict = {}
                m = SUBMIT_RE.match(parsed_path)
                if m:
                    out["task_id"] = int(m.group(1))
                    for key in ("guard_id", "external_ref", "close_job"):
                        if key in payload:
                            out["req_" + key] = payload.get(key)
                elif parsed_path == CANCEL_BY_REF_PATH:
                    for key in ("guard_id", "task_id", "batch_only", "external_ref", "attach_generation"):
                        if key in payload:
                            out["req_" + key] = payload.get(key)
                return out

            def _handle(self) -> None:
                started = time.monotonic()
                method = self.command
                length = int(self.headers.get("Content-Length") or 0)
                body = self.rfile.read(length) if length > 0 else None
                req_fields = self._safe_req_fields(method, self.path, body)
                proxy.record("request_received", method=method, path=self.path, **req_fields)

                inj = proxy.next_injected_status(method, self.path)
                if inj is not None:
                    if inj["delay_ms"] > 0:
                        time.sleep(inj["delay_ms"] / 1000.0)
                    payload = json.dumps(
                        {"error_msg": f"injected HTTP {inj['status']} ({inj['rule_id']} #{inj['seq']}/{inj['total']})", "data": None}
                    ).encode("utf-8")
                    proxy.record("injected_error", method=method, path=self.path, **inj)
                    try:
                        self.send_response(inj["status"], "Injected Fault")
                        self.send_header("Content-Type", "application/json")
                        self.send_header("Content-Length", str(len(payload)))
                        self.send_header("Connection", "close")
                        self.end_headers()
                        self.close_connection = True
                        self.wfile.write(payload)
                        self.wfile.flush()
                    except OSError:
                        pass
                    return

                headers = {}
                for name, value in self.headers.items():
                    if name.lower() in ("host", "connection", "content-length", "transfer-encoding"):
                        continue
                    headers[name] = value
                headers["Host"] = f"{proxy.upstream_host}:{proxy.upstream_port}"
                headers["Connection"] = "close"
                if body is not None:
                    headers["Content-Length"] = str(len(body))

                delay_seconds = proxy.submit_delay_seconds(method, self.path)
                conn = http.client.HTTPConnection(proxy.upstream_host, proxy.upstream_port, timeout=180)
                try:
                    conn.request(method, self.path, body=body, headers=headers)
                    resp = conn.getresponse()
                    status = resp.status
                    reason = resp.reason
                    upstream_headers = resp.getheaders()
                    response_body = resp.read()
                    proxy.record(
                        "upstream_response",
                        method=method,
                        path=self.path,
                        status=status,
                        elapsed_ms=round((time.monotonic() - started) * 1000, 1),
                    )
                except Exception as exc:
                    proxy.record("upstream_error", method=method, path=self.path, error=f"{type(exc).__name__}: {exc}")
                    err_body = json.dumps({"error_msg": f"upstream error: {type(exc).__name__}", "data": None}).encode("utf-8")
                    try:
                        self.send_response(502, "Bad Gateway")
                        self.send_header("Content-Type", "application/json")
                        self.send_header("Content-Length", str(len(err_body)))
                        self.send_header("Connection", "close")
                        self.end_headers()
                        self.close_connection = True
                        self.wfile.write(err_body)
                        self.wfile.flush()
                    except OSError:
                        pass
                    finally:
                        conn.close()
                    return

                if delay_seconds > 0:
                    proxy.record("delay_hold_start", method=method, path=self.path, delay_seconds=delay_seconds)
                    time.sleep(delay_seconds)
                    proxy.record("delay_hold_end", method=method, path=self.path)

                try:
                    self.send_response(status, reason)
                    for name, value in upstream_headers:
                        if name.lower() in ("transfer-encoding", "connection", "content-length"):
                            continue
                        self.send_header(name, value)
                    self.send_header("Content-Length", str(len(response_body)))
                    self.send_header("Connection", "close")
                    self.end_headers()
                    self.close_connection = True
                    if method != "HEAD" and response_body:
                        self.wfile.write(response_body)
                        self.wfile.flush()
                except OSError:
                    pass
                finally:
                    conn.close()

            def do_GET(self) -> None:
                self._handle()

            def do_POST(self) -> None:
                self._handle()

            def do_PUT(self) -> None:
                self._handle()

            def do_DELETE(self) -> None:
                self._handle()

            def do_PATCH(self) -> None:
                self._handle()

            def do_HEAD(self) -> None:
                self._handle()

        self._server = ThreadingHTTPServer((self.listen_host, self.listen_port), Handler)
        self._server.daemon_threads = True
        self._thread = threading.Thread(target=self._server.serve_forever, daemon=True)
        self._thread.start()
        self.record("proxy_start", listen=f"{self.listen_host}:{self.listen_port}", upstream=f"{self.upstream_host}:{self.upstream_port}")

    def stop(self) -> None:
        if self._server is not None:
            self._server.shutdown()
            self._server.server_close()
            self._server = None


class Runner:
    def __init__(self, args: argparse.Namespace):
        self.args = args
        self.stx_base = f"http://127.0.0.1:{args.stx_http_port}"
        self.engine_base = f"http://127.0.0.1:{args.engine_http_port}"
        self.ds_base = args.ds_base_url.rstrip("/")
        self.db_path = os.path.join(args.work_dir, "data", "stx.db")
        self.evidence_dir = os.path.join(args.work_dir, "evidence")
        os.makedirs(self.evidence_dir, exist_ok=True)
        self.proxy = FaultProxy(
            args.proxy_listen_host,
            args.proxy_port,
            args.stx_http_port,
            os.path.join(self.evidence_dir, "proxy-events.jsonl"),
        )
        self.stx_cookies = http.cookiejar.CookieJar()
        self.stx_opener = urllib.request.build_opener(
            urllib.request.ProxyHandler({}),
            urllib.request.HTTPCookieProcessor(self.stx_cookies),
        )
        self.ds_cookies = http.cookiejar.CookieJar()
        self.ds_opener = urllib.request.build_opener(
            urllib.request.ProxyHandler({}),
            urllib.request.HTTPCookieProcessor(self.ds_cookies),
        )
        self.plain_opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        self.stx_token = ""
        self.cluster_id = 0
        self.folder_id = 0
        self.ds_project_code = 0
        self.ds_pid_counter = 0
        self.results: list[dict] = []

    def stx_headers(self) -> dict[str, str]:
        return {
            "Authorization": f"Bearer {self.stx_token}",
            "X-STX-Client": "cli",
            "X-STX-Confirm": "true",
        }

    def stx_req(self, method: str, path: str, body: dict | None = None, *, headers: dict[str, str] | None = None, expect_ok: bool = True) -> tuple[int, dict]:
        merged = self.stx_headers() if self.stx_token else {}
        if headers:
            merged.update(headers)
        status, parsed = http_json(self.stx_opener, method, self.stx_base + path, json_body=body, headers=merged, timeout=30.0)
        if expect_ok and (status >= 400 or parsed.get("error_msg")):
            raise RuntimeError(f"STX {method} {path} failed: HTTP {status}: {parsed}")
        return status, parsed

    def ds_login(self) -> None:
        status, body = http_json(
            self.ds_opener,
            "POST",
            self.ds_base + "/login",
            form_body={"userName": "admin", "userPassword": "dolphinscheduler123"},
        )
        if status >= 400 or body.get("code") != 0:
            raise RuntimeError(f"DS login failed: HTTP {status}: {body}")

    def ds_req(self, method: str, path: str, *, form: dict[str, str] | None = None, params: dict[str, str] | None = None) -> dict:
        url = self.ds_base + path
        if params:
            url += "?" + urllib.parse.urlencode(params)
        status, body = http_json(self.ds_opener, method, url, form_body=form, timeout=30.0)
        if status >= 400 or body.get("code") != 0:
            raise RuntimeError(f"DS {method} {path} failed: HTTP {status}: {body}")
        return body

    def engine_running_jobs(self) -> list[dict]:
        status, body = http_json(self.plain_opener, "GET", self.engine_base + "/running-jobs", timeout=10.0)
        if status != 200:
            raise RuntimeError(f"engine /running-jobs HTTP {status}: {body}")
        data = body.get("data", body)
        return data if isinstance(data, list) else []

    def engine_job_info(self, engine_job_id: str) -> dict:
        status, body = http_json(self.plain_opener, "GET", f"{self.engine_base}/job-info/{engine_job_id}", timeout=10.0)
        if status != 200:
            return {"http_status": status}
        return body

    def stop_engine_job_direct(self, engine_job_id: str) -> None:
        http_json(
            self.plain_opener,
            "POST",
            self.engine_base + "/stop-job",
            json_body={"jobId": str(engine_job_id), "isStopWithSavePoint": False},
            timeout=15.0,
        )

    def stx_jobs_for_task(self, task_id: int) -> list[dict]:
        con = sqlite3.connect(f"file:{self.db_path}?mode=ro", uri=True)
        con.row_factory = sqlite3.Row
        try:
            rows = con.execute(
                "SELECT id, task_id, status, external_ref, guard_id, attach_generation, engine_job_id, error_message, sync_state "
                "FROM sync_job_instances WHERE task_id = ? ORDER BY id DESC",
                (int(task_id),),
            ).fetchall()
            return [dict(r) for r in rows]
        finally:
            con.close()

    def container_guards(self) -> list[dict]:
        cmd = [
            "docker",
            "exec",
            self.args.ds_container,
            "bash",
            "-lc",
            "ps -eo pid,ppid,pgid,sid,comm,args --no-headers | awk '$5 == \"stx\" && $0 ~ /__job-guard/ {print}'",
        ]
        out = subprocess.check_output(cmd, text=True, timeout=15)
        guards = []
        for line in out.splitlines():
            parts = line.split(None, 5)
            if len(parts) < 6:
                continue
            guards.append({
                "pid": int(parts[0]),
                "ppid": int(parts[1]),
                "pgid": int(parts[2]),
                "sid": int(parts[3]),
                "comm": parts[4],
                "args": parts[5],
            })
        return guards

    def wait_guards_zero(self, timeout_s: float = 15.0) -> None:
        deadline = time.time() + timeout_s
        last: list[dict] = []
        while time.time() < deadline:
            last = self.container_guards()
            if not last:
                return
            time.sleep(0.4)
        raise RuntimeError(f"orphan __job-guard processes remained: {last}")

    def wait_engine_running_zero(self, timeout_s: float = 30.0) -> None:
        deadline = time.time() + timeout_s
        last: list[dict] = []
        while time.time() < deadline:
            last = self.engine_running_jobs()
            if not last:
                return
            time.sleep(0.5)
        raise RuntimeError(f"SeaTunnel still has running jobs: {last}")

    def bootstrap_stx_and_agent(self) -> None:
        status, login = http_json(
            self.stx_opener,
            "POST",
            self.stx_base + "/api/v1/auth/login",
            json_body={"username": "admin", "password": "nightly-e2e-admin-password"},
        )
        if status != 200 or login.get("error_msg"):
            raise RuntimeError(f"STX admin login failed: HTTP {status}: {login}")

        _, tok_body = self.stx_req(
            "POST",
            "/api/v1/admin/cli-tokens",
            {"user_id": 1, "name": f"nightly-guard-{int(time.time())}", "expires_in": "never"},
        )
        token = (tok_body.get("data") or {}).get("token", "")
        if not token.startswith("stx_"):
            raise RuntimeError(f"failed to issue CLI token: {tok_body}")
        self.stx_token = token

        _, host_body = self.stx_req(
            "POST",
            "/api/v1/hosts",
            {
                "name": "nightly-local-host",
                "host_type": "bare_metal",
                "environment": "dev",
                "ip_address": "127.0.0.1",
                "ssh_port": 22,
                "description": "nightly guard e2e host",
            },
        )
        host_id = int((host_body.get("data") or {}).get("id") or 0)
        if host_id <= 0:
            raise RuntimeError(f"create host failed: {host_body}")

        agent_out = open(os.path.join(self.args.work_dir, "logs", "stx-agent.out"), "a", encoding="utf-8")
        agent_proc = subprocess.Popen(
            [self.args.agent_bin, "--config", self.args.agent_config],
            cwd=self.args.work_dir,
            stdout=agent_out,
            stderr=subprocess.STDOUT,
            stdin=subprocess.DEVNULL,
            start_new_session=True,
        )
        with open(os.path.join(self.args.work_dir, "run", "stx-agent.pid"), "w", encoding="utf-8") as fh:
            fh.write(str(agent_proc.pid))

        deadline = time.time() + 45.0
        while time.time() < deadline:
            _, hb = self.stx_req("GET", f"/api/v1/hosts/{host_id}")
            if (hb.get("data") or {}).get("agent_status") == "installed":
                break
            time.sleep(1.0)
        else:
            raise RuntimeError("stx-agent did not connect within 45s")

        _, cluster_body = self.stx_req(
            "POST",
            "/api/v1/clusters",
            {
                "name": f"nightly-st-{int(time.time())}",
                "environment": "dev",
                "description": "nightly guard SeaTunnel cluster",
                "deployment_mode": "hybrid",
                "version": self.args.seatunnel_version,
                "install_dir": self.args.seatunnel_home,
                "config": {
                    "hazelcast_port": self.args.engine_hz_port,
                    "http_port": self.args.engine_http_port,
                    "stx_java_proxy": {"auto_start": False},
                },
            },
        )
        self.cluster_id = int((cluster_body.get("data") or {}).get("id") or 0)
        if self.cluster_id <= 0:
            raise RuntimeError(f"create cluster failed: {cluster_body}")

        self.stx_req(
            "POST",
            f"/api/v1/clusters/{self.cluster_id}/nodes",
            {
                "host_id": host_id,
                "role": "master/worker",
                "install_dir": self.args.seatunnel_home,
                "hazelcast_port": self.args.engine_hz_port,
                "api_port": self.args.engine_http_port,
            },
        )

        deadline = time.time() + 45.0
        last_status = None
        while time.time() < deadline:
            _, st_body = self.stx_req("GET", f"/api/v1/clusters/{self.cluster_id}/status", expect_ok=False)
            last_status = st_body
            st_data = st_body.get("data") or {}
            nodes = st_data.get("nodes") or []
            if st_data.get("status") == "running" and any(n.get("status") == "running" for n in nodes):
                break
            time.sleep(1.5)
        else:
            raise RuntimeError(f"SeaTunnel cluster node did not report running; last_status={last_status}")

        _, folder_body = self.stx_req(
            "POST",
            "/api/v1/sync/tasks",
            {
                "node_type": "folder",
                "name": f"nightly-guard-{self.args.ds_version}",
                "description": "scheduler guard nightly folder",
                "definition": {},
            },
        )
        self.folder_id = int((folder_body.get("data") or {}).get("id") or 0)

    def bootstrap_ds(self) -> None:
        self.ds_login()
        tenants = ((self.ds_req("GET", "/tenants", params={"pageNo": "1", "pageSize": "50"}).get("data") or {}).get("totalList")) or []
        tenant_id = None
        for item in tenants:
            if item.get("tenantCode") == self.args.tenant_user:
                tenant_id = item.get("id")
                break
        if tenant_id is None:
            self.ds_req(
                "POST",
                "/tenants",
                form={"tenantCode": self.args.tenant_user, "queueId": "1", "description": "nightly guard tenant"},
            )
            tenants = ((self.ds_req("GET", "/tenants", params={"pageNo": "1", "pageSize": "50"}).get("data") or {}).get("totalList")) or []
            for item in tenants:
                if item.get("tenantCode") == self.args.tenant_user:
                    tenant_id = item.get("id")
                    break
        if tenant_id is None:
            raise RuntimeError("failed to resolve DS tenant id")

        self.ds_req(
            "POST",
            "/users/update",
            form={
                "id": "1",
                "userName": "admin",
                "userPassword": "dolphinscheduler123",
                "tenantId": str(tenant_id),
                "email": "admin@example.com",
                "phone": "13800000000",
                "state": "1",
            },
        )
        self.ds_login()

        proj = self.ds_req(
            "POST",
            "/projects",
            form={"projectName": f"nightly-guard-{self.args.ds_version}-{int(time.time())}", "description": "nightly guard"},
        ).get("data") or {}
        self.ds_project_code = int(proj["code"])

        profile_script = (
            'export PATH="/usr/local/bin:${PATH}"\n'
            f'export STX_SERVER={json.dumps(self.args.worker_stx_server)}\n'
            f'export STX_TOKEN={json.dumps(self.stx_token)}\n'
            "export STX_DISABLE_JOB_GUARD=0\n"
        )
        subprocess.run(
            [
                "docker",
                "exec",
                "-i",
                "-u",
                "root",
                self.args.ds_container,
                "bash",
                "-c",
                (
                    f"tenant={json.dumps(self.args.tenant_user)}; "
                    'cat > "/home/${tenant}/.bash_profile"; '
                    'chown "${tenant}:${tenant}" "/home/${tenant}/.bash_profile"; '
                    'chmod 0600 "/home/${tenant}/.bash_profile"; '
                    'cp "/home/${tenant}/.bash_profile" "/home/${tenant}/.bashrc"; '
                    'chown "${tenant}:${tenant}" "/home/${tenant}/.bashrc"'
                ),
            ],
            input=profile_script,
            text=True,
            check=True,
            timeout=20,
        )

    def create_task(self, name: str, content: str, *, mode: str = "batch") -> dict:
        _, created = self.stx_req(
            "POST",
            "/api/v1/sync/tasks",
            {
                "parent_id": self.folder_id,
                "node_type": "file",
                "name": name,
                "description": f"nightly {name}",
                "cluster_id": self.cluster_id,
                "engine_version": self.args.seatunnel_version,
                "mode": mode,
                "content_format": "hocon",
                "content": content,
                "job_name": name,
                "definition": {
                    "execution_mode": "cluster",
                    "observability": "auto",
                    "preview_mode": "source",
                    "preview_output_format": "hocon",
                    "preview_row_limit": 100,
                    "preview_timeout_minutes": 10,
                    "schedule": {"enabled": False},
                },
            },
        )
        tid = int((created.get("data") or {})["id"])
        self.stx_req("POST", f"/api/v1/sync/tasks/{tid}/publish", {"comment": "nightly"})
        _, scr = self.stx_req("GET", f"/api/v1/sync/tasks/{tid}/dolphin/script?worker_group=default")
        return {"id": tid, "name": name, "script": (scr.get("data") or {}).get("script", "")}

    def create_and_online_ds_workflow(self, name: str, raw_script: str, *, fixed_external_ref_pid: int | None = None) -> dict:
        self.ds_pid_counter += 1
        expected_pid = fixed_external_ref_pid or self.ds_pid_counter
        codes = self.ds_req(
            "GET",
            f"/projects/{self.ds_project_code}/task-definition/gen-task-codes",
            params={"genNum": "1"},
        ).get("data")
        if isinstance(codes, dict):
            codes = codes.get("codes") or codes.get("taskCodeList") or list(codes.values())
        task_code = int(codes[0])
        schedule_token = datetime.now(timezone(timedelta(hours=8))).strftime("%Y%m%d%H%M%S")
        global_params = [
            {"prop": "system.workflow.instance.id", "direct": "IN", "type": "VARCHAR", "value": str(expected_pid)},
            {"prop": "system.task.definition.code", "direct": "IN", "type": "VARCHAR", "value": str(task_code)},
            {"prop": "system.datetime", "direct": "IN", "type": "VARCHAR", "value": schedule_token},
        ]
        shell_task = {
            "code": task_code,
            "name": f"{name}-node",
            "version": 1,
            "description": "nightly guard shell node",
            "taskType": "SHELL",
            "taskParams": {
                "localParams": [],
                "rawScript": raw_script,
                "resourceList": [],
                "dependence": {},
                "conditionResult": {"successNode": [""], "failedNode": [""]},
                "waitStartTimeout": {},
                "switchResult": {},
            },
            "flag": "YES",
            "taskPriority": "MEDIUM",
            "workerGroup": "default",
            "environmentCode": -1,
            "failRetryTimes": 0,
            "failRetryInterval": 1,
            "timeoutFlag": "CLOSE",
            "timeoutNotifyStrategy": "",
            "timeout": 0,
            "delayTime": 0,
            "taskGroupId": 0,
            "taskGroupPriority": 0,
            "cpuQuota": -1,
            "memoryMax": -1,
            "taskExecuteType": "BATCH",
            "isCache": "NO",
        }
        relation = {
            "name": "",
            "preTaskCode": 0,
            "preTaskVersion": 0,
            "postTaskCode": task_code,
            "postTaskVersion": 1,
            "conditionType": "NONE",
            "conditionParams": {},
        }
        created = self.ds_req(
            "POST",
            f"/projects/{self.ds_project_code}/process-definition",
            form={
                "name": f"{name}-wf-{self.ds_pid_counter}",
                "description": "nightly guard workflow",
                "globalParams": json.dumps(global_params, separators=(",", ":")),
                "locations": json.dumps({str(task_code): {"x": 160, "y": 160}}, separators=(",", ":")),
                "taskDefinitionJson": json.dumps([shell_task], ensure_ascii=False, separators=(",", ":")),
                "taskRelationJson": json.dumps([relation], separators=(",", ":")),
                "tenantCode": self.args.tenant_user,
                "executionType": "PARALLEL",
                "timeout": "0",
            },
        ).get("data")
        wf_code = int(created["code"] if isinstance(created, dict) else created)
        self.ds_req(
            "POST",
            f"/projects/{self.ds_project_code}/process-definition/{wf_code}/release",
            form={"releaseState": "ONLINE"},
        )
        return {"workflow_code": wf_code, "task_code": task_code, "name": name}

    def create_and_online_parallel_ds_workflow(self, name: str, scripts: list[tuple[str, str]]) -> dict:
        self.ds_pid_counter += 1
        expected_pid = self.ds_pid_counter
        codes = self.ds_req(
            "GET",
            f"/projects/{self.ds_project_code}/task-definition/gen-task-codes",
            params={"genNum": str(len(scripts))},
        ).get("data")
        if isinstance(codes, dict):
            codes = codes.get("codes") or codes.get("taskCodeList") or list(codes.values())
        task_codes = [int(c) for c in codes[: len(scripts)]]
        schedule_token = datetime.now(timezone(timedelta(hours=8))).strftime("%Y%m%d%H%M%S")
        global_params = [
            {"prop": "system.workflow.instance.id", "direct": "IN", "type": "VARCHAR", "value": str(expected_pid)},
            {"prop": "system.task.definition.code", "direct": "IN", "type": "VARCHAR", "value": str(task_codes[0])},
            {"prop": "system.datetime", "direct": "IN", "type": "VARCHAR", "value": schedule_token},
        ]
        tasks_json = []
        relations_json = []
        locations = {}
        for idx, ((node_name, raw_script), task_code) in enumerate(zip(scripts, task_codes)):
            adjusted = raw_script.replace("${system.task.definition.code}", str(task_code))
            tasks_json.append({
                "code": task_code,
                "name": f"{node_name}-node",
                "version": 1,
                "description": "nightly guard parallel shell node",
                "taskType": "SHELL",
                "taskParams": {
                    "localParams": [],
                    "rawScript": adjusted,
                    "resourceList": [],
                    "dependence": {},
                    "conditionResult": {"successNode": [""], "failedNode": [""]},
                    "waitStartTimeout": {},
                    "switchResult": {},
                },
                "flag": "YES",
                "taskPriority": "MEDIUM",
                "workerGroup": "default",
                "environmentCode": -1,
                "failRetryTimes": 0,
                "failRetryInterval": 1,
                "timeoutFlag": "CLOSE",
                "timeoutNotifyStrategy": "",
                "timeout": 0,
                "delayTime": 0,
                "taskGroupId": 0,
                "taskGroupPriority": 0,
                "cpuQuota": -1,
                "memoryMax": -1,
                "taskExecuteType": "BATCH",
                "isCache": "NO",
            })
            relations_json.append({
                "name": "",
                "preTaskCode": 0,
                "preTaskVersion": 0,
                "postTaskCode": task_code,
                "postTaskVersion": 1,
                "conditionType": "NONE",
                "conditionParams": {},
            })
            locations[str(task_code)] = {"x": 160 + idx * 180, "y": 160}
        created = self.ds_req(
            "POST",
            f"/projects/{self.ds_project_code}/process-definition",
            form={
                "name": f"{name}-wf-{self.ds_pid_counter}",
                "description": "nightly guard parallel workflow",
                "globalParams": json.dumps(global_params, separators=(",", ":")),
                "locations": json.dumps(locations, separators=(",", ":")),
                "taskDefinitionJson": json.dumps(tasks_json, ensure_ascii=False, separators=(",", ":")),
                "taskRelationJson": json.dumps(relations_json, separators=(",", ":")),
                "tenantCode": self.args.tenant_user,
                "executionType": "PARALLEL",
                "timeout": "0",
            },
        ).get("data")
        wf_code = int(created["code"] if isinstance(created, dict) else created)
        self.ds_req(
            "POST",
            f"/projects/{self.ds_project_code}/process-definition/{wf_code}/release",
            form={"releaseState": "ONLINE"},
        )
        return {"workflow_code": wf_code, "task_codes": task_codes, "name": name}

    def start_ds_workflow(self, wf_code: int) -> None:
        self.ds_req(
            "POST",
            f"/projects/{self.ds_project_code}/executors/start-process-instance",
            form={
                "processDefinitionCode": str(wf_code),
                "failureStrategy": "CONTINUE",
                "warningType": "NONE",
                "warningGroupId": "0",
                "execType": "START_PROCESS",
                "startNodeList": "",
                "taskDependType": "TASK_POST",
                "runMode": "RUN_MODE_SERIAL",
                "complementDependentMode": "OFF_MODE",
                "allLevelDependent": "false",
                "dryRun": "0",
                "scheduleTime": datetime.now(timezone(timedelta(hours=8))).strftime("%Y-%m-%d %H:%M:%S"),
                "workerGroup": "default",
                "tenantCode": self.args.tenant_user,
                "environmentCode": "-1",
                "startParams": "",
                "expectedParallelismNumber": "",
            },
        )

    def stop_ds_process_instance(self, process_instance_id: int) -> None:
        self.ds_req(
            "POST",
            f"/projects/{self.ds_project_code}/executors/execute",
            form={"processInstanceId": str(process_instance_id), "executeType": "STOP"},
        )

    def find_ds_instances(self, wf_code: int) -> tuple[list[dict], list[dict]]:
        pis = ((self.ds_req("GET", f"/projects/{self.ds_project_code}/process-instances", params={"pageNo": "1", "pageSize": "100"}).get("data") or {}).get("totalList")) or []
        p_match = [x for x in pis if int(x.get("processDefinitionCode") or 0) == int(wf_code)]
        p_match.sort(key=lambda x: int(x.get("id") or 0), reverse=True)
        tis = ((self.ds_req("GET", f"/projects/{self.ds_project_code}/task-instances", params={"pageNo": "1", "pageSize": "200"}).get("data") or {}).get("totalList")) or []
        p_ids = {int(x["id"]) for x in p_match}
        t_match = [t for t in tis if int(t.get("processInstanceId") or t.get("workflowInstanceId") or 0) in p_ids]
        t_match.sort(key=lambda x: int(x.get("id") or 0), reverse=True)
        return p_match, t_match

    def wait_ds_running_pi(self, wf_code: int, min_pi_id: int = 0, timeout_s: float = 60.0) -> dict:
        deadline = time.time() + timeout_s
        while time.time() < deadline:
            pis, _ = self.find_ds_instances(wf_code)
            if pis and int(pis[0].get("id") or 0) > min_pi_id:
                return pis[0]
            time.sleep(0.4)
        raise RuntimeError(f"workflow {wf_code} did not create process instance")

    def wait_ds_done(self, wf_code: int, *, min_pi_id: int = 0, timeout_s: float = 180.0) -> tuple[dict, dict]:
        deadline = time.time() + timeout_s
        last = None
        while time.time() < deadline:
            pis, tis = self.find_ds_instances(wf_code)
            if pis and int(pis[0].get("id") or 0) > min_pi_id:
                pi = pis[0]
                matched = [t for t in tis if int(t.get("processInstanceId") or t.get("workflowInstanceId") or 0) == int(pi["id"])]
                if matched:
                    ti = matched[0]
                    last = (pi.get("state"), ti.get("state"))
                    if pi.get("state") in ("SUCCESS", "FAILURE", "STOP", "FAULT_TOLERANT_SUCCESS") and ti.get("state") in ("SUCCESS", "FAILURE", "KILL", "STOP"):
                        return pi, ti
            time.sleep(0.5)
        raise RuntimeError(f"workflow {wf_code} timed out waiting terminal; last={last}")

    def fetch_ds_task_log(self, task_instance_id: int) -> str:
        url = self.ds_base + "/log/detail?" + urllib.parse.urlencode(
            {"taskInstanceId": str(task_instance_id), "skipLineNum": "0", "limit": "10000"}
        )
        status, resp = http_json(self.ds_opener, "GET", url, timeout=30.0)
        if status >= 400 or resp.get("code") != 0:
            return ""
        data = resp.get("data")
        if isinstance(data, dict):
            return str(data.get("message") or "")
        if data is None:
            return ""
        return str(data)

    def wait_ds_task_log(
        self,
        task_instance_id: int,
        required_groups: list[list[str]],
        *,
        timeout_s: float = 15.0,
        save_name: str = "",
    ) -> str:
        deadline = time.time() + timeout_s
        last_log = ""
        while True:
            last_log = self.fetch_ds_task_log(task_instance_id)
            if all(any(token in last_log for token in group) for group in required_groups):
                break
            if time.time() >= deadline:
                break
            time.sleep(0.5)
        if save_name:
            log_path = os.path.join(self.evidence_dir, f"ds-log-{save_name}.txt")
            with open(log_path, "w", encoding="utf-8") as fh:
                fh.write(last_log)
        missing = [group for group in required_groups if not any(token in last_log for token in group)]
        if missing:
            tail = "\n".join(last_log.splitlines()[-40:])
            raise RuntimeError(
                f"DS task log {save_name or task_instance_id} missing markers {missing} after {timeout_s}s; "
                f"log_len={len(last_log)} tail:\n{tail}"
            )
        return last_log

    def wait_engine_running_for_task(self, task_id: int, timeout_s: float = 60.0) -> tuple[dict, dict]:
        deadline = time.time() + timeout_s
        while time.time() < deadline:
            jobs = self.stx_jobs_for_task(task_id)
            if jobs and jobs[0].get("engine_job_id") and jobs[0].get("status") in ("running", "submitted", "starting", "pending"):
                info = self.engine_job_info(jobs[0]["engine_job_id"])
                if info.get("jobStatus") == "RUNNING":
                    return jobs[0], info
            time.sleep(0.4)
        raise RuntimeError(f"task {task_id} did not reach engine RUNNING within {timeout_s}s")

    def wait_stx_job_status(self, task_id: int, want: set[str], timeout_s: float = 45.0) -> dict:
        deadline = time.time() + timeout_s
        last = None
        while time.time() < deadline:
            jobs = self.stx_jobs_for_task(task_id)
            if jobs:
                last = jobs[0]
                if jobs[0].get("status") in want:
                    return jobs[0]
            time.sleep(0.5)
        raise RuntimeError(f"task {task_id} did not reach STX status {want}, last={last}")

    def wait_engine_job_status(self, engine_job_id: str, want: set[str], timeout_s: float = 45.0) -> dict:
        deadline = time.time() + timeout_s
        last = None
        while time.time() < deadline:
            last = self.engine_job_info(engine_job_id)
            if last.get("jobStatus") in want:
                return last
            time.sleep(0.5)
        raise RuntimeError(f"engine job {engine_job_id} did not reach {want}, last={last}")

    def restart_stx_server(self, *, downtime_s: float = 10.0, rate_limit: tuple[int, int] | None = None) -> None:
        pid_file = os.path.join(self.args.work_dir, "run", "stx-server.pid")
        old_pid = int(open(pid_file, encoding="utf-8").read().strip())
        try:
            os.kill(old_pid, signal.SIGTERM)
        except ProcessLookupError:
            pass
        for _ in range(30):
            try:
                os.kill(old_pid, 0)
                time.sleep(0.2)
            except ProcessLookupError:
                break
        else:
            try:
                os.kill(old_pid, signal.SIGKILL)
            except ProcessLookupError:
                pass

        if rate_limit is not None:
            rps, burst = rate_limit
            with open(self.args.stx_config, "r", encoding="utf-8") as fh:
                cfg_text = fh.read()
            cfg_text = re.sub(r"submit_rate_limit_per_cluster:\s*\d+", f"submit_rate_limit_per_cluster: {rps}", cfg_text)
            cfg_text = re.sub(r"submit_burst_per_cluster:\s*\d+", f"submit_burst_per_cluster: {burst}", cfg_text)
            with open(self.args.stx_config, "w", encoding="utf-8") as fh:
                fh.write(cfg_text)

        if downtime_s > 0:
            time.sleep(downtime_s)

        env = os.environ.copy()
        env.update({
            "HOME": os.path.join(self.args.work_dir, "home"),
            "XDG_CONFIG_HOME": os.path.join(self.args.work_dir, "xdg", "config"),
            "XDG_CACHE_HOME": os.path.join(self.args.work_dir, "xdg", "cache"),
            "XDG_DATA_HOME": os.path.join(self.args.work_dir, "xdg", "data"),
            "XDG_STATE_HOME": os.path.join(self.args.work_dir, "xdg", "state"),
        })
        out_fh = open(os.path.join(self.args.work_dir, "logs", "stx-server.out"), "a", encoding="utf-8")
        proc = subprocess.Popen(
            [self.args.stx_bin, "server"],
            cwd=self.args.work_dir,
            env=env,
            stdout=out_fh,
            stderr=subprocess.STDOUT,
            stdin=subprocess.DEVNULL,
            start_new_session=True,
        )
        with open(pid_file, "w", encoding="utf-8") as fh:
            fh.write(str(proc.pid))

        deadline = time.time() + 45.0
        while time.time() < deadline:
            try:
                status, _ = http_json(self.plain_opener, "GET", self.stx_base + "/api/v1/health", timeout=2.0)
                if status == 200:
                    return
            except Exception:
                pass
            time.sleep(0.4)
        raise RuntimeError("restarted STX server did not become healthy within 45s")

    def record_result(self, name: str, details: dict) -> None:
        item = {"case": name, "status": "PASS", "at": now_iso(), **details}
        self.results.append(item)
        print(f"[PASS] {name}: {json.dumps(details, ensure_ascii=False)}", flush=True)

    def run_stop_scenarios(self) -> None:
        t_run = self.create_task("stop-run", batch_ok_hocon(20000, 200))
        wf_run = self.create_and_online_ds_workflow("stop-run", t_run["script"])
        self.proxy.clear_rules()
        off = self.proxy.event_offset()
        self.start_ds_workflow(wf_run["workflow_code"])
        pi = self.wait_ds_running_pi(wf_run["workflow_code"])
        job, _ = self.wait_engine_running_for_task(t_run["id"])
        guards_live = self.container_guards()
        if not any(g["ppid"] == 1 for g in guards_live):
            raise RuntimeError(f"stop-run expected detached PPID=1 guard, got {guards_live}")
        self.stop_ds_process_instance(int(pi["id"]))
        pi_end, ti_end = self.wait_ds_done(wf_run["workflow_code"], min_pi_id=int(pi["id"]) - 1)
        self.wait_stx_job_status(t_run["id"], {"canceled"})
        self.wait_engine_job_status(job["engine_job_id"], {"CANCELED"})
        self.wait_guards_zero()
        evts = self.proxy.events_since(off)
        cancels = [e for e in evts if e.get("event") == "request_received" and e.get("path") == CANCEL_BY_REF_PATH]
        if len(cancels) != 1 or cancels[0].get("req_attach_generation") != 1:
            raise RuntimeError(f"stop-run expected 1 cancel-by-ref with gen=1, got {cancels}")
        self.record_result("stop-run", {"ds": f"{pi_end['state']}/{ti_end['state']}", "cancels": len(cancels)})

        t_delay = self.create_task("stop-delay", batch_ok_hocon(20000, 200))
        wf_delay = self.create_and_online_ds_workflow("stop-delay", t_delay["script"])
        off = self.proxy.event_offset()
        self.proxy.set_rules({"delay_submit": {"task_id": t_delay["id"], "delay_seconds": 75}})
        self.start_ds_workflow(wf_delay["workflow_code"])
        pi = self.wait_ds_running_pi(wf_delay["workflow_code"])
        job, _ = self.wait_engine_running_for_task(t_delay["id"])
        guards_live = self.container_guards()
        if not any(g["ppid"] == 1 for g in guards_live):
            raise RuntimeError(f"stop-delay expected detached PPID=1 guard, got {guards_live}")
        self.stop_ds_process_instance(int(pi["id"]))
        pi_end, ti_end = self.wait_ds_done(wf_delay["workflow_code"], min_pi_id=int(pi["id"]) - 1)
        self.wait_stx_job_status(t_delay["id"], {"canceled"})
        self.wait_engine_job_status(job["engine_job_id"], {"CANCELED"})
        self.wait_guards_zero()
        self.proxy.clear_rules()
        evts = self.proxy.events_since(off)
        cancels = [e for e in evts if e.get("event") == "request_received" and e.get("path") == CANCEL_BY_REF_PATH]
        if len(cancels) < 1 or not cancels[0].get("req_guard_id"):
            raise RuntimeError(f"stop-delay expected guard_id cancel-by-ref, got {cancels}")
        self.record_result("stop-delay", {"ds": f"{pi_end['state']}/{ti_end['state']}", "cancels": len(cancels)})

        t_503 = self.create_task("stop-cancel-503", batch_ok_hocon(20000, 200))
        wf_503 = self.create_and_online_ds_workflow("stop-cancel-503", t_503["script"])
        off = self.proxy.event_offset()
        self.proxy.clear_rules()
        self.start_ds_workflow(wf_503["workflow_code"])
        pi = self.wait_ds_running_pi(wf_503["workflow_code"])
        job, _ = self.wait_engine_running_for_task(t_503["id"])
        self.proxy.set_rules({
            "inject_errors": {
                "active": True,
                "rule_id": "cancel-by-ref-503",
                "method": "POST",
                "path_regex": r"^/api/v1/sync/jobs/cancel-by-ref$",
                "statuses": [503, 503],
                "delay_ms": 100,
            }
        })
        self.stop_ds_process_instance(int(pi["id"]))
        pi_end, ti_end = self.wait_ds_done(wf_503["workflow_code"], min_pi_id=int(pi["id"]) - 1)
        self.wait_stx_job_status(t_503["id"], {"canceled"})
        self.wait_engine_job_status(job["engine_job_id"], {"CANCELED"})
        self.wait_guards_zero()
        self.proxy.clear_rules()
        evts = self.proxy.events_since(off)
        injected = [e for e in evts if e.get("event") == "injected_error" and e.get("path") == CANCEL_BY_REF_PATH]
        cancels = [e for e in evts if e.get("event") == "request_received" and e.get("path") == CANCEL_BY_REF_PATH]
        if len(injected) != 2 or len(cancels) < 3:
            raise RuntimeError(f"stop-cancel-503 expected 2 injected 503s and >=3 cancel attempts, got injected={len(injected)} cancels={len(cancels)}")
        self.record_result("stop-cancel-503", {"ds": f"{pi_end['state']}/{ti_end['state']}", "injected_503": len(injected), "attempts": len(cancels)})

    def run_lifecycle_scenarios(self) -> None:
        self.proxy.clear_rules()
        t_ok = self.create_task("lifecycle-ok", batch_ok_hocon(20, 80))
        wf_ok = self.create_and_online_ds_workflow("lifecycle-ok", t_ok["script"])
        off = self.proxy.event_offset()
        self.start_ds_workflow(wf_ok["workflow_code"])
        pi, ti = self.wait_ds_done(wf_ok["workflow_code"])
        self.wait_guards_zero()
        jobs_ok = self.stx_jobs_for_task(t_ok["id"])
        cancels = [e for e in self.proxy.events_since(off) if e.get("event") == "request_received" and e.get("path") == CANCEL_BY_REF_PATH]
        if pi["state"] != "SUCCESS" or jobs_ok[0]["status"] != "success" or cancels:
            raise RuntimeError(f"lifecycle-ok failed: pi={pi['state']} job={jobs_ok[0]} cancels={len(cancels)}")
        self.wait_ds_task_log(int(ti["id"]), [["STX metrics final"]], save_name="lifecycle-ok")
        self.record_result("lifecycle-ok", {"ds": pi["state"], "stx": jobs_ok[0]["status"]})

        t_fail = self.create_task("lifecycle-fail", batch_fail_hocon())
        wf_fail = self.create_and_online_ds_workflow("lifecycle-fail", t_fail["script"])
        off = self.proxy.event_offset()
        self.start_ds_workflow(wf_fail["workflow_code"])
        pi, ti = self.wait_ds_done(wf_fail["workflow_code"])
        self.wait_guards_zero()
        jobs_fail = self.stx_jobs_for_task(t_fail["id"])
        cancels = [e for e in self.proxy.events_since(off) if e.get("event") == "request_received" and e.get("path") == CANCEL_BY_REF_PATH]
        if pi["state"] != "FAILURE" or jobs_fail[0]["status"] != "failed" or cancels:
            raise RuntimeError(f"lifecycle-fail failed: pi={pi['state']} job={jobs_fail[0]} cancels={len(cancels)}")
        self.wait_ds_task_log(
            int(ti["id"]),
            [
                ["STX metrics final"],
                ["nightly_intentional_failure", "TransformException", "NumberFormatException"],
            ],
            save_name="lifecycle-fail",
        )
        self.record_result("lifecycle-fail", {"ds": pi["state"], "stx": jobs_fail[0]["status"]})

        t_cancel = self.create_task("lifecycle-stx-cancel", batch_ok_hocon(20000, 200))
        wf_cancel = self.create_and_online_ds_workflow("lifecycle-stx-cancel", t_cancel["script"])
        off = self.proxy.event_offset()
        self.start_ds_workflow(wf_cancel["workflow_code"])
        job, _ = self.wait_engine_running_for_task(t_cancel["id"])
        self.stx_req("POST", f"/api/v1/sync/jobs/{job['id']}/cancel", {"stop_with_savepoint": False})
        pi, ti = self.wait_ds_done(wf_cancel["workflow_code"])
        self.wait_stx_job_status(t_cancel["id"], {"canceled"})
        self.wait_engine_job_status(job["engine_job_id"], {"CANCELED"})
        self.wait_guards_zero()
        cancels = [e for e in self.proxy.events_since(off) if e.get("event") == "request_received" and e.get("path") == CANCEL_BY_REF_PATH]
        if pi["state"] != "FAILURE" or cancels:
            raise RuntimeError(f"lifecycle-stx-cancel failed: pi={pi['state']} cancels={len(cancels)}")
        self.record_result("lifecycle-stx-cancel", {"ds": pi["state"], "stx": "canceled"})

        t_fstop = self.create_task("lifecycle-stx-force-stop", batch_ok_hocon(20000, 200))
        wf_fstop = self.create_and_online_ds_workflow("lifecycle-stx-force-stop", t_fstop["script"])
        off = self.proxy.event_offset()
        self.start_ds_workflow(wf_fstop["workflow_code"])
        job, _ = self.wait_engine_running_for_task(t_fstop["id"])
        self.stx_req("POST", f"/api/v1/sync/jobs/{job['id']}/force-stop", {})
        pi, ti = self.wait_ds_done(wf_fstop["workflow_code"])
        self.wait_stx_job_status(t_fstop["id"], {"canceled"})
        self.wait_engine_job_status(job["engine_job_id"], {"CANCELED"})
        self.wait_guards_zero()
        cancels = [e for e in self.proxy.events_since(off) if e.get("event") == "request_received" and e.get("path") == CANCEL_BY_REF_PATH]
        if pi["state"] != "FAILURE" or cancels:
            raise RuntimeError(f"lifecycle-stx-force-stop failed: pi={pi['state']} cancels={len(cancels)}")
        self.record_result("lifecycle-stx-force-stop", {"ds": pi["state"], "stx": "canceled"})

    def run_edge_scenarios(self) -> None:
        self.proxy.clear_rules()

        t_stream_ok = self.create_task("edge-stream-ok", streaming_hocon(), mode="streaming")
        wf_stream_ok = self.create_and_online_ds_workflow("edge-stream-ok", t_stream_ok["script"])
        off = self.proxy.event_offset()
        self.start_ds_workflow(wf_stream_ok["workflow_code"])
        pi, _ = self.wait_ds_done(wf_stream_ok["workflow_code"])
        self.wait_guards_zero()
        jobs = self.stx_jobs_for_task(t_stream_ok["id"])
        ej = self.engine_job_info(jobs[0]["engine_job_id"])
        cancels = [e for e in self.proxy.events_since(off) if e.get("event") == "request_received" and e.get("path") == CANCEL_BY_REF_PATH]
        if pi["state"] != "SUCCESS" or ej.get("jobStatus") != "RUNNING" or cancels:
            raise RuntimeError(f"edge-stream-ok failed: pi={pi['state']} engine={ej} cancels={len(cancels)}")
        self.stx_req("POST", f"/api/v1/sync/jobs/{jobs[0]['id']}/cancel", {"stop_with_savepoint": False})
        self.wait_engine_job_status(jobs[0]["engine_job_id"], {"CANCELED"})
        self.record_result("edge-stream-ok", {"ds": pi["state"], "kept_running": True})

        t_stream_delay = self.create_task("edge-stream-delay", streaming_hocon(), mode="streaming")
        script_no_close_flag = re.sub(r"\s+--close-job(?:=\S+)?", "", t_stream_delay["script"])
        wf_stream_delay = self.create_and_online_ds_workflow("edge-stream-delay", script_no_close_flag)
        off = self.proxy.event_offset()
        self.proxy.set_rules({"delay_submit": {"task_id": t_stream_delay["id"], "delay_seconds": 75}})
        self.start_ds_workflow(wf_stream_delay["workflow_code"])
        pi = self.wait_ds_running_pi(wf_stream_delay["workflow_code"])
        job, _ = self.wait_engine_running_for_task(t_stream_delay["id"])
        self.stop_ds_process_instance(int(pi["id"]))
        self.wait_ds_done(wf_stream_delay["workflow_code"], min_pi_id=int(pi["id"]) - 1)
        self.wait_guards_zero()
        self.proxy.clear_rules()
        time.sleep(2.0)
        ej = self.engine_job_info(job["engine_job_id"])
        cancels = [e for e in self.proxy.events_since(off) if e.get("event") == "request_received" and e.get("path") == CANCEL_BY_REF_PATH]
        if ej.get("jobStatus") != "RUNNING" or not cancels or cancels[0].get("req_batch_only") is not True:
            raise RuntimeError(f"edge-stream-delay failed: engine={ej} cancels={cancels}")
        self.stx_req("POST", f"/api/v1/sync/jobs/{job['id']}/cancel", {"stop_with_savepoint": False})
        self.wait_engine_job_status(job["engine_job_id"], {"CANCELED"})
        self.record_result("edge-stream-delay", {"kept_running": True, "batch_only": True})

        t_keep = self.create_task("edge-batch-keep", batch_ok_hocon(20000, 200))
        script_keep = t_keep["script"].replace("--wait", "--wait --close-job=false", 1)
        wf_keep = self.create_and_online_ds_workflow("edge-batch-keep", script_keep)
        off = self.proxy.event_offset()
        self.start_ds_workflow(wf_keep["workflow_code"])
        pi = self.wait_ds_running_pi(wf_keep["workflow_code"])
        job, _ = self.wait_engine_running_for_task(t_keep["id"])
        if self.container_guards():
            raise RuntimeError("edge-batch-keep must not start guard when --close-job=false")
        self.stop_ds_process_instance(int(pi["id"]))
        self.wait_ds_done(wf_keep["workflow_code"], min_pi_id=int(pi["id"]) - 1)
        time.sleep(2.0)
        ej = self.engine_job_info(job["engine_job_id"])
        cancels = [e for e in self.proxy.events_since(off) if e.get("event") == "request_received" and e.get("path") == CANCEL_BY_REF_PATH]
        if ej.get("jobStatus") != "RUNNING" or cancels:
            raise RuntimeError(f"edge-batch-keep failed: engine={ej} cancels={cancels}")
        self.stx_req("POST", f"/api/v1/sync/jobs/{job['id']}/cancel", {"stop_with_savepoint": False})
        self.wait_engine_job_status(job["engine_job_id"], {"CANCELED"})
        self.record_result("edge-batch-keep", {"kept_running": True, "cancels": 0})

        t_take = self.create_task("edge-takeover", batch_ok_hocon(160, 200))
        shared_ref = f"ds:takeover:{int(time.time())}"
        take_script = (
            f'stx sync task submit {t_take["id"]} --wait --log-mode on-failure --confirm '
            f'--external-ref "{shared_ref}"\n'
        )
        wf_a = self.create_and_online_ds_workflow("edge-takeover-a", take_script)
        wf_b = self.create_and_online_ds_workflow("edge-takeover-b", take_script)
        off = self.proxy.event_offset()
        self.start_ds_workflow(wf_a["workflow_code"])
        pi_a = self.wait_ds_running_pi(wf_a["workflow_code"])
        job_a, _ = self.wait_engine_running_for_task(t_take["id"])
        if job_a["attach_generation"] != 1:
            raise RuntimeError(f"expected gen=1 before takeover, got {job_a}")

        self.start_ds_workflow(wf_b["workflow_code"])
        deadline = time.time() + 45.0
        while time.time() < deadline:
            cur = self.stx_jobs_for_task(t_take["id"])
            if cur and cur[0]["attach_generation"] == 2:
                break
            time.sleep(0.4)
        else:
            raise RuntimeError("workflow B did not take over to attach_generation=2")

        status_409, body_409 = self.stx_req(
            "POST",
            CANCEL_BY_REF_PATH,
            {"external_ref": shared_ref, "attach_generation": 1},
            expect_ok=False,
        )
        if status_409 != 409:
            raise RuntimeError(f"expected HTTP 409 for stale attach_generation=1, got {status_409}: {body_409}")

        self.stop_ds_process_instance(int(pi_a["id"]))
        self.wait_ds_done(wf_a["workflow_code"], min_pi_id=int(pi_a["id"]) - 1)
        pi_b_end, _ = self.wait_ds_done(wf_b["workflow_code"], timeout_s=180.0)
        self.wait_guards_zero()
        final_job = self.stx_jobs_for_task(t_take["id"])[0]
        if pi_b_end["state"] != "SUCCESS" or final_job["status"] != "success":
            raise RuntimeError(f"edge-takeover B failed: pi_b={pi_b_end['state']} job={final_job}")
        stale_resps = [e for e in self.proxy.events_since(off) if e.get("event") == "upstream_response" and e.get("path") == CANCEL_BY_REF_PATH]
        if not any(int(e.get("status") or 0) in (404, 409) for e in stale_resps):
            raise RuntimeError(f"expected stale guard cancel rejection (404/409), got {stale_resps}")
        self.record_result("edge-takeover", {"stale_ref_http": status_409, "wf_b": pi_b_end["state"], "stx": final_job["status"]})

    def run_fault_scenarios(self) -> None:
        self.proxy.clear_rules()

        t_mix_ok = self.create_task("mix-ok", batch_ok_hocon(140, 150))
        t_mix_fail = self.create_task("mix-fail", batch_fail_hocon(rows=200, delay_ms=150, fail_after_row=35))
        t_mix_cancel = self.create_task("mix-stx-cancel", batch_ok_hocon(20000, 200))
        t_mix_stop = self.create_task("mix-ds-stop", batch_ok_hocon(20000, 200))
        wf_mix_ok = self.create_and_online_ds_workflow("mix-ok", t_mix_ok["script"])
        wf_mix_fail = self.create_and_online_ds_workflow("mix-fail", t_mix_fail["script"])
        wf_mix_cancel = self.create_and_online_ds_workflow("mix-stx-cancel", t_mix_cancel["script"])
        wf_mix_stop = self.create_and_online_ds_workflow("mix-ds-stop", t_mix_stop["script"])

        off = self.proxy.event_offset()
        for wf in (wf_mix_ok, wf_mix_fail, wf_mix_cancel, wf_mix_stop):
            self.start_ds_workflow(wf["workflow_code"])

        job_cancel, _ = self.wait_engine_running_for_task(t_mix_cancel["id"])
        job_stop, _ = self.wait_engine_running_for_task(t_mix_stop["id"])
        pi_stop = self.wait_ds_running_pi(wf_mix_stop["workflow_code"])
        self.stx_req("POST", f"/api/v1/sync/jobs/{job_cancel['id']}/cancel", {"stop_with_savepoint": False})
        self.stop_ds_process_instance(int(pi_stop["id"]))

        pi_ok, _ = self.wait_ds_done(wf_mix_ok["workflow_code"])
        pi_fail, _ = self.wait_ds_done(wf_mix_fail["workflow_code"])
        pi_cancel, _ = self.wait_ds_done(wf_mix_cancel["workflow_code"])
        pi_stop_end, _ = self.wait_ds_done(wf_mix_stop["workflow_code"])
        self.wait_engine_job_status(job_cancel["engine_job_id"], {"CANCELED"})
        self.wait_engine_job_status(job_stop["engine_job_id"], {"CANCELED"})
        self.wait_guards_zero()
        evts = self.proxy.events_since(off)
        cancels = [e for e in evts if e.get("event") == "request_received" and e.get("path") == CANCEL_BY_REF_PATH]
        if (
            pi_ok["state"] != "SUCCESS"
            or pi_fail["state"] != "FAILURE"
            or pi_cancel["state"] != "FAILURE"
            or pi_stop_end["state"] != "STOP"
            or len(cancels) != 1
            or cancels[0].get("req_task_id") != t_mix_stop["id"]
        ):
            raise RuntimeError(
                f"mix4 mismatch: ok={pi_ok['state']} fail={pi_fail['state']} cancel={pi_cancel['state']} stop={pi_stop_end['state']} cancels={cancels}"
            )
        self.record_result("fault-mix4", {"states": [pi_ok["state"], pi_fail["state"], pi_cancel["state"], pi_stop_end["state"]], "cancels": len(cancels)})

        t_fault = self.create_task("fault-restart", batch_ok_hocon(240, 180))
        wf_fault = self.create_and_online_ds_workflow("fault-restart", t_fault["script"])
        off = self.proxy.event_offset()
        self.start_ds_workflow(wf_fault["workflow_code"])
        job, _ = self.wait_engine_running_for_task(t_fault["id"])
        self.proxy.set_rules({
            "inject_errors": {
                "active": True,
                "rule_id": "wait-500-408-503",
                "method": "GET",
                "path_regex": rf"^/api/v1/sync/jobs/{job['id']}(?:/wait)?$",
                "statuses": [500, 408, 503],
                "delay_ms": 150,
            }
        })
        deadline = time.time() + 45.0
        while time.time() < deadline:
            inj_evts = [e for e in self.proxy.events_since(off) if e.get("event") == "injected_error"]
            if len(inj_evts) >= 3:
                break
            time.sleep(0.4)
        self.proxy.clear_rules()
        inj_cnt = len([e for e in self.proxy.events_since(off) if e.get("event") == "injected_error"])
        if inj_cnt < 3:
            raise RuntimeError(f"fault-restart expected 3 injected errors, got {inj_cnt}")
        self.restart_stx_server(downtime_s=10.0)
        pi_fault, _ = self.wait_ds_done(wf_fault["workflow_code"], timeout_s=180.0)
        self.wait_guards_zero()
        job_fault = self.stx_jobs_for_task(t_fault["id"])[0]
        if pi_fault["state"] != "SUCCESS" or job_fault["status"] != "success":
            raise RuntimeError(f"fault-restart failed: ds={pi_fault['state']} stx={job_fault}")
        self.record_result("fault-restart", {"injected": inj_cnt, "ds": pi_fault["state"], "stx": job_fault["status"]})

        self.restart_stx_server(downtime_s=0.0, rate_limit=(1, 1))
        try:
            rl_tasks = [self.create_task(f"rl-429-{i}", batch_ok_hocon(15, 50)) for i in range(5)]
            rl_wf = self.create_and_online_parallel_ds_workflow(
                "rl-429-burst",
                [(f"rl-429-{i}", t["script"]) for i, t in enumerate(rl_tasks)],
            )
            off = self.proxy.event_offset()
            self.start_ds_workflow(rl_wf["workflow_code"])
            deadline = time.time() + 180.0
            while time.time() < deadline:
                pis, tis = self.find_ds_instances(rl_wf["workflow_code"])
                if pis:
                    pi_rl = pis[0]
                    matched = [t for t in tis if int(t.get("processInstanceId") or t.get("workflowInstanceId") or 0) == int(pi_rl["id"])]
                    if pi_rl.get("state") in ("SUCCESS", "FAILURE", "STOP") and len(matched) == len(rl_tasks):
                        if pi_rl.get("state") != "SUCCESS" or any(t.get("state") != "SUCCESS" for t in matched):
                            raise RuntimeError(f"rate-limit-429 burst failed: pi={pi_rl['state']} tis={[t.get('state') for t in matched]}")
                        break
                time.sleep(0.5)
            else:
                raise RuntimeError("rate-limit-429 parallel workflow timed out")
            self.wait_guards_zero()
            evts = self.proxy.events_since(off)
            rl_429 = [e for e in evts if e.get("event") == "upstream_response" and int(e.get("status") or 0) == 429]
            if not rl_429:
                raise RuntimeError("rate-limit-429 expected at least one real HTTP 429 from STX server")
            self.record_result("fault-rate-limit-429", {"tasks": len(rl_tasks), "http_429_hits": len(rl_429)})
        finally:
            self.restart_stx_server(downtime_s=0.0, rate_limit=(30, 60))

    def run(self) -> None:
        self.proxy.start()
        try:
            self.bootstrap_stx_and_agent()
            self.bootstrap_ds()
            groups = ["stop", "lifecycle", "edge", "fault"] if self.args.scenarios == "all" else [self.args.scenarios]
            for group in groups:
                if group == "stop":
                    self.run_stop_scenarios()
                elif group == "lifecycle":
                    self.run_lifecycle_scenarios()
                elif group == "edge":
                    self.run_edge_scenarios()
                elif group == "fault":
                    self.run_fault_scenarios()
            self.wait_guards_zero()
            self.wait_engine_running_zero()
            summary = {
                "ds_version": self.args.ds_version,
                "scenarios": self.args.scenarios,
                "passed": len(self.results),
                "results": self.results,
                "final_guard_count": len(self.container_guards()),
                "final_engine_running_jobs": len(self.engine_running_jobs()),
            }
            summary_path = os.path.join(self.evidence_dir, "summary.json")
            with open(summary_path, "w", encoding="utf-8") as fh:
                json.dump(summary, fh, ensure_ascii=False, indent=2)
            print(f"[SUMMARY] {json.dumps(summary, ensure_ascii=False)}", flush=True)
        finally:
            self.proxy.stop()


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--work-dir", required=True)
    parser.add_argument("--stx-bin", required=True)
    parser.add_argument("--agent-bin", required=True)
    parser.add_argument("--agent-config", required=True)
    parser.add_argument("--stx-config", required=True)
    parser.add_argument("--stx-http-port", type=int, required=True)
    parser.add_argument("--proxy-listen-host", required=True)
    parser.add_argument("--proxy-port", type=int, required=True)
    parser.add_argument("--worker-stx-server", required=True)
    parser.add_argument("--engine-http-port", type=int, required=True)
    parser.add_argument("--engine-hz-port", type=int, required=True)
    parser.add_argument("--seatunnel-home", required=True)
    parser.add_argument("--seatunnel-version", required=True)
    parser.add_argument("--ds-version", required=True)
    parser.add_argument("--ds-base-url", required=True)
    parser.add_argument("--ds-container", required=True)
    parser.add_argument("--tenant-user", required=True)
    parser.add_argument("--scenarios", required=True)
    args = parser.parse_args()
    Runner(args).run()


if __name__ == "__main__":
    main()

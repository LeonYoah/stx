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
import os
import select
import signal
import socket
import sys
import threading
import time
from pathlib import Path


class BridgeError(RuntimeError):
    pass


def parse_port(value: str) -> int:
    try:
        port = int(value, 10)
    except ValueError as exc:
        raise argparse.ArgumentTypeError(f"invalid port: {value}") from exc
    if not 1 <= port <= 65535:
        raise argparse.ArgumentTypeError(f"port out of range: {value}")
    return port


def wait_for_tcp(port: int, timeout: float = 1.0, host: str = "127.0.0.1") -> None:
    deadline = time.monotonic() + timeout
    last_error: OSError | None = None
    while time.monotonic() < deadline:
        remaining = max(0.05, deadline - time.monotonic())
        try:
            with socket.create_connection((host, port), timeout=min(0.2, remaining)):
                return
        except OSError as exc:
            last_error = exc
            time.sleep(0.02)
    detail = f": {last_error}" if last_error else ""
    raise BridgeError(f"TCP probe failed for {host}:{port}{detail}")


def publish_ready(path: str | None) -> None:
    if not path:
        return
    ready = Path(path)
    ready.parent.mkdir(parents=True, exist_ok=True)
    temporary = ready.with_name(f".{ready.name}.{os.getpid()}.tmp")
    temporary.write_text("ready\n", encoding="ascii")
    os.replace(temporary, ready)


def relay(left: socket.socket, right: socket.socket) -> None:
    sockets = [left, right]
    try:
        while True:
            readable, _, _ = select.select(sockets, [], [], 1.0)
            if not readable:
                continue
            for source in readable:
                target = right if source is left else left
                data = source.recv(65536)
                if not data:
                    return
                target.sendall(data)
    except OSError:
        return
    finally:
        for connection in sockets:
            try:
                connection.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass
            connection.close()


def proxy_stream(client: socket.socket, target: tuple[str, int] | str) -> None:
    try:
        if isinstance(target, tuple):
            upstream = socket.create_connection(target, timeout=5)
        else:
            upstream = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
            upstream.settimeout(5)
            upstream.connect(target)
            upstream.settimeout(None)
        client.settimeout(None)
        relay(client, upstream)
    except OSError:
        client.close()


def serve_tcp(port: int, socket_path: str, ready_file: str | None) -> None:
    listener = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    listener.bind(("127.0.0.1", port))
    listener.listen(128)
    listener.settimeout(0.5)
    publish_ready(ready_file)
    stop = threading.Event()

    def stop_handler(_signum: int, _frame: object) -> None:
        stop.set()
        try:
            listener.close()
        except OSError:
            pass

    signal.signal(signal.SIGTERM, stop_handler)
    signal.signal(signal.SIGINT, stop_handler)
    while not stop.is_set():
        try:
            client, _ = listener.accept()
        except socket.timeout:
            continue
        except OSError:
            break
        thread = threading.Thread(target=proxy_stream, args=(client, socket_path), daemon=True)
        thread.start()
    listener.close()


def serve_unix(socket_path: str, target_port: int, ready_file: str | None, probe: bool = True) -> None:
    path = Path(socket_path)
    path.parent.mkdir(parents=True, exist_ok=True)
    try:
        path.unlink()
    except FileNotFoundError:
        pass
    listener = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    listener.bind(str(path))
    os.chmod(path, 0o600)
    listener.listen(128)
    listener.settimeout(0.5)
    if probe:
        wait_for_tcp(target_port)
    publish_ready(ready_file)
    stop = threading.Event()

    def stop_handler(_signum: int, _frame: object) -> None:
        stop.set()
        try:
            listener.close()
        except OSError:
            pass

    signal.signal(signal.SIGTERM, stop_handler)
    signal.signal(signal.SIGINT, stop_handler)
    while not stop.is_set():
        try:
            client, _ = listener.accept()
        except socket.timeout:
            continue
        except OSError:
            break
        thread = threading.Thread(
            target=proxy_stream,
            args=(client, ("127.0.0.1", target_port)),
            daemon=True,
        )
        thread.start()
    listener.close()
    try:
        path.unlink()
    except FileNotFoundError:
        pass


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser()
    subparsers = parser.add_subparsers(dest="mode", required=True)

    host = subparsers.add_parser("host-forward")
    host.add_argument("--socket", required=True)
    host.add_argument("--port", required=True, type=parse_port)
    host.add_argument("--ready-file")

    netns = subparsers.add_parser("netns-listen")
    netns.add_argument("--socket", required=True)
    netns.add_argument("--port", required=True, type=parse_port)
    netns.add_argument("--ready-file")

    reverse = subparsers.add_parser("netns-forward")
    reverse.add_argument("--socket", required=True)
    reverse.add_argument("--port", required=True, type=parse_port)
    reverse.add_argument("--ready-file")

    host_listen = subparsers.add_parser("host-listen")
    host_listen.add_argument("--socket", required=True)
    host_listen.add_argument("--port", required=True, type=parse_port)
    host_listen.add_argument("--ready-file")
    return parser


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    try:
        if args.mode == "host-forward":
            serve_unix(args.socket, args.port, args.ready_file, probe=True)
        elif args.mode == "netns-listen":
            serve_tcp(args.port, args.socket, args.ready_file)
        elif args.mode == "netns-forward":
            serve_unix(args.socket, args.port, args.ready_file, probe=False)
        else:
            serve_tcp(args.port, args.socket, args.ready_file)
    except (BridgeError, OSError) as exc:
        print(f"netns-port-bridge: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

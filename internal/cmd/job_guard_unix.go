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
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	cliClient "github.com/LeonYoah/stx/internal/cli/client"
)

func startJobGuard(client *cliClient.Client, target jobGuardTarget) (*os.File, error) {
	if client == nil || os.Getenv("STX_DISABLE_JOB_GUARD") == "1" {
		return nil, nil
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(target)
	if err != nil {
		return nil, err
	}
	ready, notify, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer ready.Close()
	defer notify.Close()
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	launcher := exec.CommandContext(ctx, executable, jobGuardCommandName, "--launch")
	launcher.Env = append(os.Environ(), "STX_SERVER="+client.Server(), "STX_TOKEN="+client.Token(), "STX_GUARD_TARGET="+string(raw))
	launcher.ExtraFiles = []*os.File{reader, notify}
	launcher.SysProcAttr = jobGuardSysProcAttr()
	if err := launcher.Run(); err != nil {
		writeGuardDone(writer)
		return nil, err
	}
	_ = notify.Close()
	deadline, _ := ctx.Deadline()
	if err := ready.SetReadDeadline(deadline); err != nil {
		writeGuardDone(writer)
		return nil, err
	}
	var ack [1]byte
	if _, err := io.ReadFull(ready, ack[:]); err != nil {
		writeGuardDone(writer)
		return nil, fmt.Errorf("job guard did not start: %w", err)
	}
	if ack[0] != 1 {
		writeGuardDone(writer)
		return nil, fmt.Errorf("invalid job guard acknowledgement")
	}
	return writer, nil
}

func launchJobGuard(reader, notify *os.File) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	guard := exec.Command(executable, jobGuardCommandName)
	guard.ExtraFiles = []*os.File{reader, notify}
	if err := guard.Start(); err != nil {
		return err
	}
	return guard.Process.Release()
}

func jobGuardSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}

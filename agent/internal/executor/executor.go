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

package executor

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	pb "github.com/LeonYoah/stx/agent"
	"github.com/LeonYoah/stx/agent/internal/javaenv"
)

var (
	ErrUnknownCommandType     = errors.New("unknown command type")
	ErrCommandTimeout         = errors.New("command execution timed out")
	ErrCommandCancelled       = errors.New("command execution cancelled")
	ErrHandlerNotRegistered   = errors.New("no handler registered for command type")
	ErrExecutorNotInitialized = errors.New("executor not initialized")
)

type ProgressReporter interface {
	Report(progress int32, output string) error
}

type CommandHandler func(ctx context.Context, cmd *pb.CommandRequest, reporter ProgressReporter) (*pb.CommandResponse, error)

type CommandExecutor struct {
	handlers       map[pb.CommandType]CommandHandler
	mu             sync.RWMutex
	defaultTimeout time.Duration
}

func NewCommandExecutor() *CommandExecutor {
	return &CommandExecutor{
		handlers:       make(map[pb.CommandType]CommandHandler),
		defaultTimeout: 5 * time.Minute,
	}
}

func (e *CommandExecutor) RegisterHandler(cmdType pb.CommandType, handler CommandHandler) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.handlers[cmdType] = handler
}

func (e *CommandExecutor) UnregisterHandler(cmdType pb.CommandType) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.handlers, cmdType)
}

func (e *CommandExecutor) HasHandler(cmdType pb.CommandType) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	_, exists := e.handlers[cmdType]
	return exists
}

func (e *CommandExecutor) GetRegisteredTypes() []pb.CommandType {
	e.mu.RLock()
	defer e.mu.RUnlock()
	types := make([]pb.CommandType, 0, len(e.handlers))
	for t := range e.handlers {
		types = append(types, t)
	}
	return types
}

func (e *CommandExecutor) SetDefaultTimeout(timeout time.Duration) {
	e.defaultTimeout = timeout
}

func (e *CommandExecutor) Execute(ctx context.Context, cmd *pb.CommandRequest, reporter ProgressReporter) (*pb.CommandResponse, error) {
	if cmd == nil {
		return nil, errors.New("command request is nil")
	}

	if cmd.CommandId == "" {
		return nil, errors.New("command ID is required")
	}

	e.mu.RLock()
	handler, exists := e.handlers[cmd.Type]
	e.mu.RUnlock()

	if !exists {
		return e.createErrorResponse(cmd.CommandId, ErrHandlerNotRegistered), ErrHandlerNotRegistered
	}

	timeout := e.defaultTimeout
	if cmd.Timeout > 0 {
		timeout = time.Duration(cmd.Timeout) * time.Second
	}

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	execCtx = javaenv.WithHome(execCtx, cmd.Parameters[javaenv.ParamJavaHome])

	resultCh := make(chan *pb.CommandResponse, 1)
	errCh := make(chan error, 1)

	go func() {
		resp, err := handler(execCtx, cmd, reporter)
		if err != nil {
			errCh <- err
			return
		}
		resultCh <- resp
	}()

	select {
	case resp := <-resultCh:
		return resp, nil
	case err := <-errCh:
		return e.createErrorResponse(cmd.CommandId, err), err
	case <-execCtx.Done():
		if errors.Is(execCtx.Err(), context.DeadlineExceeded) {
			return e.createErrorResponse(cmd.CommandId, ErrCommandTimeout), ErrCommandTimeout
		}
		return e.createErrorResponse(cmd.CommandId, ErrCommandCancelled), ErrCommandCancelled
	}
}

func RouteCommand(cmdType pb.CommandType) string {
	switch cmdType {
	case pb.CommandType_PRECHECK:
		return "precheck"
	case pb.CommandType_INSTALL, pb.CommandType_UNINSTALL, pb.CommandType_UPGRADE:
		return "installer"
	case pb.CommandType_START, pb.CommandType_STOP, pb.CommandType_RESTART, pb.CommandType_STATUS:
		return "process"
	case pb.CommandType_COLLECT_LOGS, pb.CommandType_JVM_DUMP, pb.CommandType_THREAD_DUMP,
		pb.CommandType_THREAD_CPU, pb.CommandType_GC_STAT, pb.CommandType_VM_INFO:
		return "diagnostic"
	case pb.CommandType_UPDATE_CONFIG, pb.CommandType_ROLLBACK_CONFIG, pb.CommandType_PULL_CONFIG:
		return "config"
	default:
		return "unknown"
	}
}

func (e *CommandExecutor) createErrorResponse(commandID string, err error) *pb.CommandResponse {
	return &pb.CommandResponse{
		CommandId: commandID,
		Status:    pb.CommandStatus_FAILED,
		Progress:  0,
		Output:    "",
		Error:     err.Error(),
		Timestamp: time.Now().UnixMilli(),
	}
}

func CreateSuccessResponse(commandID string, output string) *pb.CommandResponse {
	return &pb.CommandResponse{
		CommandId: commandID,
		Status:    pb.CommandStatus_SUCCESS,
		Progress:  100,
		Output:    output,
		Error:     "",
		Timestamp: time.Now().UnixMilli(),
	}
}

func CreateProgressResponse(commandID string, progress int32, output string) *pb.CommandResponse {
	return &pb.CommandResponse{
		CommandId: commandID,
		Status:    pb.CommandStatus_RUNNING,
		Progress:  progress,
		Output:    output,
		Error:     "",
		Timestamp: time.Now().UnixMilli(),
	}
}

func CreateErrorResponse(commandID string, errMsg string) *pb.CommandResponse {
	return &pb.CommandResponse{
		CommandId: commandID,
		Status:    pb.CommandStatus_FAILED,
		Progress:  0,
		Output:    "",
		Error:     errMsg,
		Timestamp: time.Now().UnixMilli(),
	}
}

type NoOpReporter struct{}

func (r *NoOpReporter) Report(progress int32, output string) error {
	return nil
}

type ChannelReporter struct {
	CommandID string
	Ch        chan<- *pb.CommandResponse
}

func (r *ChannelReporter) Report(progress int32, output string) error {
	if r.Ch == nil {
		return nil
	}

	select {
	case r.Ch <- CreateProgressResponse(r.CommandID, progress, output):
		return nil
	default:
		return nil
	}
}

type CallbackReporter struct {
	CommandID string
	Callback  func(commandID string, progress int32, output string) error
}

func (r *CallbackReporter) Report(progress int32, output string) error {
	if r.Callback == nil {
		return nil
	}
	return r.Callback(r.CommandID, progress, output)
}

func CommandTypeToString(cmdType pb.CommandType) string {
	return cmdType.String()
}

func ValidateCommandRequest(cmd *pb.CommandRequest) error {
	if cmd == nil {
		return errors.New("command request is nil")
	}
	if cmd.CommandId == "" {
		return errors.New("command ID is required")
	}
	if cmd.Type == pb.CommandType_COMMAND_TYPE_UNSPECIFIED {
		return fmt.Errorf("command type is unspecified")
	}
	return nil
}

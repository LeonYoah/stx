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
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	cliClient "github.com/LeonYoah/stx/internal/cli/client"
	cliConfig "github.com/LeonYoah/stx/internal/cli/config"
	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const (
	jobGuardCommandName   = "__job-guard"
	guardGenerationPrefix = "generation "
	guardDoneLine         = "done"
)

// jobGuardRetryLimit 是管道 EOF 且没有 done 时按 ref 停止的重试上限，测试可改短。
// jobGuardRetryLimit is how long the guard retries cancel-by-ref after EOF without done; tests may shorten it.
var jobGuardRetryLimit = 30 * time.Minute

type jobGuardTarget struct {
	TaskID           uint   `json:"task_id"`
	GuardID          string `json:"guard_id"`
	ExternalRef      string `json:"external_ref,omitempty"`
	AttachGeneration int    `json:"attach_generation,omitempty"`
	BatchOnly        bool   `json:"batch_only,omitempty"`
}

func newJobGuardCommand() *cobra.Command {
	var launch bool
	command := &cobra.Command{
		Use:    jobGuardCommandName,
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			pipe, notify := os.NewFile(3, "guard-pipe"), os.NewFile(4, "guard-ready")
			defer pipe.Close()
			defer notify.Close()
			if launch {
				return launchJobGuard(pipe, notify)
			}
			var target jobGuardTarget
			if err := json.Unmarshal([]byte(os.Getenv("STX_GUARD_TARGET")), &target); err != nil {
				return err
			}
			if target.TaskID == 0 || target.GuardID == "" {
				return fmt.Errorf("invalid guard target")
			}
			if _, err := notify.Write([]byte{1}); err != nil {
				return err
			}
			_ = notify.Close()
			generation, done, err := readGuardPipe(pipe)
			if err != nil || done {
				return err
			}
			target.AttachGeneration = generation
			return retryCancelByRef(os.Getenv("STX_SERVER"), os.Getenv("STX_TOKEN"), target)
		},
	}
	command.Flags().BoolVar(&launch, "launch", false, "Start a detached job guard")
	return command
}

func readGuardPipe(reader io.Reader) (generation int, done bool, err error) {
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case line == guardDoneLine:
			return generation, true, nil
		case strings.HasPrefix(line, guardGenerationPrefix):
			parsed, parseErr := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, guardGenerationPrefix)))
			if parseErr == nil {
				generation = parsed
			}
		}
	}
	return generation, false, scanner.Err()
}

func (target jobGuardTarget) cancel(ctx context.Context, client *cliClient.Client) error {
	if target.AttachGeneration <= 0 {
		target.ExternalRef = ""
	}
	headers := map[string]string{"Idempotency-Key": "guard-" + uuid.NewString(), "X-STX-Confirm": "true"}
	var data any
	_, err := client.RequestWithHeaders(ctx, http.MethodPost, "/api/v1/sync/jobs/cancel-by-ref", target, headers, &data)
	return err
}

func retryCancelByRef(server, token string, target jobGuardTarget) error {
	if strings.TrimSpace(server) == "" || strings.TrimSpace(token) == "" {
		return nil
	}
	client, err := cliClient.New(cliConfig.Resolved{Server: server, Token: token, Timeout: 15 * time.Second}, nil)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), jobGuardRetryLimit)
	defer cancel()
	pendingUntil := time.Now().Add(2 * time.Minute)
	for backoff := time.Second; ; backoff = min(2*backoff, 30*time.Second) {
		reqErr := target.cancel(ctx, client)
		if reqErr == nil {
			return nil
		}
		var apiErr *cliClient.APIError
		pending := target.AttachGeneration == 0 && time.Now().Before(pendingUntil) && errors.As(reqErr, &apiErr) && apiErr.StatusCode == http.StatusNotFound
		if !pending && isIgnorableGuardCancelError(reqErr) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(applyJitter(backoff, 0.25, rand.Float64())):
		}
	}
}

func writeGuardGeneration(pipe *os.File, generation int) {
	if pipe == nil {
		return
	}
	_, _ = fmt.Fprintf(pipe, "%s%d\n", guardGenerationPrefix, generation)
}

func writeGuardDone(pipe *os.File) {
	if pipe == nil {
		return
	}
	_, _ = fmt.Fprintln(pipe, guardDoneLine)
	_ = pipe.Close()
}

func isIgnorableGuardCancelError(err error) bool {
	if err == nil {
		return true
	}
	var apiErr *cliClient.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case http.StatusConflict, http.StatusNotFound, http.StatusUnauthorized, http.StatusForbidden, http.StatusBadRequest:
			return true
		}
	}
	var cliErr *clioutput.CLIError
	if errors.As(err, &cliErr) {
		return cliErr.ExitCode == clioutput.ExitConflict || cliErr.ExitCode == clioutput.ExitNotFound
	}
	return false
}

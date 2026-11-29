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
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/spf13/cobra"
)

func newSyncJobLogsDownloadCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, role, pod, outputPath string
	command := &cobra.Command{
		Use:     "logs-download <id>",
		Short:   "Download full SeaTunnel job or pod logs to a local file",
		Long:    "Stream full SeaTunnel job or Kubernetes pod logs from GET /api/v1/sync/jobs/:id/logs/download to a local file. Stdout stays JSON.",
		Example: "stx sync job logs-download 1 --role master --file ./stx-job-1-master.log",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(command *cobra.Command, args []string) error {
			jobID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}
			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}
			if err := checkSpecialOperation(command, client, "sync.job.logs.download"); err != nil {
				return err
			}
			targetPath := strings.TrimSpace(outputPath)
			if targetPath == "" {
				targetPath = defaultJobLogsDownloadFilename(jobID, role)
			}
			finalPath, err := filepath.Abs(targetPath)
			if err != nil {
				return clioutput.WrapError(err, clioutput.CodeUsage, "resolve output path", clioutput.ExitUsage, false)
			}
			if _, err := os.Stat(finalPath); err == nil {
				return clioutput.NewError(clioutput.CodeConflict, "download target already exists", clioutput.ExitConflict, false)
			} else if !os.IsNotExist(err) {
				return clioutput.WrapError(err, clioutput.CodeFileTransfer, "inspect download target", clioutput.ExitFileTransfer, false)
			}
			if err := os.MkdirAll(filepath.Dir(finalPath), 0o755); err != nil {
				return clioutput.WrapError(err, clioutput.CodeFileTransfer, "create download directory", clioutput.ExitFileTransfer, false)
			}
			tempFile, err := os.CreateTemp(filepath.Dir(finalPath), ".stx-job-logs-*.part")
			if err != nil {
				return clioutput.WrapError(err, clioutput.CodeFileTransfer, "create temporary download file", clioutput.ExitFileTransfer, false)
			}
			tempPath := tempFile.Name()
			defer func() { _ = os.Remove(tempPath) }()

			query := url.Values{}
			if trimmedRole := strings.TrimSpace(role); trimmedRole != "" {
				query.Set("role", trimmedRole)
			}
			if trimmedPod := strings.TrimSpace(pod); trimmedPod != "" {
				query.Set("pod", trimmedPod)
			}
			endpoint := fmt.Sprintf("/api/v1/sync/jobs/%d/logs/download", jobID)
			if encoded := query.Encode(); encoded != "" {
				endpoint += "?" + encoded
			}
			requestID, err := client.WithTimeout(5*time.Minute).Download(command.Context(), endpoint, tempFile)
			if closeErr := tempFile.Close(); err == nil && closeErr != nil {
				err = closeErr
			}
			if err != nil {
				return err
			}
			if err := os.Rename(tempPath, finalPath); err != nil {
				return clioutput.WrapError(err, clioutput.CodeFileTransfer, "store downloaded job logs", clioutput.ExitFileTransfer, false)
			}
			checksum, size, err := checksumFile(finalPath)
			if err != nil {
				return err
			}
			return renderCommandResultWithRequestID(command, "sync.job.logs.download", requestID, map[string]any{
				"job_id": jobID,
				"file":   finalPath,
				"size":   size,
				"sha256": checksum,
			})
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().StringVar(&role, "role", "", "Optional pod role filter: master or worker")
	command.Flags().StringVar(&pod, "pod", "", "Optional specific pod name")
	command.Flags().StringVar(&outputPath, "file", "", "Destination file path")
	return command
}

func defaultJobLogsDownloadFilename(jobID uint, role string) string {
	var b strings.Builder
	for _, ch := range strings.ToLower(strings.TrimSpace(role)) {
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' {
			b.WriteRune(ch)
		}
	}
	suffix := b.String()
	if suffix == "" {
		suffix = "all"
	}
	return fmt.Sprintf("stx-job-%d-%s.log", jobID, suffix)
}

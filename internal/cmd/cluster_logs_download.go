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
	"strconv"
	"strings"
	"time"

	cliClient "github.com/LeonYoah/stx/internal/cli/client"
	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/spf13/cobra"
)

func newClusterK8sPodLogsDownloadCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, outputPath string
	command := &cobra.Command{
		Use:     "k8s-pod-logs-download <id> <pod>",
		Short:   "Download full Kubernetes pod logs to a local file",
		Long:    "Stream full Kubernetes pod logs from GET /api/v1/clusters/:id/k8s/pods/:pod/logs/download to a local file. Stdout stays JSON.",
		Example: "stx cluster k8s-pod-logs-download 1 seatunnel-worker-0 --file ./stx-cluster-1-seatunnel-worker-0.log",
		Args:    usageArgs(cobra.ExactArgs(2)),
		RunE: func(command *cobra.Command, args []string) error {
			clusterID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}
			podName := strings.TrimSpace(args[1])
			if podName == "" {
				return clioutput.NewError(clioutput.CodeUsage, "pod name is required", clioutput.ExitUsage, false)
			}
			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}
			if err := checkSpecialOperation(command, client, "cluster.k8s-pod-logs-download"); err != nil {
				return err
			}
			targetPath := strings.TrimSpace(outputPath)
			if targetPath == "" {
				targetPath = defaultClusterK8sPodLogsDownloadFilename(clusterID, podName)
			}
			endpoint := fmt.Sprintf("/api/v1/clusters/%d/k8s/pods/%s/logs/download", clusterID, url.PathEscape(podName))
			finalPath, requestID, size, checksum, err := downloadLogEndpointToFile(command, client, endpoint, targetPath, ".stx-pod-logs-*.part")
			if err != nil {
				return err
			}
			return renderCommandResultWithRequestID(command, "cluster.k8s-pod-logs-download", requestID, map[string]any{
				"cluster_id": clusterID,
				"pod":        podName,
				"file":       finalPath,
				"size":       size,
				"sha256":     checksum,
			})
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().StringVar(&outputPath, "file", "", "Destination file path")
	return command
}

func newClusterNodeLogsDownloadCommand(storeProvider authStoreProvider) *cobra.Command {
	var namespace, mode, filter, date, outputPath string
	var lines int
	command := &cobra.Command{
		Use:     "logs-download <id> <nodeId>",
		Short:   "Download cluster node logs to a local file",
		Long:    "Download cluster node logs from GET /api/v1/clusters/:id/nodes/:nodeId/logs/download to a local file. Stdout stays JSON.",
		Example: "stx cluster node logs-download 6 1 --file ./stx-cluster-6-node-1.log",
		Args:    usageArgs(cobra.ExactArgs(2)),
		RunE: func(command *cobra.Command, args []string) error {
			clusterID, err := parseTaskID(args[0])
			if err != nil {
				return err
			}
			nodeID, err := parseTaskID(args[1])
			if err != nil {
				return err
			}
			client, err := clientForNamespace(storeProvider, namespace)
			if err != nil {
				return err
			}
			if err := checkSpecialOperation(command, client, "cluster.node.logs-download"); err != nil {
				return err
			}
			targetPath := strings.TrimSpace(outputPath)
			if targetPath == "" {
				targetPath = fmt.Sprintf("stx-cluster-%d-node-%d.log", clusterID, nodeID)
			}
			query := url.Values{}
			if lines > 0 {
				query.Set("lines", strconv.Itoa(lines))
			}
			if trimmedMode := strings.TrimSpace(mode); trimmedMode != "" {
				query.Set("mode", trimmedMode)
			}
			if trimmedFilter := strings.TrimSpace(filter); trimmedFilter != "" {
				query.Set("filter", trimmedFilter)
			}
			if trimmedDate := strings.TrimSpace(date); trimmedDate != "" {
				query.Set("date", trimmedDate)
			}
			endpoint := fmt.Sprintf("/api/v1/clusters/%d/nodes/%d/logs/download", clusterID, nodeID)
			if encoded := query.Encode(); encoded != "" {
				endpoint += "?" + encoded
			}
			finalPath, requestID, size, checksum, err := downloadLogEndpointToFile(command, client, endpoint, targetPath, ".stx-node-logs-*.part")
			if err != nil {
				return err
			}
			return renderCommandResultWithRequestID(command, "cluster.node.logs-download", requestID, map[string]any{
				"cluster_id": clusterID,
				"node_id":    nodeID,
				"file":       finalPath,
				"size":       size,
				"sha256":     checksum,
			})
		},
	}
	command.Flags().StringVar(&namespace, "namespace", "", "Local namespace to use")
	command.Flags().IntVar(&lines, "lines", 0, "Number of log lines")
	command.Flags().StringVar(&mode, "mode", "", "Read mode: all, tail, or head")
	command.Flags().StringVar(&filter, "filter", "", "Log filter pattern")
	command.Flags().StringVar(&date, "date", "", "Rolling log date suffix")
	command.Flags().StringVar(&outputPath, "file", "", "Destination file path")
	return command
}

func downloadLogEndpointToFile(command *cobra.Command, client *cliClient.Client, endpoint, targetPath, tempPattern string) (string, string, int64, string, error) {
	finalPath, err := filepath.Abs(targetPath)
	if err != nil {
		return "", "", 0, "", clioutput.WrapError(err, clioutput.CodeUsage, "resolve output path", clioutput.ExitUsage, false)
	}
	if _, err := os.Stat(finalPath); err == nil {
		return "", "", 0, "", clioutput.NewError(clioutput.CodeConflict, "download target already exists", clioutput.ExitConflict, false)
	} else if !os.IsNotExist(err) {
		return "", "", 0, "", clioutput.WrapError(err, clioutput.CodeFileTransfer, "inspect download target", clioutput.ExitFileTransfer, false)
	}
	if err := os.MkdirAll(filepath.Dir(finalPath), 0o755); err != nil {
		return "", "", 0, "", clioutput.WrapError(err, clioutput.CodeFileTransfer, "create download directory", clioutput.ExitFileTransfer, false)
	}
	tempFile, err := os.CreateTemp(filepath.Dir(finalPath), tempPattern)
	if err != nil {
		return "", "", 0, "", clioutput.WrapError(err, clioutput.CodeFileTransfer, "create temporary download file", clioutput.ExitFileTransfer, false)
	}
	tempPath := tempFile.Name()
	defer func() { _ = os.Remove(tempPath) }()

	requestID, err := client.WithTimeout(5*time.Minute).Download(command.Context(), endpoint, tempFile)
	if closeErr := tempFile.Close(); err == nil && closeErr != nil {
		err = closeErr
	}
	if err != nil {
		return "", "", 0, "", err
	}
	if err := os.Rename(tempPath, finalPath); err != nil {
		return "", "", 0, "", clioutput.WrapError(err, clioutput.CodeFileTransfer, "store downloaded logs", clioutput.ExitFileTransfer, false)
	}
	checksum, size, err := checksumFile(finalPath)
	if err != nil {
		return "", "", 0, "", err
	}
	return finalPath, requestID, size, checksum, nil
}

func defaultClusterK8sPodLogsDownloadFilename(clusterID uint, podName string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(podName) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	safePod := strings.Trim(b.String(), "._-")
	if safePod == "" {
		safePod = "pod"
	}
	return fmt.Sprintf("stx-cluster-%d-%s.log", clusterID, safePod)
}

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

package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

type ConfigType string

const (
	ConfigTypeSeatunnel       ConfigType = "seatunnel.yaml"
	ConfigTypeHazelcast       ConfigType = "hazelcast.yaml"
	ConfigTypeHazelcastClient ConfigType = "hazelcast-client.yaml"
	ConfigTypeJVMOptions      ConfigType = "jvm_options"
	ConfigTypeLog4j2          ConfigType = "log4j2.properties"

	ConfigTypeSeatunnelEnv ConfigType = "seatunnel-env.sh"

	ConfigTypeHazelcastMaster  ConfigType = "hazelcast-master.yaml"
	ConfigTypeHazelcastWorker  ConfigType = "hazelcast-worker.yaml"
	ConfigTypeJVMMasterOptions ConfigType = "jvm_master_options"
	ConfigTypeJVMWorkerOptions ConfigType = "jvm_worker_options"
)

func GetConfigFilePath(configType ConfigType) string {
	switch configType {
	case ConfigTypeSeatunnel:
		return "config/seatunnel.yaml"
	case ConfigTypeHazelcast:
		return "config/hazelcast.yaml"
	case ConfigTypeHazelcastClient:
		return "config/hazelcast-client.yaml"
	case ConfigTypeJVMOptions:
		return "config/jvm_options"
	case ConfigTypeLog4j2:
		return "config/log4j2.properties"
	case ConfigTypeSeatunnelEnv:
		return "config/seatunnel-env.sh"
	case ConfigTypeHazelcastMaster:
		return "config/hazelcast-master.yaml"
	case ConfigTypeHazelcastWorker:
		return "config/hazelcast-worker.yaml"
	case ConfigTypeJVMMasterOptions:
		return "config/jvm_master_options"
	case ConfigTypeJVMWorkerOptions:
		return "config/jvm_worker_options"
	default:
		return ""
	}
}

type Manager struct {
	writeMu   sync.Mutex
	backupDir string
}

func NewManager() *Manager {
	return &Manager{
		backupDir: "config_backups",
	}
}

type PullConfigResult struct {
	Success    bool   `json:"success"`
	Message    string `json:"message"`
	ConfigType string `json:"config_type"`
	Content    string `json:"content"`
	FilePath   string `json:"file_path"`
}

func (m *Manager) PullConfig(installDir string, configType string) (*PullConfigResult, error) {
	ct := ConfigType(configType)
	relativePath := GetConfigFilePath(ct)
	if relativePath == "" {
		return &PullConfigResult{
			Success:    false,
			Message:    fmt.Sprintf("unsupported config type: %s", configType),
			ConfigType: configType,
		}, nil
	}

	fullPath := filepath.Join(installDir, relativePath)

	if _, err := os.Stat(fullPath); os.IsNotExist(err) {
		return &PullConfigResult{
			Success:    false,
			Message:    fmt.Sprintf("config file not found: %s", fullPath),
			ConfigType: configType,
			FilePath:   fullPath,
		}, nil
	}

	content, err := os.ReadFile(fullPath)
	if err != nil {
		return &PullConfigResult{
			Success:    false,
			Message:    fmt.Sprintf("failed to read config file: %v", err),
			ConfigType: configType,
			FilePath:   fullPath,
		}, nil
	}

	return &PullConfigResult{
		Success:    true,
		Message:    "config file read successfully",
		ConfigType: configType,
		Content:    string(content),
		FilePath:   fullPath,
	}, nil
}

type UpdateConfigResult struct {
	Success    bool   `json:"success"`
	Message    string `json:"message"`
	BackupPath string `json:"backup_path,omitempty"`
}

func (m *Manager) UpdateConfig(installDir string, configType string, content string, backup bool) (*UpdateConfigResult, error) {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	ct := ConfigType(configType)
	relativePath := GetConfigFilePath(ct)
	if relativePath == "" {
		return &UpdateConfigResult{
			Success: false,
			Message: fmt.Sprintf("unsupported config type: %s", configType),
		}, nil
	}

	fullPath := filepath.Join(installDir, relativePath)

	var backupPath string
	if backup {
		if _, err := os.Stat(fullPath); err == nil {
			backupPath, err = m.backupConfig(installDir, fullPath, configType)
			if err != nil {
				return &UpdateConfigResult{
					Success: false,
					Message: fmt.Sprintf("failed to backup config file: %v", err),
				}, nil
			}
		}
	}

	dir := filepath.Dir(fullPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return &UpdateConfigResult{
			Success:    false,
			Message:    fmt.Sprintf("failed to create config directory: %v", err),
			BackupPath: backupPath,
		}, nil
	}

	if err := os.WriteFile(fullPath, []byte(content), 0644); err != nil {
		return &UpdateConfigResult{
			Success:    false,
			Message:    fmt.Sprintf("failed to write config file: %v", err),
			BackupPath: backupPath,
		}, nil
	}

	return &UpdateConfigResult{
		Success:    true,
		Message:    "config file updated successfully",
		BackupPath: backupPath,
	}, nil
}

func (m *Manager) backupConfig(installDir, filePath, configType string) (string, error) {
	root, err := os.OpenRoot(installDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	content, err := os.ReadFile(filePath)
	if err != nil {
		return "", err
	}
	return m.backupBytes(root, configType, content)

}

func (m *Manager) PullAllConfigs(installDir string) (map[string]*PullConfigResult, error) {
	configTypes := []ConfigType{
		ConfigTypeSeatunnel,
		ConfigTypeHazelcast,
		ConfigTypeHazelcastClient,
		ConfigTypeJVMOptions,
		ConfigTypeLog4j2,
		ConfigTypeSeatunnelEnv,
		ConfigTypeHazelcastMaster,
		ConfigTypeHazelcastWorker,
		ConfigTypeJVMMasterOptions,
		ConfigTypeJVMWorkerOptions,
	}

	results := make(map[string]*PullConfigResult)
	for _, ct := range configTypes {
		result, err := m.PullConfig(installDir, string(ct))
		if err != nil {
			return nil, err
		}
		results[string(ct)] = result
	}

	return results, nil
}

func (r *PullConfigResult) ToJSON() string {
	data, _ := json.Marshal(r)
	return string(data)
}

func (r *UpdateConfigResult) ToJSON() string {
	data, _ := json.Marshal(r)
	return string(data)
}

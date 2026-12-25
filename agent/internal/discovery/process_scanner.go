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

package discovery

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/agent/internal/javaenv"
	"github.com/LeonYoah/stx/agent/internal/logger"
	"github.com/LeonYoah/stx/internal/seatunnel/precheck"
)

const SeaTunnelMainClass = "org.apache.seatunnel.core.starter.seatunnel.SeaTunnelServer"

type ProcessScanner struct{}

func NewProcessScanner() *ProcessScanner {
	return &ProcessScanner{}
}

type DiscoveredProcess struct {
	ConfigChecks  []precheck.Check `json:"config_checks,omitempty"`
	PID           int              `json:"pid"`
	InstallDir    string           `json:"install_dir"`
	Role          string           `json:"role"`
	Version       string           `json:"version"`
	HazelcastPort int              `json:"hazelcast_port"`
	APIPort       int              `json:"api_port"`
	ClusterName   string           `json:"cluster_name,omitempty"`
	JavaHome      string           `json:"java_home,omitempty"`
}

func (s *ProcessScanner) ScanProcesses() ([]*DiscoveredProcess, error) {
	if runtime.GOOS == "windows" {
		return s.scanProcessesWindows()
	}
	return s.scanProcessesUnix()
}

func (s *ProcessScanner) scanProcessesUnix() ([]*DiscoveredProcess, error) {
	ctx := context.Background()
	var processes []*DiscoveredProcess

	cmd := exec.Command("/bin/bash", "-c", fmt.Sprintf("ps -ef | grep '%s' | grep -v grep", SeaTunnelMainClass))
	output, err := cmd.Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			logger.InfoF(ctx, "[ProcessScanner] No SeaTunnel processes found")
			return processes, nil
		}
		return nil, fmt.Errorf("failed to scan processes: %w", err)
	}

	versionDetector := NewVersionDetector()
	configReader := NewConfigReader()
	candidates := make([]*discoveredProcessCandidate, 0)

	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if line == "" {
			continue
		}

		candidate, err := s.parseUnixProcessCandidate(line)
		if err != nil {
			logger.WarnF(ctx, "[ProcessScanner] Warning: failed to parse process line: %v", err)
			continue
		}
		if candidate == nil {
			continue
		}

		if rt, ok := javaenv.FromProcess(candidate.PID); ok {
			candidate.JavaHome = rt.JavaHome
		}
		if candidate.InstallDir != "" {
			candidate.Version = versionDetector.DetectVersion(candidate.InstallDir)
			candidate.HazelcastPort = configReader.ReadHazelcastPortPrefer(
				candidate.InstallDir,
				candidate.Role,
				candidate.HazelcastCfg,
			)
			candidate.ClusterName = configReader.ReadHazelcastClusterName(candidate.InstallDir, candidate.Role)
			candidate.APIPort = configReader.ReadAPIPort(candidate.InstallDir)
		}
		candidates = append(candidates, candidate)
	}

	for _, candidate := range dedupeDiscoveredProcesses(candidates) {
		proc := candidate.toDiscoveredProcess()
		configReader.CheckProcess(proc, candidate.HazelcastCfg)
		processes = append(processes, proc)
		logger.InfoF(ctx, "[ProcessScanner] Found: PID=%d, Role=%s, InstallDir=%s, Version=%s, HazelcastPort=%d, APIPort=%d, ClusterName=%s",
			proc.PID, proc.Role, proc.InstallDir, proc.Version, proc.HazelcastPort, proc.APIPort, proc.ClusterName)
	}

	return processes, nil
}

func (s *ProcessScanner) scanProcessesWindows() ([]*DiscoveredProcess, error) {
	var processes []*DiscoveredProcess

	cmd := exec.Command("wmic", "process", "where", "name like '%java%'", "get", "ProcessId,CommandLine", "/format:csv")
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to scan processes on Windows: %w", err)
	}

	versionDetector := NewVersionDetector()
	configReader := NewConfigReader()

	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.Contains(line, SeaTunnelMainClass) {
			continue
		}

		parts := strings.Split(line, ",")
		if len(parts) < 3 {
			continue
		}

		pid, err := strconv.Atoi(strings.TrimSpace(parts[len(parts)-1]))
		if err != nil {
			continue
		}

		cmdline := strings.Join(parts[1:len(parts)-1], ",")
		installDir, role := s.parseCommandLine(cmdline)
		hazelcastCfg := ActiveHazelcastConfig(cmdline)

		proc := &DiscoveredProcess{
			PID:        pid,
			InstallDir: installDir,
			Role:       role,
		}

		if installDir != "" {
			proc.Version = versionDetector.DetectVersion(installDir)
			proc.HazelcastPort = configReader.ReadHazelcastPortPrefer(installDir, role, hazelcastCfg)
			proc.ClusterName = configReader.ReadHazelcastClusterName(installDir, role)
			proc.APIPort = configReader.ReadAPIPort(installDir)
			configReader.CheckProcess(proc, hazelcastCfg)
		}

		processes = append(processes, proc)
	}

	return processes, nil
}

func (s *ProcessScanner) parseUnixProcessCandidate(line string) (*discoveredProcessCandidate, error) {
	fields := strings.Fields(line)
	if len(fields) < 8 {
		return nil, fmt.Errorf("invalid ps line format")
	}

	pid, err := strconv.Atoi(fields[1])
	if err != nil {
		return nil, fmt.Errorf("failed to parse PID: %w", err)
	}
	ppid, err := strconv.Atoi(fields[2])
	if err != nil {
		ppid = 0
	}

	cmdline := strings.Join(fields[7:], " ")
	installDir, role := s.parseCommandLine(cmdline)

	return &discoveredProcessCandidate{
		PID:          pid,
		PPID:         ppid,
		InstallDir:   installDir,
		Role:         role,
		CommandLine:  cmdline,
		HazelcastCfg: ActiveHazelcastConfig(cmdline),
	}, nil
}

func (s *ProcessScanner) parseUnixProcessLine(line string) (*DiscoveredProcess, error) {
	candidate, err := s.parseUnixProcessCandidate(line)
	if err != nil {
		return nil, err
	}
	return candidate.toDiscoveredProcess(), nil
}

func ActiveHazelcastConfig(cmdline string) string {
	var active string
	for _, arg := range strings.Fields(cmdline) {
		if value, ok := strings.CutPrefix(strings.Trim(arg, "\"'"), "-Dhazelcast.config="); ok {
			active = precheck.ActiveFile(value)
		}
	}
	return active
}

func (s *ProcessScanner) parseCommandLine(cmdline string) (installDir, role string) {
	role = "hybrid"

	logsPathRegex := regexp.MustCompile(`-Dseatunnel\.logs\.path=([^\s]+)`)
	if matches := logsPathRegex.FindStringSubmatch(cmdline); len(matches) > 1 {
		logsPath := matches[1]
		if strings.HasSuffix(logsPath, "/logs") {
			installDir = strings.TrimSuffix(logsPath, "/logs")
		} else if strings.HasSuffix(logsPath, "\\logs") {
			installDir = strings.TrimSuffix(logsPath, "\\logs")
		}
	}

	if installDir == "" {
		configRegex := regexp.MustCompile(`-Dseatunnel\.config=([^\s]+)`)
		if matches := configRegex.FindStringSubmatch(cmdline); len(matches) > 1 {
			configPath := matches[1]
			if idx := strings.Index(configPath, "/config/"); idx > 0 {
				installDir = configPath[:idx]
			} else if idx := strings.Index(configPath, "\\config\\"); idx > 0 {
				installDir = configPath[:idx]
			}
		}
	}

	if installDir == "" {
		configPath := ActiveHazelcastConfig(cmdline)
		if idx := strings.Index(configPath, "/config/"); idx > 0 {
			installDir = configPath[:idx]
		} else if idx := strings.Index(configPath, "\\config\\"); idx > 0 {
			installDir = configPath[:idx]
		}
	}

	if installDir == "" {
		cpRegex := regexp.MustCompile(`-cp\s+([^\s]+)`)
		if matches := cpRegex.FindStringSubmatch(cmdline); len(matches) > 1 {
			cp := matches[1]
			if idx := strings.Index(cp, "/lib/"); idx > 0 {
				installDir = cp[:idx]
			} else if idx := strings.Index(cp, "\\lib\\"); idx > 0 {
				installDir = cp[:idx]
			}
		}
	}

	if installDir == "" {
		cpRegex := regexp.MustCompile(`-classpath\s+([^\s]+)`)
		if matches := cpRegex.FindStringSubmatch(cmdline); len(matches) > 1 {
			cp := matches[1]
			if idx := strings.Index(cp, "/lib/"); idx > 0 {
				installDir = cp[:idx]
			} else if idx := strings.Index(cp, "\\lib\\"); idx > 0 {
				installDir = cp[:idx]
			}
		}
	}

	if installDir == "" {
		homeRegex := regexp.MustCompile(`-DSEATUNNEL_HOME=([^\s]+)`)
		if matches := homeRegex.FindStringSubmatch(cmdline); len(matches) > 1 {
			installDir = matches[1]
		}
	}

	roleRegex := regexp.MustCompile(`\s-r\s+(master|worker)`)
	if matches := roleRegex.FindStringSubmatch(cmdline); len(matches) > 1 {
		role = matches[1]
	}

	return installDir, role
}

func (s *ProcessScanner) MatchesNode(cmdline, dir, role string) bool {
	install, actualRole := s.parseCommandLine(cmdline)
	return install == dir && actualRole == role && s.IsSeaTunnelProcess(cmdline)
}

func (s *ProcessScanner) IsSeaTunnelProcess(cmdline string) bool {
	return strings.Contains(cmdline, SeaTunnelMainClass)
}

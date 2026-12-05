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

package installer

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	processmanager "github.com/LeonYoah/stx/agent/internal/process"
)

var (
	portListenerPIDsLookup      = stxJavaProxyPIDsByPort
	processArgvLookup           = stxJavaProxyProcessArgv
	matchesSeaTunnelProcessFunc = processmanager.MatchesSeaTunnelProcess
	findSeaTunnelProcessFunc    = processmanager.FindSeaTunnelProcess
	procPortListeningInodesFunc = procListeningInodesForPort
	procPIDHasSocketInodeFunc   = procPIDHasAnySocketInode
	javaProxyCandidatePIDFunc   = stxJavaProxyOwnedCandidatePID
	portOwnershipGOOS           = func() string { return runtime.GOOS }
)

func IsSTXJavaProxyOwnedByInstallDir(ctx context.Context, port int, installDir string) bool {
	cleanedDir := filepath.Clean(strings.TrimSpace(installDir))
	if port <= 0 || cleanedDir == "" || cleanedDir == "." {
		return false
	}
	pids := portListenerPIDsLookup(ctx, port)
	if len(pids) > 0 {
		for _, pid := range pids {
			argv := processArgvLookup(pid)
			if len(argv) > 0 && stxJavaProxyArgvMatchesDesired(argv, cleanedDir, "") {
				return true
			}
		}
		return false
	}
	if portOwnershipGOOS() != "linux" {
		return false
	}
	inodes := procPortListeningInodesFunc(port)
	if len(inodes) == 0 {
		return false
	}
	candidatePID := javaProxyCandidatePIDFunc(cleanedDir)
	return candidatePID > 0 && procPIDHasSocketInodeFunc(candidatePID, inodes)
}

func IsSeaTunnelPortOwnedByInstallDir(ctx context.Context, port int, installDir, role string) bool {
	cleanedDir := filepath.Clean(strings.TrimSpace(installDir))
	if port <= 0 || cleanedDir == "" || cleanedDir == "." {
		return false
	}
	pids := portListenerPIDsLookup(ctx, port)
	if len(pids) > 0 {
		for _, pid := range pids {
			matched, err := matchesSeaTunnelProcessFunc(ctx, pid, cleanedDir, role)
			if err == nil && matched {
				return true
			}
		}
		return false
	}
	if portOwnershipGOOS() != "linux" {
		return false
	}
	inodes := procPortListeningInodesFunc(port)
	if len(inodes) == 0 {
		return false
	}
	pid, _, err := findSeaTunnelProcessFunc(ctx, cleanedDir, role)
	return err == nil && pid > 0 && procPIDHasSocketInodeFunc(pid, inodes)
}

func stxJavaProxyOwnedCandidatePID(installDir string) int {
	stateDir := stxJavaProxyServiceStateDir(installDir)
	if pid := stxJavaProxyLegacyOwnedPID(stateDir, installDir); pid > 0 {
		return pid
	}
	legacyDir := stxJavaProxyServiceLegacyStateDir(installDir)
	if legacyDir != stateDir {
		return stxJavaProxyLegacyOwnedPID(legacyDir, installDir)
	}
	return 0
}

func procListeningInodesForPort(port int) map[string]struct{} {
	inodes := make(map[string]struct{})
	for _, procPath := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, err := os.ReadFile(procPath)
		if err != nil {
			continue
		}
		for inode := range parseProcNetTCPListeningInodes(string(data), port) {
			inodes[inode] = struct{}{}
		}
	}
	return inodes
}

func parseProcNetTCPListeningInodes(content string, port int) map[string]struct{} {
	inodes := make(map[string]struct{})
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		if i == 0 {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 10 {
			continue
		}
		if !strings.EqualFold(fields[3], "0A") {
			continue
		}
		addrParts := strings.Split(fields[1], ":")
		if len(addrParts) != 2 {
			continue
		}
		parsedPort, err := strconv.ParseUint(addrParts[1], 16, 32)
		if err != nil || int(parsedPort) != port {
			continue
		}
		inode := strings.TrimSpace(fields[9])
		if inode != "" && inode != "0" {
			inodes[inode] = struct{}{}
		}
	}
	return inodes
}

func procPIDHasAnySocketInode(pid int, inodes map[string]struct{}) bool {
	if pid <= 0 || len(inodes) == 0 {
		return false
	}
	fdDir := filepath.Join("/proc", strconv.Itoa(pid), "fd")
	entries, err := os.ReadDir(fdDir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		target, err := os.Readlink(filepath.Join(fdDir, entry.Name()))
		if err != nil {
			continue
		}
		if !strings.HasPrefix(target, "socket:[") || !strings.HasSuffix(target, "]") {
			continue
		}
		inode := target[len("socket:[") : len(target)-1]
		if _, ok := inodes[inode]; ok {
			return true
		}
	}
	return false
}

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
	"testing"
)

func restorePortOwnershipHooks(t *testing.T) {
	t.Helper()
	origPIDs := portListenerPIDsLookup
	origArgv := processArgvLookup
	origMatches := matchesSeaTunnelProcessFunc
	origFind := findSeaTunnelProcessFunc
	origInodes := procPortListeningInodesFunc
	origHasInode := procPIDHasSocketInodeFunc
	origProxyCandidate := javaProxyCandidatePIDFunc
	origGOOS := portOwnershipGOOS
	t.Cleanup(func() {
		portListenerPIDsLookup = origPIDs
		processArgvLookup = origArgv
		matchesSeaTunnelProcessFunc = origMatches
		findSeaTunnelProcessFunc = origFind
		procPortListeningInodesFunc = origInodes
		procPIDHasSocketInodeFunc = origHasInode
		javaProxyCandidatePIDFunc = origProxyCandidate
		portOwnershipGOOS = origGOOS
	})
}

func TestIsSTXJavaProxyOwnedByInstallDir(t *testing.T) {
	restorePortOwnershipHooks(t)
	portOwnershipGOOS = func() string { return "linux" }

	t.Run("matches listener argv for same install dir", func(t *testing.T) {
		portListenerPIDsLookup = func(context.Context, int) []int { return []int{4100} }
		processArgvLookup = func(pid int) []string {
			if pid != 4100 {
				return nil
			}
			return []string{"java", "-DSEATUNNEL_HOME=/opt/seatunnel-2.3.13", "-jar", "/opt/seatunnel-2.3.13/lib/stx-java-proxy.jar"}
		}
		if !IsSTXJavaProxyOwnedByInstallDir(context.Background(), 18080, "/opt/seatunnel-2.3.13/") {
			t.Fatal("expected proxy owned by /opt/seatunnel-2.3.13 to match")
		}
	})

	t.Run("rejects foreign process and other install dir", func(t *testing.T) {
		portListenerPIDsLookup = func(context.Context, int) []int { return []int{4200} }
		processArgvLookup = func(int) []string {
			return []string{"java", "-DSEATUNNEL_HOME=/opt/seatunnel-other", "-jar", "/opt/seatunnel-other/lib/stx-java-proxy.jar"}
		}
		if IsSTXJavaProxyOwnedByInstallDir(context.Background(), 18080, "/opt/seatunnel-2.3.13") {
			t.Fatal("expected proxy from another install dir to be rejected")
		}
	})

	t.Run("fails closed when listener argv is unreadable", func(t *testing.T) {
		portListenerPIDsLookup = func(context.Context, int) []int { return []int{4300} }
		processArgvLookup = func(int) []string { return nil }
		if IsSTXJavaProxyOwnedByInstallDir(context.Background(), 18080, "/opt/seatunnel-2.3.13") {
			t.Fatal("expected unreadable argv to fail closed")
		}
	})

	t.Run("falls back to linux proc socket inode verification", func(t *testing.T) {
		portListenerPIDsLookup = func(context.Context, int) []int { return nil }
		procPortListeningInodesFunc = func(port int) map[string]struct{} {
			if port != 18080 {
				return nil
			}
			return map[string]struct{}{"998877": {}}
		}
		javaProxyCandidatePIDFunc = func(installDir string) int {
			if installDir == "/opt/seatunnel-2.3.13" {
				return 4400
			}
			return 0
		}
		procPIDHasSocketInodeFunc = func(pid int, inodes map[string]struct{}) bool {
			_, ok := inodes["998877"]
			return pid == 4400 && ok
		}
		if !IsSTXJavaProxyOwnedByInstallDir(context.Background(), 18080, "/opt/seatunnel-2.3.13") {
			t.Fatal("expected linux proc inode fallback to verify proxy ownership")
		}
		if IsSTXJavaProxyOwnedByInstallDir(context.Background(), 18080, "/opt/seatunnel-other") {
			t.Fatal("expected mismatched install dir to fail proc inode fallback")
		}
	})
}

func TestIsSeaTunnelPortOwnedByInstallDir(t *testing.T) {
	restorePortOwnershipHooks(t)
	portOwnershipGOOS = func() string { return "linux" }

	t.Run("matches listener pid owned by seatunnel role", func(t *testing.T) {
		portListenerPIDsLookup = func(context.Context, int) []int { return []int{5100} }
		matchesSeaTunnelProcessFunc = func(_ context.Context, pid int, installDir, role string) (bool, error) {
			return pid == 5100 && installDir == "/opt/seatunnel-2.3.13" && role == "master", nil
		}
		if !IsSeaTunnelPortOwnedByInstallDir(context.Background(), 5801, "/opt/seatunnel-2.3.13", "master") {
			t.Fatal("expected master listener pid to match")
		}
	})

	t.Run("rejects foreign listener even if seatunnel runs on another port", func(t *testing.T) {
		portListenerPIDsLookup = func(context.Context, int) []int { return []int{9999} }
		matchesSeaTunnelProcessFunc = func(_ context.Context, pid int, _, _ string) (bool, error) {
			return pid == 5100, nil
		}
		if IsSeaTunnelPortOwnedByInstallDir(context.Background(), 8080, "/opt/seatunnel-2.3.13", "master") {
			t.Fatal("expected foreign listener pid 9999 to be rejected")
		}
	})

	t.Run("falls back to linux proc socket inode verification", func(t *testing.T) {
		portListenerPIDsLookup = func(context.Context, int) []int { return nil }
		procPortListeningInodesFunc = func(port int) map[string]struct{} {
			if port != 5802 {
				return nil
			}
			return map[string]struct{}{"776655": {}}
		}
		findSeaTunnelProcessFunc = func(_ context.Context, installDir, role string) (int, string, error) {
			if installDir == "/opt/seatunnel-2.3.13" && role == "worker" {
				return 5200, "java SeaTunnelServer -r worker", nil
			}
			return 0, "", nil
		}
		procPIDHasSocketInodeFunc = func(pid int, inodes map[string]struct{}) bool {
			_, ok := inodes["776655"]
			return pid == 5200 && ok
		}
		if !IsSeaTunnelPortOwnedByInstallDir(context.Background(), 5802, "/opt/seatunnel-2.3.13", "worker") {
			t.Fatal("expected linux proc inode fallback to match worker socket")
		}
		if IsSeaTunnelPortOwnedByInstallDir(context.Background(), 5802, "/opt/seatunnel-2.3.13", "master") {
			t.Fatal("expected wrong role to fail proc inode fallback")
		}
	})
}

func TestParseProcNetTCPListeningInodes(t *testing.T) {
	sample := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:16A9 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 123456 1 0000000000000000 100 0 0 10 0
   1: 0100007F:16A9 0100007F:9C40 01 00000000:00000000 00:00000000 00000000     0        0 222222 1 0000000000000000 100 0 0 10 0
   2: 00000000000000000000000000000000:1F90 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 654321 1 0000000000000000 100 0 0 10 0
`
	inodes5801 := parseProcNetTCPListeningInodes(sample, 5801)
	if len(inodes5801) != 1 {
		t.Fatalf("expected 1 listening inode for 5801, got %v", inodes5801)
	}
	if _, ok := inodes5801["123456"]; !ok {
		t.Fatalf("expected inode 123456 for 5801, got %v", inodes5801)
	}

	inodes8080 := parseProcNetTCPListeningInodes(sample, 8080)
	if len(inodes8080) != 1 {
		t.Fatalf("expected 1 listening inode for 8080, got %v", inodes8080)
	}
	if _, ok := inodes8080["654321"]; !ok {
		t.Fatalf("expected inode 654321 for 8080, got %v", inodes8080)
	}
}

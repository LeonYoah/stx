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

package host

import (
	"testing"
	"time"
)

func TestHostK8sCredentialExpiryStatusLinkage(t *testing.T) {
	past := time.Now().Add(-10 * time.Minute)
	future := time.Now().Add(24 * time.Hour)

	expiredHost := &Host{
		ID:                     15,
		Name:                   "k8s-expired",
		HostType:               HostTypeKubernetes,
		Status:                 HostStatusConnected,
		K8sCredentialExpiresAt: &past,
	}
	if !expiredHost.IsK8sCredentialExpired(time.Now()) {
		t.Fatalf("expected expired k8s host credential to be detected")
	}
	if expiredHost.IsOnline(time.Minute) {
		t.Fatalf("expected expired k8s host not to report online")
	}
	expiredInfo := expiredHost.ToHostInfo(time.Minute, time.Time{})
	if expiredInfo.Status != HostStatusError || expiredInfo.IsOnline {
		t.Fatalf("expected expired k8s host info status=error is_online=false, got status=%s is_online=%v", expiredInfo.Status, expiredInfo.IsOnline)
	}

	validHost := &Host{
		ID:                     14,
		Name:                   "k8s-valid",
		HostType:               HostTypeKubernetes,
		Status:                 HostStatusConnected,
		K8sCredentialExpiresAt: &future,
	}
	if validHost.IsK8sCredentialExpired(time.Now()) {
		t.Fatalf("expected future k8s host credential not to be expired")
	}
	if !validHost.IsOnline(time.Minute) {
		t.Fatalf("expected valid k8s host to report online")
	}
	validInfo := validHost.ToHostInfo(time.Minute, time.Time{})
	if validInfo.Status != HostStatusConnected || !validInfo.IsOnline {
		t.Fatalf("expected valid k8s host info status=connected is_online=true, got status=%s is_online=%v", validInfo.Status, validInfo.IsOnline)
	}
	if validInfo.K8sCredentialWarning != "critical" {
		t.Fatalf("expected 24h credential expiry to be critical, got %q", validInfo.K8sCredentialWarning)
	}

	noExpiryHost := &Host{
		ID:       16,
		Name:     "k8s-no-expiry",
		HostType: HostTypeKubernetes,
		Status:   HostStatusConnected,
	}
	noExpiryInfo := noExpiryHost.ToHostInfo(time.Minute, time.Time{})
	if noExpiryInfo.Status != HostStatusConnected || !noExpiryInfo.IsOnline {
		t.Fatalf("expected k8s host without expiry to remain connected, got status=%s is_online=%v", noExpiryInfo.Status, noExpiryInfo.IsOnline)
	}
	if noExpiryInfo.K8sCredentialWarning != "" {
		t.Fatalf("expected no credential warning without expiry, got %q", noExpiryInfo.K8sCredentialWarning)
	}
	warningAt := time.Now().Add(15 * 24 * time.Hour)
	warningHost := &Host{ID: 17, Name: "k8s-warning", HostType: HostTypeKubernetes, Status: HostStatusConnected, K8sCredentialExpiresAt: &warningAt}
	if got := warningHost.ToHostInfo(time.Minute, time.Time{}).K8sCredentialWarning; got != "warning" {
		t.Fatalf("expected 15d credential expiry warning, got %q", got)
	}
}

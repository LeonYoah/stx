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

func TestHostIsOnlineWithSince_Kubernetes(t *testing.T) {
	now := time.Now()
	timeout := 30 * time.Second

	cases := []struct {
		name   string
		host   *Host
		since  time.Time
		expect bool
	}{
		{
			name:   "nil host",
			host:   nil,
			since:  now,
			expect: false,
		},
		{
			name: "connected kubernetes host without heartbeat",
			host: &Host{
				HostType: HostTypeKubernetes,
				Status:   HostStatusConnected,
			},
			since:  now,
			expect: true,
		},
		{
			name: "offline kubernetes host",
			host: &Host{
				HostType: HostTypeKubernetes,
				Status:   HostStatusOffline,
			},
			since:  now,
			expect: false,
		},
		{
			name: "pending kubernetes host",
			host: &Host{
				HostType: HostTypeKubernetes,
				Status:   HostStatusPending,
			},
			since:  time.Time{},
			expect: false,
		},
		{
			name: "error kubernetes host",
			host: &Host{
				HostType: HostTypeKubernetes,
				Status:   HostStatusError,
			},
			since:  time.Time{},
			expect: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.host.IsOnlineWithSince(timeout, tc.since); got != tc.expect {
				t.Fatalf("IsOnlineWithSince() = %v, want %v", got, tc.expect)
			}
			if got := tc.host.IsOnline(timeout); got != tc.expect {
				t.Fatalf("IsOnline() = %v, want %v", got, tc.expect)
			}
		})
	}
}

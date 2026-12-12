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

package seatunnel

import "testing"

func TestNormalizeS3ABucket(t *testing.T) {
	cases := map[string]string{
		"seatunnel-checkpoint":       "s3a://seatunnel-checkpoint",
		" s3a://seatunnel-checkpoint/ ": "s3a://seatunnel-checkpoint",
		"s3://seatunnel-checkpoint":  "s3a://seatunnel-checkpoint",
		"s3n://seatunnel-checkpoint": "s3a://seatunnel-checkpoint",
		"":                           "",
	}
	for input, expected := range cases {
		if got := NormalizeS3ABucket(input); got != expected {
			t.Fatalf("NormalizeS3ABucket(%q) = %q, want %q", input, got, expected)
		}
	}
}

func TestS3AEndpointPartsAcceptsLegacyHostPort(t *testing.T) {
	host, secure, err := S3AEndpointParts("172.18.0.1:39100", nil)
	if err != nil {
		t.Fatalf("S3AEndpointParts returned error: %v", err)
	}
	if host != "172.18.0.1:39100" || !secure {
		t.Fatalf("unexpected endpoint parts: host=%q secure=%t", host, secure)
	}
}

func TestS3AEndpointPartsUsesHTTPScheme(t *testing.T) {
	host, secure, err := S3AEndpointParts("http://172.18.0.1:39100/", nil)
	if err != nil {
		t.Fatalf("S3AEndpointParts returned error: %v", err)
	}
	if host != "172.18.0.1:39100" || secure {
		t.Fatalf("unexpected endpoint parts: host=%q secure=%t", host, secure)
	}
}

func TestResolveS3APathStyleAccess(t *testing.T) {
	cases := []struct {
		endpoint string
		expected bool
	}{
		{"", false},
		{"s3.us-east-1.amazonaws.com", false},
		{"https://s3.us-east-1.amazonaws.com", false},
		{"172.18.0.1:39100", true},
		{"http://minio.local:9000", true},
	}
	for _, tc := range cases {
		if got := ResolveS3APathStyleAccess(tc.endpoint, nil); got != tc.expected {
			t.Fatalf("ResolveS3APathStyleAccess(%q) = %t, want %t", tc.endpoint, got, tc.expected)
		}
	}
	override := false
	if got := ResolveS3APathStyleAccess("http://minio.local:9000", &override); got {
		t.Fatalf("explicit virtual-hosted override was not honored")
	}
}

func TestApplyS3AStorageConfig(t *testing.T) {
	values := map[string]string{}
	ApplyS3AStorageConfig(values, "http://172.18.0.1:39100/", "seatunnel-checkpoint", nil, nil)
	if values["s3.bucket"] != "s3a://seatunnel-checkpoint" {
		t.Fatalf("bucket was not normalized: %+v", values)
	}
	if values["fs.s3a.endpoint"] != "http://172.18.0.1:39100" {
		t.Fatalf("endpoint was not normalized: %+v", values)
	}
	if values["fs.s3a.connection.ssl.enabled"] != "false" {
		t.Fatalf("ssl flag mismatch: %+v", values)
	}
	if values["fs.s3a.path.style.access"] != "true" {
		t.Fatalf("path style flag mismatch: %+v", values)
	}
}

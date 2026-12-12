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

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

func NormalizeS3ABucket(bucket string) string {
	trimmed := strings.TrimSpace(bucket)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	for _, scheme := range []string{"s3a://", "s3://", "s3n://"} {
		if strings.HasPrefix(lower, scheme) {
			trimmed = strings.TrimSpace(trimmed[len(scheme):])
			break
		}
	}
	trimmed = strings.Trim(trimmed, "/")
	if trimmed == "" {
		return ""
	}
	return "s3a://" + trimmed
}

func ResolveS3ASSLEnabled(endpoint string, override *bool) bool {
	if override != nil {
		return *override
	}
	lower := strings.ToLower(strings.TrimSpace(endpoint))
	return !strings.HasPrefix(lower, "http://")
}

func ResolveS3APathStyleAccess(endpoint string, override *bool) bool {
	if override != nil {
		return *override
	}
	host, _, err := S3AEndpointParts(endpoint, nil)
	if err != nil {
		host = strings.TrimSpace(endpoint)
	}
	host = stripEndpointHostPort(host)
	if host == "" || strings.HasSuffix(strings.ToLower(host), ".amazonaws.com") || strings.EqualFold(host, "amazonaws.com") {
		return false
	}
	return true
}

func ApplyS3AStorageConfig(values map[string]string, endpoint, bucket string, pathStyleAccess, sslEnabled *bool) {
	if values == nil {
		return
	}
	normalizedBucket := NormalizeS3ABucket(bucket)
	if normalizedBucket != "" {
		values["s3.bucket"] = normalizedBucket
	}
	normalizedEndpoint := strings.TrimSuffix(strings.TrimSpace(endpoint), "/")
	if normalizedEndpoint != "" {
		values["fs.s3a.endpoint"] = normalizedEndpoint
	}
	values["fs.s3a.connection.ssl.enabled"] = strconv.FormatBool(ResolveS3ASSLEnabled(normalizedEndpoint, sslEnabled))
	values["fs.s3a.path.style.access"] = strconv.FormatBool(ResolveS3APathStyleAccess(normalizedEndpoint, pathStyleAccess))
}

func S3AEndpointParts(endpoint string, sslEnabled *bool) (string, bool, error) {
	trimmed := strings.TrimSuffix(strings.TrimSpace(endpoint), "/")
	if trimmed == "" {
		return "", ResolveS3ASSLEnabled(endpoint, sslEnabled), fmt.Errorf("s3 endpoint is empty")
	}
	candidate := trimmed
	if !strings.Contains(candidate, "://") {
		scheme := "https"
		if !ResolveS3ASSLEnabled(candidate, sslEnabled) {
			scheme = "http"
		}
		candidate = scheme + "://" + candidate
	}
	parsed, err := url.Parse(candidate)
	if err != nil {
		return "", false, err
	}
	if parsed.Host == "" {
		return "", false, fmt.Errorf("s3 endpoint host is empty")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", false, fmt.Errorf("s3 endpoint scheme must be http or https")
	}
	secure := parsed.Scheme == "https"
	if sslEnabled != nil {
		secure = *sslEnabled
	}
	return parsed.Host, secure, nil
}

func stripEndpointHostPort(hostport string) string {
	trimmed := strings.TrimSpace(hostport)
	if trimmed == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		return strings.Trim(host, "[]")
	}
	if strings.Count(trimmed, ":") == 1 {
		parts := strings.SplitN(trimmed, ":", 2)
		return strings.Trim(parts[0], "[]")
	}
	return strings.Trim(trimmed, "[]")
}

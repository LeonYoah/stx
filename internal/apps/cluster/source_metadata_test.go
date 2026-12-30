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
package cluster

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestReadMetadataS3(t *testing.T) {
	target := CheckpointMetadataTarget{EngineJobID: "9007199254740993", PipelineID: 2, CheckpointID: "11"}
	for _, tc := range []struct{ namespace, prefix, reason string }{
		{"/seatunnel/checkpoint/", "seatunnel/checkpoint/", ""},
		{"/", "", ""},
		{"s3a://test-bucket/ck", "ck/", ""},
		{"s3://test-bucket/", "", ""},
		{"s3a://other-bucket/ck", "", "identity_mismatch"},
		{"/duplicate", "duplicate/", "ambiguous_file"},
		{"/missing", "missing/", "file_missing"},
	} {
		t.Run(tc.namespace, func(t *testing.T) {
			prefix := tc.prefix + target.EngineJobID + "/"
			key := prefix + "100-10-2-11.ser"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.reason == "identity_mismatch" {
					t.Error("unexpected cross-bucket request")
					w.WriteHeader(403)
					return
				}
				query := r.URL.Query()
				switch {
				case query.Has("location"):
					fmt.Fprint(w, `<LocationConstraint>us-east-1</LocationConstraint>`)
				case query.Has("prefix"):
					if query.Get("prefix") != prefix {
						t.Errorf("unexpected prefix %q", query.Get("prefix"))
					}
					fmt.Fprint(w, `<ListBucketResult><IsTruncated>false</IsTruncated>`)
					files := []string{"100-10-2-1.ser", "100-10-1-11.ser", "100-10-2-11.ser.tmp"}
					if tc.reason != "file_missing" {
						files = append(files, "100-10-2-11.ser")
					}
					if tc.reason == "ambiguous_file" {
						files = append(files, "101-10-2-11.ser")
					}
					for _, file := range files {
						fmt.Fprintf(w, `<Contents><Key>%s%s</Key><Size>2</Size></Contents>`, prefix, file)
					}
					fmt.Fprint(w, `</ListBucketResult>`)
				case r.URL.Path == "/test-bucket/"+key && tc.reason == "":
					w.Header().Set("Last-Modified", time.Unix(1, 0).UTC().Format(http.TimeFormat))
					w.Header().Set("Content-Length", "2")
					if r.Method == http.MethodGet {
						fmt.Fprint(w, "ck")
					}
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer srv.Close()
			pathStyle := true
			cfg := &runtimeStorageResolvedConfig{Namespace: tc.namespace, Endpoint: srv.URL, Bucket: "s3a://test-bucket", AccessKey: "fixture", SecretKey: "fixture", S3PathStyleAccess: &pathStyle}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			body, reason := readMetadataS3(ctx, cfg, target)
			if reason != tc.reason || reason == "" && string(body) != "ck" || reason != "" && len(body) != 0 {
				t.Fatalf("reason=%q, size=%d", reason, len(body))
			}
		})
	}
}

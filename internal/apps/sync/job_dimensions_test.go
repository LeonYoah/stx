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

package sync

import "testing"

func TestJobDisplayNameFallbackOrder(t *testing.T) {
	cases := []struct {
		name string
		job  *JobInstance
		want string
	}{
		{name: "submit", job: &JobInstance{ID: 1, EngineJobID: "engine-1", TaskName: "task", SubmitSpec: JSONMap{"job_name": "submit"}, ResultPreview: JSONMap{"job_name": "preview"}}, want: "submit"},
		{name: "preview", job: &JobInstance{ID: 2, EngineJobID: "engine-2", TaskName: "task", ResultPreview: JSONMap{"job_name": "preview"}}, want: "preview"},
		{name: "task", job: &JobInstance{ID: 3, EngineJobID: "engine-3", TaskName: "task"}, want: "task"},
		{name: "engine", job: &JobInstance{ID: 4, EngineJobID: "engine-4"}, want: "engine-4"},
		{name: "id", job: &JobInstance{ID: 5}, want: "#5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := jobDisplayName(tc.job); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

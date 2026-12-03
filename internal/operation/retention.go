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
package operation

func retentionOperationSpecs() []OperationSpec {
	return []OperationSpec{
		{
			ID: "admin.retention.get", CommandPath: []string{"admin", "retention", "get"}, Summary: "Get data retention settings",
			GeneratedCLI: true, Method: "GET", Route: "/api/v1/admin/retention-settings", Mode: ModeNormal,
			AuthRequired: true, AdminOnly: true, Risk: RiskR0, Revision: 1, SupportsPick: true,
			Example:       "stx admin retention get",
			OutputExample: `{"api_version":"v1","operation_id":"admin.retention.get","request_id":"req_example","data":{"default_days":0,"domains":[{"key":"audit_logs","mode":"inherit","days":0,"effective_days":0,"last_deleted":0}]},"result_meta":{"complete":true}}`,
		},
		{
			ID: "admin.retention.set", CommandPath: []string{"admin", "retention", "set"}, Summary: "Update data retention settings",
			GeneratedCLI: true, Method: "PUT", Route: "/api/v1/admin/retention-settings", Mode: ModeNormal,
			AuthRequired: true, AdminOnly: true, Risk: RiskR1, Revision: 1, SupportsPick: true,
			Impact: &ImpactSpec{Level: RiskR1, Message: "修改数据保留设置会改变后续自动清理的范围；超过保留天数的历史记录会被永久删除。"},
			Input: []InputSpec{
				{Name: "request", Location: InputBody, Required: true, Description: "Request payload: {default_days, domains:[{key, mode: inherit|custom|never, days}]}"},
				{Name: "Idempotency-Key", Location: InputHeader, Required: true, Description: "Stable retry key for write operations"},
				{Name: "X-STX-Confirm", Location: InputHeader, Required: true, Description: "Explicit confirmation of the operation impact"},
			},
			Example:       "stx admin retention set --request-file retention.json --confirm",
			OutputExample: `{"api_version":"v1","operation_id":"admin.retention.set","request_id":"req_example","data":{"default_days":30,"domains":[]},"result_meta":{"complete":true}}`,
		},
	}
}

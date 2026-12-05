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

package httpx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
)

func zhCtx() context.Context {
	return locale.WithLocale(context.Background(), locale.ZH)
}

func enCtx() context.Context {
	return locale.WithLocale(context.Background(), locale.EN)
}

func bindJSONError(t *testing.T, body string, dst any) error {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	return c.ShouldBindJSON(dst)
}

func bindQueryError(t *testing.T, query string, dst any) error {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/test?"+query, nil)
	return c.ShouldBindQuery(dst)
}

func TestFormatBindError_NilAndEOF(t *testing.T) {
	if got := FormatBindError(zhCtx(), nil); got != "" {
		t.Fatalf("expected empty string for nil error, got %q", got)
	}

	if got := FormatBindError(zhCtx(), io.EOF); got != "请求体不能为空" {
		t.Fatalf("zh EOF got %q", got)
	}
	if got := FormatBindError(enCtx(), io.EOF); got != "Request body is required" {
		t.Fatalf("en EOF got %q", got)
	}
	if got := FormatBindError(zhCtx(), io.ErrUnexpectedEOF); got != "请求体不完整或 JSON 格式错误" {
		t.Fatalf("zh unexpected EOF got %q", got)
	}
	if got := FormatBindError(enCtx(), io.ErrUnexpectedEOF); got != "Request body is incomplete or malformed JSON" {
		t.Fatalf("en unexpected EOF got %q", got)
	}

	var req struct {
		Name string `json:"name" binding:"required"`
	}
	err := bindJSONError(t, "", &req)
	if err == nil {
		t.Fatal("expected EOF bind error")
	}
	if got := FormatBindError(zhCtx(), err); got != "请求体不能为空" {
		t.Fatalf("zh empty body got %q", got)
	}
	if got := FormatBindError(enCtx(), err); got != "Request body is required" {
		t.Fatalf("en empty body got %q", got)
	}

	err = bindJSONError(t, `{`, &req)
	if err == nil {
		t.Fatal("expected unexpected EOF bind error")
	}
	if got := FormatBindError(zhCtx(), err); got != "请求体不完整或 JSON 格式错误" {
		t.Fatalf("zh truncated body got %q", got)
	}
	if got := FormatBindError(enCtx(), err); got != "Request body is incomplete or malformed JSON" {
		t.Fatalf("en truncated body got %q", got)
	}
}

func TestFormatBindError_JSONSyntaxError(t *testing.T) {
	var req struct {
		Name string `json:"name"`
	}
	err := bindJSONError(t, `{"name": }`, &req)
	if err == nil {
		t.Fatal("expected syntax error")
	}

	zh := FormatBindError(zhCtx(), err)
	if !strings.Contains(zh, "JSON 语法错误") || !strings.Contains(zh, "10") {
		t.Fatalf("unexpected zh syntax error: %q", zh)
	}

	en := FormatBindError(enCtx(), err)
	if !strings.Contains(en, "Invalid JSON syntax") || !strings.Contains(en, "10") {
		t.Fatalf("unexpected en syntax error: %q", en)
	}
}

func TestFormatBindError_UnmarshalTypeError(t *testing.T) {
	type secretClusterPayload struct {
		ClusterID uint     `json:"cluster_id"`
		Enabled   bool     `json:"enabled"`
		Tags      []string `json:"tags"`
	}

	var req secretClusterPayload
	err := bindJSONError(t, `{"cluster_id": "abc"}`, &req)
	if err == nil {
		t.Fatal("expected type error")
	}
	zh := FormatBindError(zhCtx(), err)
	if !strings.Contains(zh, "cluster_id") || !strings.Contains(zh, "非负整数") {
		t.Fatalf("unexpected zh type error: %q", zh)
	}
	if strings.Contains(zh, "secretClusterPayload") {
		t.Fatalf("internal struct name leaked in zh: %q", zh)
	}
	en := FormatBindError(enCtx(), err)
	if !strings.Contains(en, "cluster_id") || !strings.Contains(en, "non-negative integer") {
		t.Fatalf("unexpected en type error: %q", en)
	}
	if strings.Contains(en, "secretClusterPayload") {
		t.Fatalf("internal struct name leaked in en: %q", en)
	}

	var reqBool secretClusterPayload
	errBool := bindJSONError(t, `{"enabled": 123}`, &reqBool)
	if got := FormatBindError(zhCtx(), errBool); !strings.Contains(got, "enabled") || !strings.Contains(got, "布尔值") {
		t.Fatalf("unexpected zh bool type error: %q", got)
	}
	if got := FormatBindError(enCtx(), errBool); !strings.Contains(got, "enabled") || !strings.Contains(got, "boolean") {
		t.Fatalf("unexpected en bool type error: %q", got)
	}

	var reqTop secretClusterPayload
	errTop := bindJSONError(t, `[]`, &reqTop)
	if got := FormatBindError(zhCtx(), errTop); !strings.Contains(got, "请求体类型错误") || !strings.Contains(got, "对象") {
		t.Fatalf("unexpected zh top-level type error: %q", got)
	}
	if got := FormatBindError(enCtx(), errTop); !strings.Contains(got, "Invalid request body type") || !strings.Contains(got, "object") {
		t.Fatalf("unexpected en top-level type error: %q", got)
	}
}

func TestFormatBindError_ValidationErrors(t *testing.T) {
	type validationReq struct {
		Username string `json:"username" binding:"required,min=3,max=10"`
		Language string `json:"language" binding:"omitempty,oneof=zh en"`
		Email    string `json:"email" binding:"omitempty,email"`
		Website  string `json:"website" binding:"omitempty,url"`
		NodeIP   string `json:"node_ip" binding:"omitempty,ip"`
		Host     string `json:"host" binding:"omitempty,hostname"`
		Code     string `json:"code" binding:"omitempty,len=4"`
		Port     int    `json:"port" binding:"omitempty,gte=1024,lte=65535"`
		Ratio    int    `json:"ratio" binding:"omitempty,gt=0,lt=100"`
		HostIDs  []uint `json:"host_ids" binding:"omitempty,min=2"`
	}

	tests := []struct {
		name   string
		body   string
		wantZH []string
		wantEN []string
	}{
		{
			name:   "required",
			body:   `{}`,
			wantZH: []string{"字段 username 不能为空"},
			wantEN: []string{"Field username is required"},
		},
		{
			name:   "min string",
			body:   `{"username":"ab"}`,
			wantZH: []string{"username", "不能少于 3 个字符"},
			wantEN: []string{"username", "at least 3 characters"},
		},
		{
			name:   "max string",
			body:   `{"username":"abcdefghijk"}`,
			wantZH: []string{"username", "不能超过 10 个字符"},
			wantEN: []string{"username", "at most 10 characters"},
		},
		{
			name:   "oneof",
			body:   `{"username":"alice","language":"jp"}`,
			wantZH: []string{"language", "zh, en"},
			wantEN: []string{"language", "must be one of: zh, en"},
		},
		{
			name:   "email",
			body:   `{"username":"alice","email":"not-an-email"}`,
			wantZH: []string{"email", "邮箱格式不正确"},
			wantEN: []string{"email", "valid email address"},
		},
		{
			name:   "url",
			body:   `{"username":"alice","website":"not-a-url"}`,
			wantZH: []string{"website", "URL 格式不正确"},
			wantEN: []string{"website", "valid URL"},
		},
		{
			name:   "ip",
			body:   `{"username":"alice","node_ip":"999.999.999.999"}`,
			wantZH: []string{"node_ip", "IP 地址格式不正确"},
			wantEN: []string{"node_ip", "valid IP address"},
		},
		{
			name:   "hostname",
			body:   `{"username":"alice","host":"bad host!"}`,
			wantZH: []string{"host", "主机名格式不正确"},
			wantEN: []string{"host", "valid hostname"},
		},
		{
			name:   "len string",
			body:   `{"username":"alice","code":"12"}`,
			wantZH: []string{"code", "长度必须为 4 个字符"},
			wantEN: []string{"code", "4 characters long"},
		},
		{
			name:   "gte numeric",
			body:   `{"username":"alice","port":80}`,
			wantZH: []string{"port", "不能小于 1024"},
			wantEN: []string{"port", "greater than or equal to 1024"},
		},
		{
			name:   "lte numeric",
			body:   `{"username":"alice","port":70000}`,
			wantZH: []string{"port", "不能大于 65535"},
			wantEN: []string{"port", "less than or equal to 65535"},
		},
		{
			name:   "gt numeric",
			body:   `{"username":"alice","ratio":-1}`,
			wantZH: []string{"ratio", "必须大于 0"},
			wantEN: []string{"ratio", "greater than 0"},
		},
		{
			name:   "lt numeric",
			body:   `{"username":"alice","ratio":100}`,
			wantZH: []string{"ratio", "必须小于 100"},
			wantEN: []string{"ratio", "less than 100"},
		},
		{
			name:   "min slice",
			body:   `{"username":"alice","host_ids":[1]}`,
			wantZH: []string{"host_ids", "至少包含 2 项"},
			wantEN: []string{"host_ids", "at least 2 items"},
		},
		{
			name:   "multi-field",
			body:   `{"language":"fr","email":"bad"}`,
			wantZH: []string{"username", "language", "email", "；"},
			wantEN: []string{"username", "language", "email", "; "},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var req validationReq
			err := bindJSONError(t, tc.body, &req)
			if err == nil {
				t.Fatalf("expected validation error for %s", tc.body)
			}
			zh := FormatBindError(zhCtx(), err)
			if strings.Contains(zh, "Key:") || strings.Contains(zh, "Error:Field validation") || strings.Contains(zh, "validationReq") {
				t.Fatalf("raw gin validator message leaked in zh: %q", zh)
			}
			for _, sub := range tc.wantZH {
				if !strings.Contains(zh, sub) {
					t.Fatalf("zh %q missing %q", zh, sub)
				}
			}
			en := FormatBindError(enCtx(), err)
			if strings.Contains(en, "Key:") || strings.Contains(en, "Error:Field validation") || strings.Contains(en, "validationReq") {
				t.Fatalf("raw gin validator message leaked in en: %q", en)
			}
			for _, sub := range tc.wantEN {
				if !strings.Contains(en, sub) {
					t.Fatalf("en %q missing %q", en, sub)
				}
			}
		})
	}
}

func TestFormatBindError_EmbeddedAndStandaloneValidator(t *testing.T) {
	type EmbeddedBase struct {
		HostID uint `json:"host_id" binding:"required"`
	}
	type OuterRequest struct {
		EmbeddedBase
		PlanFingerprint string `json:"plan_fingerprint" binding:"required"`
	}

	var outer OuterRequest
	err := bindJSONError(t, `{}`, &outer)
	if err == nil {
		t.Fatal("expected validation error")
	}
	zh := FormatBindError(zhCtx(), err)
	if strings.Contains(zh, "EmbeddedBase") || strings.Contains(zh, "OuterRequest") {
		t.Fatalf("internal struct name leaked: %q", zh)
	}
	if !strings.Contains(zh, "字段 host_id 不能为空") || !strings.Contains(zh, "字段 plan_fingerprint 不能为空") {
		t.Fatalf("unexpected embedded error formatting: %q", zh)
	}

	type rawStruct struct {
		HostIDs []uint `validate:"required,min=1"`
		NodeIP  string `validate:"required,ip"`
	}
	rawValidator := validator.New()
	rawErr := rawValidator.Struct(rawStruct{})
	if rawErr == nil {
		t.Fatal("expected raw validator error")
	}
	rawEN := FormatBindError(enCtx(), rawErr)
	if !strings.Contains(rawEN, "Field host_ids is required") || !strings.Contains(rawEN, "Field node_ip is required") {
		t.Fatalf("expected snake_case fallback for raw validator, got %q", rawEN)
	}
}

func TestFormatBindError_NumAndTimeParseErrors(t *testing.T) {
	type queryReq struct {
		Current int       `form:"current"`
		Enabled bool      `form:"enabled"`
		Since   time.Time `form:"since"`
	}

	var qNum queryReq
	errNum := bindQueryError(t, "current=abc", &qNum)
	if errNum == nil {
		t.Fatal("expected num error")
	}
	if got := FormatBindError(zhCtx(), errNum); !strings.Contains(got, "数值参数格式错误") || !strings.Contains(got, `"abc"`) {
		t.Fatalf("unexpected zh num error: %q", got)
	}
	if got := FormatBindError(enCtx(), errNum); !strings.Contains(got, "Invalid numeric parameter") || !strings.Contains(got, `"abc"`) {
		t.Fatalf("unexpected en num error: %q", got)
	}

	var qBool queryReq
	errBool := bindQueryError(t, "enabled=maybe", &qBool)
	if errBool == nil {
		t.Fatal("expected bool error")
	}
	if got := FormatBindError(zhCtx(), errBool); !strings.Contains(got, "布尔参数格式错误") || !strings.Contains(got, `"maybe"`) {
		t.Fatalf("unexpected zh bool error: %q", got)
	}
	if got := FormatBindError(enCtx(), errBool); !strings.Contains(got, "Invalid boolean value") || !strings.Contains(got, `"maybe"`) {
		t.Fatalf("unexpected en bool error: %q", got)
	}

	var qTime queryReq
	errTime := bindQueryError(t, "since=not-a-time", &qTime)
	if errTime == nil {
		t.Fatal("expected time parse error")
	}
	if got := FormatBindError(zhCtx(), errTime); !strings.Contains(got, "时间格式错误") || !strings.Contains(got, `"not-a-time"`) {
		t.Fatalf("unexpected zh time error: %q", got)
	}
	if got := FormatBindError(enCtx(), errTime); !strings.Contains(got, "Invalid time format") || !strings.Contains(got, `"not-a-time"`) {
		t.Fatalf("unexpected en time error: %q", got)
	}
}

func TestFormatBindError_UnknownFallback(t *testing.T) {
	err := errors.New("custom bind failure")
	if got := FormatBindError(zhCtx(), err); got != "请求参数无效: custom bind failure" {
		t.Fatalf("unexpected zh fallback: %q", got)
	}
	if got := FormatBindError(enCtx(), err); got != "Invalid request parameters: custom bind failure" {
		t.Fatalf("unexpected en fallback: %q", got)
	}

	if got := FormatBindError(zhCtx(), errors.New("invalid request")); got != "请求体不能为空" {
		t.Fatalf("unexpected zh nil-body error: %q", got)
	}
	if got := FormatBindError(enCtx(), errors.New("invalid request")); got != "Request body is required" {
		t.Fatalf("unexpected en nil-body error: %q", got)
	}
}

func TestFormatBindError_NestedSliceCamelCaseAndExtraTags(t *testing.T) {
	type entry struct {
		HostID uint   `json:"host_id" binding:"required"`
		Role   string `json:"role" binding:"omitempty,alphanum"`
	}
	type batchReq struct {
		ClusterID uint      `json:"clusterId" binding:"required"`
		Entries   []entry   `json:"entries" binding:"required,dive"`
		Tags      []string  `json:"tags" binding:"omitempty,len=2"`
		Password  string    `json:"password"`
		Confirm   string    `json:"confirm" binding:"omitempty,eqfield=Password"`
		CreatedAt time.Time `json:"created_at"`
	}

	var req batchReq
	err := bindJSONError(t, `{"entries":[{"role":"bad-role!"}],"tags":["a"],"password":"secret","confirm":"other"}`, &req)
	if err == nil {
		t.Fatal("expected validation error")
	}
	zh := FormatBindError(zhCtx(), err)
	for _, want := range []string{
		"字段 clusterId 不能为空",
		"字段 entries[0].host_id 不能为空",
		"字段 entries[0].role 只能包含字母和数字",
		"字段 tags 必须包含 2 项",
		"字段 confirm 未通过 eqfield=Password 校验",
	} {
		if !strings.Contains(zh, want) {
			t.Fatalf("zh %q missing %q", zh, want)
		}
	}
	en := FormatBindError(enCtx(), err)
	for _, want := range []string{
		"Field clusterId is required",
		"Field entries[0].host_id is required",
		"Field entries[0].role must contain only letters and numbers",
		"Field tags must contain 2 items",
		"Field confirm failed validation (eqfield=Password)",
	} {
		if !strings.Contains(en, want) {
			t.Fatalf("en %q missing %q", en, want)
		}
	}

	var sliceReq []entry
	errSlice := bindJSONError(t, `[{}, {"host_id":1}]`, &sliceReq)
	if errSlice == nil {
		t.Fatal("expected slice validation error")
	}
	if got := FormatBindError(zhCtx(), errSlice); !strings.Contains(got, "字段 host_id 不能为空") {
		t.Fatalf("unexpected zh slice error: %q", got)
	}

	var timeReq batchReq
	errTime := bindJSONError(t, `{"clusterId":1,"entries":[],"created_at":"not-rfc3339"}`, &timeReq)
	if errTime == nil {
		t.Fatal("expected time parse error from json")
	}
	if got := FormatBindError(zhCtx(), errTime); !strings.Contains(got, "时间格式错误") {
		t.Fatalf("unexpected zh json time error: %q", got)
	}

	type rangeReq struct {
		Count int8 `form:"count"`
	}
	var qRange rangeReq
	errRange := bindQueryError(t, "count=99999", &qRange)
	if errRange == nil {
		t.Fatal("expected range error")
	}
	if got := FormatBindError(zhCtx(), errRange); !strings.Contains(got, "数值参数超出范围") {
		t.Fatalf("unexpected zh range error: %q", got)
	}
	if got := FormatBindError(enCtx(), errRange); !strings.Contains(got, "Numeric parameter out of range") {
		t.Fatalf("unexpected en range error: %q", got)
	}
}

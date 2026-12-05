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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"
)

func init() {
	if v, ok := binding.Validator.Engine().(*validator.Validate); ok {
		v.RegisterTagNameFunc(resolveStructFieldTagName)
	}
}

func FormatBindError(ctx context.Context, err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return locale.Pick(ctx, "请求体不完整或 JSON 格式错误", "Request body is incomplete or malformed JSON")
	}
	if errors.Is(err, io.EOF) {
		return locale.Pick(ctx, "请求体不能为空", "Request body is required")
	}

	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		if syntaxErr.Offset > 0 {
			return fmt.Sprintf(locale.Pick(ctx, "JSON 语法错误（第 %d 字节）", "Invalid JSON syntax at byte %d"), syntaxErr.Offset)
		}
		return locale.Pick(ctx, "JSON 语法错误", "Invalid JSON syntax")
	}

	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		expected := describeReflectType(ctx, typeErr.Type)
		field := strings.TrimSpace(typeErr.Field)
		if field == "" {
			return fmt.Sprintf(locale.Pick(ctx, "请求体类型错误，期望%s", "Invalid request body type, expected %s"), expected)
		}
		return fmt.Sprintf(locale.Pick(ctx, "字段 %s 类型错误，期望%s", "Invalid type for field %s, expected %s"), field, expected)
	}

	var validationErrs validator.ValidationErrors
	if errors.As(err, &validationErrs) {
		return formatValidationErrors(ctx, validationErrs)
	}

	var sliceErr binding.SliceValidationError
	if errors.As(err, &sliceErr) {
		return formatSliceValidationError(ctx, sliceErr)
	}

	var numErr *strconv.NumError
	if errors.As(err, &numErr) {
		if numErr.Func == "ParseBool" {
			return fmt.Sprintf(locale.Pick(ctx, "布尔参数格式错误: %q", "Invalid boolean value: %q"), numErr.Num)
		}
		if errors.Is(numErr.Err, strconv.ErrRange) {
			return fmt.Sprintf(locale.Pick(ctx, "数值参数超出范围: %q", "Numeric parameter out of range: %q"), numErr.Num)
		}
		return fmt.Sprintf(locale.Pick(ctx, "数值参数格式错误: %q", "Invalid numeric parameter: %q"), numErr.Num)
	}

	var timeErr *time.ParseError
	if errors.As(err, &timeErr) {
		if strings.TrimSpace(timeErr.Value) == "" {
			return locale.Pick(ctx, "时间格式错误", "Invalid time format")
		}
		return fmt.Sprintf(locale.Pick(ctx, "时间格式错误: %q", "Invalid time format: %q"), timeErr.Value)
	}

	msg := strings.TrimSpace(err.Error())
	if msg == "invalid request" {
		return locale.Pick(ctx, "请求体不能为空", "Request body is required")
	}
	if msg == "" {
		return locale.Pick(ctx, "请求参数无效", "Invalid request parameters")
	}
	return fmt.Sprintf(locale.Pick(ctx, "请求参数无效: %s", "Invalid request parameters: %s"), msg)
}

func formatSliceValidationError(ctx context.Context, sliceErr binding.SliceValidationError) string {
	parts := make([]string, 0, len(sliceErr))
	seen := make(map[string]struct{}, len(sliceErr))
	for i, itemErr := range sliceErr {
		if itemErr == nil {
			continue
		}
		formatted := FormatBindError(ctx, itemErr)
		if formatted == "" {
			continue
		}
		if len(sliceErr) > 1 {
			formatted = fmt.Sprintf("[%d] %s", i, formatted)
		}
		if _, exists := seen[formatted]; exists {
			continue
		}
		seen[formatted] = struct{}{}
		parts = append(parts, formatted)
	}
	if len(parts) == 0 {
		return locale.Pick(ctx, "请求参数无效", "Invalid request parameters")
	}
	return strings.Join(parts, locale.Pick(ctx, "；", "; "))
}

func formatValidationErrors(ctx context.Context, validationErrs validator.ValidationErrors) string {
	parts := make([]string, 0, len(validationErrs))
	seen := make(map[string]struct{}, len(validationErrs))
	for _, fe := range validationErrs {
		if fe == nil {
			continue
		}
		msg := formatFieldError(ctx, fe)
		if msg == "" {
			continue
		}
		if _, exists := seen[msg]; exists {
			continue
		}
		seen[msg] = struct{}{}
		parts = append(parts, msg)
	}
	if len(parts) == 0 {
		return locale.Pick(ctx, "请求参数无效", "Invalid request parameters")
	}
	return strings.Join(parts, locale.Pick(ctx, "；", "; "))
}

func formatFieldError(ctx context.Context, fe validator.FieldError) string {
	field := formatValidationFieldName(fe)
	if field == "" {
		field = locale.Pick(ctx, "参数", "parameter")
	}
	kind := unwrappedKind(fe)
	param := strings.TrimSpace(fe.Param())

	tag := fe.Tag()
	if msg, ok := formatFieldErrorByTag(ctx, field, kind, tag, param); ok {
		return msg
	}
	actualTag := fe.ActualTag()
	if actualTag != "" && actualTag != tag {
		if msg, ok := formatFieldErrorByTag(ctx, field, kind, actualTag, param); ok {
			return msg
		}
	}
	if param != "" {
		return fmt.Sprintf(locale.Pick(ctx, "字段 %s 未通过 %s=%s 校验", "Field %s failed validation (%s=%s)"), field, tag, param)
	}
	return fmt.Sprintf(locale.Pick(ctx, "字段 %s 格式或取值无效（%s）", "Field %s failed validation (%s)"), field, tag)
}

func formatFieldErrorByTag(ctx context.Context, field string, kind reflect.Kind, tag, param string) (string, bool) {
	switch tag {
	case "required", "required_if", "required_unless", "required_with", "required_without", "required_with_all", "required_without_all":
		return fmt.Sprintf(locale.Pick(ctx, "字段 %s 不能为空", "Field %s is required"), field), true
	case "min":
		return formatBoundError(ctx, field, kind, param,
			"字段 %s 长度不能少于 %s 个字符", "Field %s must be at least %s characters",
			"字段 %s 至少包含 %s 项", "Field %s must contain at least %s items",
			"字段 %s 不能小于 %s", "Field %s must be at least %s",
		), true
	case "max":
		return formatBoundError(ctx, field, kind, param,
			"字段 %s 长度不能超过 %s 个字符", "Field %s must be at most %s characters",
			"字段 %s 最多包含 %s 项", "Field %s must contain at most %s items",
			"字段 %s 不能大于 %s", "Field %s must be at most %s",
		), true
	case "len":
		return formatBoundError(ctx, field, kind, param,
			"字段 %s 长度必须为 %s 个字符", "Field %s must be %s characters long",
			"字段 %s 必须包含 %s 项", "Field %s must contain %s items",
			"字段 %s 必须等于 %s", "Field %s must equal %s",
		), true
	case "gte":
		return formatBoundError(ctx, field, kind, param,
			"字段 %s 长度不能少于 %s 个字符", "Field %s must be at least %s characters",
			"字段 %s 至少包含 %s 项", "Field %s must contain at least %s items",
			"字段 %s 不能小于 %s", "Field %s must be greater than or equal to %s",
		), true
	case "lte":
		return formatBoundError(ctx, field, kind, param,
			"字段 %s 长度不能超过 %s 个字符", "Field %s must be at most %s characters",
			"字段 %s 最多包含 %s 项", "Field %s must contain at most %s items",
			"字段 %s 不能大于 %s", "Field %s must be less than or equal to %s",
		), true
	case "gt":
		return formatBoundError(ctx, field, kind, param,
			"字段 %s 长度必须大于 %s 个字符", "Field %s must be longer than %s characters",
			"字段 %s 必须超过 %s 项", "Field %s must contain more than %s items",
			"字段 %s 必须大于 %s", "Field %s must be greater than %s",
		), true
	case "lt":
		return formatBoundError(ctx, field, kind, param,
			"字段 %s 长度必须少于 %s 个字符", "Field %s must be shorter than %s characters",
			"字段 %s 必须少于 %s 项", "Field %s must contain fewer than %s items",
			"字段 %s 必须小于 %s", "Field %s must be less than %s",
		), true
	case "oneof":
		options := formatOneOfOptions(param)
		return fmt.Sprintf(locale.Pick(ctx, "字段 %s 取值无效，可选值: %s", "Field %s must be one of: %s"), field, options), true
	case "email":
		return fmt.Sprintf(locale.Pick(ctx, "字段 %s 邮箱格式不正确", "Field %s must be a valid email address"), field), true
	case "url", "http_url", "uri":
		return fmt.Sprintf(locale.Pick(ctx, "字段 %s URL 格式不正确", "Field %s must be a valid URL"), field), true
	case "ip":
		return fmt.Sprintf(locale.Pick(ctx, "字段 %s IP 地址格式不正确", "Field %s must be a valid IP address"), field), true
	case "ipv4":
		return fmt.Sprintf(locale.Pick(ctx, "字段 %s IPv4 地址格式不正确", "Field %s must be a valid IPv4 address"), field), true
	case "ipv6":
		return fmt.Sprintf(locale.Pick(ctx, "字段 %s IPv6 地址格式不正确", "Field %s must be a valid IPv6 address"), field), true
	case "hostname", "hostname_rfc1123", "fqdn":
		return fmt.Sprintf(locale.Pick(ctx, "字段 %s 主机名格式不正确", "Field %s must be a valid hostname"), field), true
	case "uuid", "uuid3", "uuid4", "uuid5":
		return fmt.Sprintf(locale.Pick(ctx, "字段 %s UUID 格式不正确", "Field %s must be a valid UUID"), field), true
	case "numeric", "number":
		return fmt.Sprintf(locale.Pick(ctx, "字段 %s 必须为数字", "Field %s must be numeric"), field), true
	case "alpha":
		return fmt.Sprintf(locale.Pick(ctx, "字段 %s 只能包含字母", "Field %s must contain only letters"), field), true
	case "alphanum":
		return fmt.Sprintf(locale.Pick(ctx, "字段 %s 只能包含字母和数字", "Field %s must contain only letters and numbers"), field), true
	default:
		return "", false
	}
}

func formatBoundError(ctx context.Context, field string, kind reflect.Kind, param, strZH, strEN, colZH, colEN, numZH, numEN string) string {
	switch kind {
	case reflect.String:
		return fmt.Sprintf(locale.Pick(ctx, strZH, strEN), field, param)
	case reflect.Slice, reflect.Array, reflect.Map:
		return fmt.Sprintf(locale.Pick(ctx, colZH, colEN), field, param)
	default:
		return fmt.Sprintf(locale.Pick(ctx, numZH, numEN), field, param)
	}
}

func formatOneOfOptions(param string) string {
	if strings.Contains(param, "'") {
		return param
	}
	fields := strings.Fields(param)
	if len(fields) == 0 {
		return param
	}
	return strings.Join(fields, ", ")
}

func unwrappedKind(fe validator.FieldError) reflect.Kind {
	t := fe.Type()
	for t != nil && t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t != nil {
		return t.Kind()
	}
	return fe.Kind()
}

func describeReflectType(ctx context.Context, t reflect.Type) string {
	if t == nil {
		return locale.Pick(ctx, "有效值", "a valid value")
	}
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t == reflect.TypeOf(time.Time{}) {
		return locale.Pick(ctx, "时间格式", "a valid time string")
	}
	switch t.Kind() {
	case reflect.Bool:
		return locale.Pick(ctx, "布尔值", "boolean")
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return locale.Pick(ctx, "整数", "integer")
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return locale.Pick(ctx, "非负整数", "non-negative integer")
	case reflect.Float32, reflect.Float64:
		return locale.Pick(ctx, "数值", "number")
	case reflect.String:
		return locale.Pick(ctx, "字符串", "string")
	case reflect.Slice, reflect.Array:
		return locale.Pick(ctx, "数组", "array")
	case reflect.Map, reflect.Struct:
		return locale.Pick(ctx, "对象", "object")
	default:
		return locale.Pick(ctx, "有效值", "a valid value")
	}
}

func resolveStructFieldTagName(fld reflect.StructField) string {
	for _, key := range []string{"json", "form", "uri"} {
		if tag := fld.Tag.Get(key); tag != "" {
			name, _, _ := strings.Cut(tag, ",")
			if name != "" && name != "-" {
				return name
			}
		}
	}
	if fld.Anonymous {
		return ""
	}
	return toSnakeCase(fld.Name)
}

func formatValidationFieldName(fe validator.FieldError) string {
	ns := fe.Namespace()
	structNS := fe.StructNamespace()
	if dot := strings.IndexByte(ns, '.'); dot >= 0 {
		nsParts := strings.Split(ns, ".")
		structParts := strings.Split(structNS, ".")
		if ns == structNS {
			normalized := make([]string, 0, len(nsParts)-1)
			for _, part := range nsParts[1:] {
				normalized = append(normalized, snakeCaseSegment(part))
			}
			return strings.Join(normalized, ".")
		}
		if len(nsParts) == len(structParts) {
			filtered := make([]string, 0, len(nsParts)-1)
			for i := 1; i < len(nsParts); i++ {
				seg := nsParts[i]
				if i < len(nsParts)-1 && seg == structParts[i] && len(seg) > 0 && seg[0] >= 'A' && seg[0] <= 'Z' {
					continue
				}
				filtered = append(filtered, seg)
			}
			if len(filtered) > 0 {
				return strings.Join(filtered, ".")
			}
		}
		return ns[dot+1:]
	}

	name := fe.Field()
	if name == "" {
		name = fe.StructField()
	}
	if name == fe.StructField() {
		return snakeCaseSegment(name)
	}
	return name
}

func snakeCaseSegment(seg string) string {
	if idx := strings.IndexByte(seg, '['); idx >= 0 {
		return toSnakeCase(seg[:idx]) + seg[idx:]
	}
	return toSnakeCase(seg)
}

func toSnakeCase(s string) string {
	if s == "" {
		return ""
	}
	runes := []rune(s)
	var b strings.Builder
	b.Grow(len(s) + 4)
	for i, r := range runes {
		if unicode.IsUpper(r) {
			if i > 0 {
				prev := runes[i-1]
				if unicode.IsLower(prev) || unicode.IsDigit(prev) {
					b.WriteByte('_')
				} else if unicode.IsUpper(prev) && i+1 < len(runes) && unicode.IsLower(runes[i+1]) {
					isPluralS := runes[i+1] == 's' && (i+2 == len(runes) || !unicode.IsLetter(runes[i+2]))
					if !isPluralS {
						b.WriteByte('_')
					}
				}
			}
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

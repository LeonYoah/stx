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

package audit

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
)

const redactedValue = "******"

var (
	sensitiveKeySuffixes = []string{
		"password", "passwd", "pwd", "secret", "token", "credential", "credentials",
		"authorization", "cookie", "private_key", "api_key", "apikey", "access_key", "accesskey",
		"secret_key", "secretkey", "passphrase", "password_value", "secret_value", "token_value",
		"credential_value", "access_key_id", "secret_access_key", "client_secret",
	}
	assignmentPattern             = regexp.MustCompile(`(?m)(^|[\s,;{(]|-D|--)(["']?)([A-Za-z_][A-Za-z0-9_.-]*)(["']?)([ \t]*[:=][ \t]*)("[^"\\]*(?:\\.[^"\\]*)*"|'[^'\\]*(?:\\.[^'\\]*)*'|\{\{[^{}]*\}\}|\$\{[^{}]*\}|[^\s,;}\]"']+)`)
	tripleQuotedAssignmentPattern = regexp.MustCompile(`(?ms)(["']?)([A-Za-z_][A-Za-z0-9_.-]*)(["']?)([ \t]*[:=][ \t]*)"""[\s\S]*?"""`)
	camelBoundary                 = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	urlUserinfoPattern            = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://[^\s/@:'"<>]+:)[^\s/@'"<>]+(@)`)
	urlQueryPattern               = regexp.MustCompile(`([?&])([A-Za-z_][A-Za-z0-9_.-]*)(=)([^&#\s'"<>]+)`)
	blockScalarPattern            = regexp.MustCompile(`^([ \t]*)([A-Za-z_][A-Za-z0-9_.-]*)([ \t]*[:=][ \t]*)([|>][-+]?)`)
)

func IsVariablePlaceholder(value string) bool {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) >= 2 && ((trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"') || (trimmed[0] == '\'' && trimmed[len(trimmed)-1] == '\'')) {
		trimmed = strings.TrimSpace(trimmed[1 : len(trimmed)-1])
	}
	return (strings.HasPrefix(trimmed, "{{") && strings.HasSuffix(trimmed, "}}")) ||
		(strings.HasPrefix(trimmed, "${") && strings.HasSuffix(trimmed, "}"))
}

func RedactDetails(details AuditDetails) AuditDetails {
	if details == nil {
		return nil
	}
	redacted, ok := redactValue(details).(map[string]any)
	if !ok {
		return AuditDetails{}
	}
	return AuditDetails(redacted)
}

func RedactParameters(parameters CommandParameters) CommandParameters {
	if parameters == nil {
		return nil
	}
	redacted, ok := redactValue(parameters).(map[string]any)
	if !ok {
		return CommandParameters{}
	}
	return CommandParameters(redacted)
}

func RedactText(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return value
	}
	var decoded any
	if json.Unmarshal([]byte(trimmed), &decoded) == nil {
		switch decoded.(type) {
		case map[string]any, []any:
			redactedJSON := redactValue(decoded)
			if !reflect.DeepEqual(decoded, redactedJSON) {
				if encoded, err := json.Marshal(redactedJSON); err == nil {
					return urlUserinfoPattern.ReplaceAllString(string(encoded), `${1}******${2}`)
				}
			}
		}
	}
	value = redactSensitiveBlockScalars(value)
	value = redactTripleQuotedAssignments(value)
	value = urlUserinfoPattern.ReplaceAllString(value, `${1}******${2}`)
	value = urlQueryPattern.ReplaceAllStringFunc(value, func(match string) string {
		parts := urlQueryPattern.FindStringSubmatch(match)
		if !isSensitiveKey(parts[2]) || IsVariablePlaceholder(parts[4]) {
			return match
		}
		return parts[1] + parts[2] + parts[3] + redactedValue
	})
	redacted := redactAssignments(value)
	return urlUserinfoPattern.ReplaceAllString(redacted, `${1}******${2}`)
}

func redactTripleQuotedAssignments(value string) string {
	return tripleQuotedAssignmentPattern.ReplaceAllStringFunc(value, func(match string) string {
		parts := tripleQuotedAssignmentPattern.FindStringSubmatch(match)
		if len(parts) < 5 || !isSensitiveKey(parts[2]) {
			return match
		}
		return parts[1] + parts[2] + parts[3] + parts[4] + `"` + redactedValue + `"`
	})
}

func preserveQuotedRedacted(raw string) string {
	if len(raw) >= 2 {
		if raw[0] == '"' && raw[len(raw)-1] == '"' {
			return `"` + redactedValue + `"`
		}
		if raw[0] == '\'' && raw[len(raw)-1] == '\'' {
			return `'` + redactedValue + `'`
		}
	}
	return redactedValue
}

func redactAssignments(value string) string {
	return assignmentPattern.ReplaceAllStringFunc(value, func(match string) string {
		parts := assignmentPattern.FindStringSubmatch(match)
		if len(parts) < 6 {
			return match
		}
		if !isSensitiveKey(parts[3]) {
			if inner := redactAssignments(parts[6]); inner != parts[6] {
				return parts[1] + parts[2] + parts[3] + parts[4] + parts[5] + inner
			}
			return match
		}
		if IsVariablePlaceholder(parts[6]) {
			return match
		}
		return parts[1] + parts[2] + parts[3] + parts[4] + parts[5] + preserveQuotedRedacted(parts[6])
	})
}

func redactSensitiveBlockScalars(value string) string {
	lines := strings.Split(value, "\n")
	result := make([]string, 0, len(lines))
	blockIndent := -1
	for _, line := range lines {
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if blockIndent >= 0 {
			if strings.TrimSpace(line) == "" || indent > blockIndent {
				continue
			}
			blockIndent = -1
		}
		matches := blockScalarPattern.FindStringSubmatch(line)
		if len(matches) == 5 && isSensitiveKey(matches[2]) {
			result = append(result, matches[1]+matches[2]+matches[3]+redactedValue)
			blockIndent = len(matches[1])
			continue
		}
		result = append(result, line)
	}
	return strings.Join(result, "\n")
}

func redactValue(value any) any {
	switch current := value.(type) {
	case nil:
		return nil
	case map[string]any:
		result := make(map[string]any, len(current))
		for key, item := range current {
			if isSensitiveKey(key) {
				if str, ok := item.(string); ok && IsVariablePlaceholder(str) {
					result[key] = item
					continue
				}
				result[key] = redactedValue
				continue
			}
			result[key] = redactValue(item)
		}
		return result
	case []any:
		result := make([]any, len(current))
		for index, item := range current {
			result[index] = redactValue(item)
		}
		return result
	case string:
		return RedactText(current)
	}

	reflected := reflect.ValueOf(value)
	if !reflected.IsValid() {
		return nil
	}
	switch reflected.Kind() {
	case reflect.Map, reflect.Slice, reflect.Array, reflect.Struct, reflect.Pointer:
		content, err := json.Marshal(value)
		if err != nil {
			return fmt.Sprint(value)
		}
		var decoded any
		if err := json.Unmarshal(content, &decoded); err != nil {
			return fmt.Sprint(value)
		}
		return redactValue(decoded)
	default:
		return value
	}
}

func isSensitiveKey(key string) bool {
	normalized := camelBoundary.ReplaceAllString(strings.TrimSpace(key), `${1}_${2}`)
	normalized = strings.ToLower(normalized)
	normalized = strings.NewReplacer("-", "_", ".", "_").Replace(normalized)
	for _, suffix := range sensitiveKeySuffixes {
		if normalized == suffix || strings.HasSuffix(normalized, "_"+suffix) {
			return true
		}
	}
	return false
}

func IsSensitiveKey(key string) bool {
	return isSensitiveKey(key)
}

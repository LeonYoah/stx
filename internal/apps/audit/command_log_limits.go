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
	"strings"
)

const (
	commandLogParametersMaxBytes = 8192
	commandLogTextMaxBytes       = 32768
	commandLogDisplayMaxBytes    = 4096
)

func prepareCommandLogForWrite(log *CommandLog) {
	if log == nil {
		return
	}
	log.Parameters = sanitizeCommandParameters(log.CommandType, log.Parameters)
	log.Parameters = truncateCommandParameters(RedactParameters(log.Parameters), commandLogParametersMaxBytes)
	log.DisplayCommand = truncateCommandLogText(RedactText(log.DisplayCommand), commandLogDisplayMaxBytes)
	log.Output = truncateCommandLogText(RedactText(log.Output), commandLogTextMaxBytes)
	log.Error = truncateCommandLogText(RedactText(log.Error), commandLogTextMaxBytes)
}

func prepareCommandLogUpdatesForWrite(updates map[string]interface{}) {
	if len(updates) == 0 {
		return
	}
	if parameters, ok := updates["parameters"].(CommandParameters); ok {
		updates["parameters"] = truncateCommandParameters(RedactParameters(parameters), commandLogParametersMaxBytes)
	}
	if value, ok := updates["display_command"].(string); ok {
		updates["display_command"] = truncateCommandLogText(RedactText(value), commandLogDisplayMaxBytes)
	}
	for _, key := range []string{"output", "error"} {
		if value, ok := updates[key].(string); ok {
			updates[key] = truncateCommandLogText(RedactText(value), commandLogTextMaxBytes)
		}
	}
}

func sanitizeCommandParameters(commandType string, parameters CommandParameters) CommandParameters {
	if commandType != "transfer_plugin" || parameters == nil {
		return parameters
	}
	out := make(CommandParameters, len(parameters)+1)
	for key, value := range parameters {
		if key == "chunk" {
			continue
		}
		out[key] = value
	}
	if chunk, ok := parameters["chunk"].(string); ok && chunk != "" {
		out["chunk_bytes"] = len(chunk) * 3 / 4
	}
	return out
}

func truncateCommandParameters(parameters CommandParameters, maxBytes int) CommandParameters {
	if parameters == nil {
		return nil
	}
	limited, ok := truncateJSONStrings(parameters, 1024).(map[string]interface{})
	if !ok {
		return parameters
	}
	candidate := CommandParameters(limited)
	raw, err := json.Marshal(candidate)
	if err == nil && len(raw) <= maxBytes {
		return candidate
	}
	encoded, err := json.Marshal(parameters)
	if err != nil {
		return CommandParameters{"truncated": true}
	}
	preview := truncateCommandLogText(string(encoded), maxBytes/2)
	return CommandParameters{
		"truncated":      true,
		"original_bytes": len(encoded),
		"preview":        preview,
	}
}

func truncateJSONStrings(value interface{}, maxBytes int) interface{} {
	switch typed := value.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(typed))
		for key, item := range typed {
			out[key] = truncateJSONStrings(item, maxBytes)
		}
		return out
	case CommandParameters:
		out := make(map[string]interface{}, len(typed))
		for key, item := range typed {
			out[key] = truncateJSONStrings(item, maxBytes)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(typed))
		for index, item := range typed {
			out[index] = truncateJSONStrings(item, maxBytes)
		}
		return out
	case string:
		return truncateCommandLogText(typed, maxBytes)
	default:
		return value
	}
}

func truncateCommandLogText(value string, maxBytes int) string {
	if maxBytes <= 0 || len(value) <= maxBytes {
		return value
	}
	marker := fmt.Sprintf("…[truncated %d bytes]", len(value)-maxBytes)
	limit := maxBytes - len(marker)
	if limit < 0 {
		limit = 0
	}
	prefix := strings.TrimRight(strings.ToValidUTF8(value[:limit], ""), "\x00")
	return prefix + marker
}

func ShouldSkipVolatileProbeCommandLog(log *CommandLog) bool {
	if log == nil || log.RequestID != "" || log.ExecutionID != "" || log.CreatedBy != nil {
		return false
	}
	if log.Status == CommandStatusFailed || log.Error != "" {
		return false
	}
	switch log.CommandType {
	case "check_process", "check_engine_health", "pull_config":
		return true
	default:
		return false
	}
}

func AppendCommandLogOutput(existing, delta string) string {
	if delta == "" {
		return existing
	}
	if markerStart := strings.LastIndex(existing, "…[truncated "); markerStart >= 0 && strings.HasSuffix(existing, "]") {
		existing = existing[:markerStart]
	}
	return truncateCommandLogText(existing+delta, commandLogTextMaxBytes)
}

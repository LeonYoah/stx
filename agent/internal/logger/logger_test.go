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
package logger

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/agent/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestAgentLogger_DefaultConsoleAndOptionalJSON(t *testing.T) {
	consoleLogPath := filepath.Join(t.TempDir(), "agent-console.log")
	require.NoError(t, Init(&config.Config{
		Log: config.LogConfig{
			Level: "info",
			File:  consoleLogPath,
		},
	}))

	ctx := WithFields(context.Background(), zap.String("command_id", "cmd-1"))
	Info(ctx, "install step completed", zap.String("step", "extract"))
	_ = getBaseLogger().Sync()

	consoleRaw, err := os.ReadFile(consoleLogPath)
	require.NoError(t, err)
	consoleLine := strings.TrimSpace(string(consoleRaw))
	assert.NotContains(t, consoleLine, "\x1b[")
	assert.Contains(t, consoleLine, "INFO ")
	assert.Contains(t, consoleLine, "install step completed")
	assert.Contains(t, consoleLine, "command_id=cmd-1 step=extract")

	jsonLogPath := filepath.Join(t.TempDir(), "agent-json.log")
	require.NoError(t, Init(&config.Config{
		Log: config.LogConfig{
			Level:  "info",
			Format: "json",
			File:   jsonLogPath,
		},
	}))

	Info(ctx, "install step completed", zap.String("step", "extract"))
	log.Print("third-party stdlib log line")
	_ = Sync()

	jsonRaw, err := os.ReadFile(jsonLogPath)
	require.NoError(t, err)
	jsonLines := strings.Split(strings.TrimSpace(string(jsonRaw)), "\n")
	require.Len(t, jsonLines, 2)

	var parsed map[string]any
	require.NoError(t, json.Unmarshal([]byte(jsonLines[0]), &parsed))
	assert.Equal(t, "info", parsed["level"])
	assert.Equal(t, "install step completed", parsed["msg"])
	assert.Equal(t, "cmd-1", parsed["command_id"])
	assert.Equal(t, "extract", parsed["step"])

	var stdlibParsed map[string]any
	require.NoError(t, json.Unmarshal([]byte(jsonLines[1]), &stdlibParsed))
	assert.Equal(t, "stdlib", stdlibParsed["module"])
	assert.Equal(t, "third-party stdlib log line", stdlibParsed["msg"])
}

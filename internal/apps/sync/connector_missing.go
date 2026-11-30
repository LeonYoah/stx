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

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const ErrorCodeConnectorMissing = "connector_missing"

const ErrorCodeConnectorInitFailed = "connector_init_failed"

var ErrConnectorMissing = errors.New("sync: cluster is missing a required connector")

var ErrConnectorInitFailed = errors.New("sync: connector is installed but the engine failed to initialize it")

var engineConnectorMissingPattern = regexp.MustCompile(`(?i)Unable to create a (source|sink|transform) for identifier '([^']+)'`)

var engineCausedBySplit = regexp.MustCompile(`(?i)\s*\|?\s*caused by:`)

var enginePluginAbsentSignals = []*regexp.Regexp{
	regexp.MustCompile(`(?i)could not find any factor`),
	regexp.MustCompile(`(?i)no factory found for identifier`),
	regexp.MustCompile(`(?i)pluginidentifier[^\n]*not found`),
	regexp.MustCompile(`(?i)not found[^\n]*(?:factor|plugin)|(?:factor|plugin)[^\n]*not found`),
	regexp.MustCompile(`连接器未安装`),
}

func hasExplicitPluginAbsentSignal(message string) bool {
	segments := engineCausedBySplit.Split(message, -1)
	for _, segment := range segments {
		for _, signal := range enginePluginAbsentSignals {
			if signal.MatchString(segment) {
				return true
			}
		}
	}
	return false
}

func hasNonMissingFactoryDetail(message string) bool {
	lower := strings.ToLower(message)
	return strings.Contains(lower, "optionvalidationexception") ||
		strings.Contains(lower, "optionrule") ||
		strings.Contains(lower, "errorcode:[api-02]") ||
		strings.Contains(lower, "errorcode:[api-03]") ||
		strings.Contains(lower, "errorcode:[api-04]") ||
		strings.Contains(lower, "errorcode:[common-")
}

func engineMessageIndicatesMissingPlugin(message string) bool {
	if hasNonMissingFactoryDetail(message) {
		return false
	}
	segments := engineCausedBySplit.Split(message, -1)
	if len(segments) == 1 {
		return true
	}
	return hasExplicitPluginAbsentSignal(message)
}

func isBuiltinConnectorIdentifier(identifier string) bool {
	switch strings.ToLower(strings.TrimSpace(identifier)) {
	case "fakesource", "fake", "console", "assert":
		return true
	default:
		return false
	}
}

type ConnectorMissingError struct {
	PluginType string

	Identifier string
	Cause      error
}

func (e *ConnectorMissingError) Error() string {
	return fmt.Sprintf("sync: cluster is missing the %s connector %q, install the plugin on the cluster first: %v", e.PluginType, e.Identifier, e.Cause)
}

func (e *ConnectorMissingError) Is(target error) bool {
	return target == ErrConnectorMissing
}

func (e *ConnectorMissingError) Unwrap() error {
	return e.Cause
}

type ConnectorInitFailedError struct {
	PluginType string
	Identifier string
	Cause      error
}

func (e *ConnectorInitFailedError) Error() string {
	return fmt.Sprintf("sync: connector %q is installed on the cluster but the engine failed to initialize it (usually a datasource connectivity or credential problem; the real cause is only in the engine master log): %v", e.Identifier, e.Cause)
}

func (e *ConnectorInitFailedError) Is(target error) bool {
	return target == ErrConnectorInitFailed
}

func (e *ConnectorInitFailedError) Unwrap() error {
	return e.Cause
}

func classifyEngineSubmitError(err error) error {
	if err == nil {
		return nil
	}
	var unknownErr *EngineCallUnknownError
	if errors.As(err, &unknownErr) || errors.Is(err, ErrConnectorMissing) {
		return err
	}
	match := engineConnectorMissingPattern.FindStringSubmatch(err.Error())
	if match == nil || !engineMessageIndicatesMissingPlugin(err.Error()) {
		return err
	}
	return &ConnectorMissingError{
		PluginType: strings.ToLower(match[1]),
		Identifier: match[2],
		Cause:      err,
	}
}

func connectorIdentifierInstalled(identifier string, pluginNames []string) bool {
	want := connectorNameTokens(identifier)
	if len(want) == 0 {
		return false
	}
	for _, name := range pluginNames {
		got := connectorNameTokens(name)
		if len(got) != len(want) {
			continue
		}
		match := true
		for token := range want {
			if _, ok := got[token]; !ok {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

var connectorTokenSplit = regexp.MustCompile(`[^a-z0-9]+`)

func connectorNameTokens(name string) map[string]struct{} {
	tokens := make(map[string]struct{})
	for _, token := range connectorTokenSplit.Split(strings.ToLower(name), -1) {
		if token != "" {
			tokens[token] = struct{}{}
		}
	}
	return tokens
}

func syncErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrConnectorMissing):
		return ErrorCodeConnectorMissing
	case errors.Is(err, ErrConnectorInitFailed):
		return ErrorCodeConnectorInitFailed
	default:
		return ""
	}
}

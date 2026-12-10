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
	"errors"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

var ErrMaskedSecretCannotBeRestored = errors.New("masked secret cannot be restored")

var (
	maskedTextAssignmentPattern = regexp.MustCompile(`^(\s*(?:export\s+)?["']?([A-Za-z_][A-Za-z0-9_.-]*)["']?[ \t]*[:=][ \t]*)(["']?)\*\*\*\*\*\*(["']?)([ \t]*(?:[#;].*)?)$`)
	textAssignmentLinePattern   = regexp.MustCompile(`^\s*(?:export\s+)?["']?([A-Za-z_][A-Za-z0-9_.-]*)["']?[ \t]*[:=][ \t]*(.*)$`)
	tripleQuotedValuePattern    = regexp.MustCompile(`(?ms)(?:^|\n)\s*(?:export\s+)?["']?([A-Za-z_][A-Za-z0-9_.-]*)["']?[ \t]*[:=][ \t]*"""([\s\S]*?)"""`)
	maskedURLUserinfoPattern    = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://[^\s/@:'"<>]+:)\*\*\*\*\*\*(@)`)
	urlUserinfoSecretPattern    = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s/@:'"<>]+:([^\s/@'"<>]+)@`)
)

func RedactYAML(content string) string {
	if strings.TrimSpace(content) == "" {
		return content
	}
	document, root, ok := parseYAMLMappingDocument(content)
	if !ok {
		return RedactText(content)
	}
	if !redactYAMLNode(root) {
		return content
	}
	encoded, err := yaml.Marshal(document)
	if err != nil {
		return RedactText(content)
	}
	return string(encoded)
}

func RestoreMaskedYAML(saved, incoming string) (string, error) {
	if !strings.Contains(incoming, redactedValue) {
		return incoming, nil
	}
	savedDocument, _, savedOK := parseYAMLMappingDocument(saved)
	incomingDocument, _, incomingOK := parseYAMLMappingDocument(incoming)
	if savedOK && incomingOK {
		restored, err := restoreYAMLNode(yamlDocumentRoot(savedDocument), yamlDocumentRoot(incomingDocument), "")
		if err != nil {
			return "", err
		}
		if restored == 0 {
			return incoming, nil
		}
		encoded, err := yaml.Marshal(incomingDocument)
		if err != nil {
			return "", err
		}
		if savedEncoded, marshalErr := yaml.Marshal(savedDocument); marshalErr == nil && string(savedEncoded) == string(encoded) {
			return saved, nil
		}
		return string(encoded), nil
	}
	if incomingOK && !savedOK {
		_, err := restoreYAMLNode(nil, yamlDocumentRoot(incomingDocument), "")
		if err != nil {
			return "", err
		}
	}
	return restoreMaskedTextAssignments(saved, incoming)
}

func parseYAMLMappingDocument(content string) (*yaml.Node, *yaml.Node, bool) {
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(content), &document); err != nil {
		return nil, nil, false
	}
	root := yamlDocumentRoot(&document)
	if root == nil || root.Kind != yaml.MappingNode {
		return nil, nil, false
	}
	return &document, root, true
}

func yamlDocumentRoot(document *yaml.Node) *yaml.Node {
	if document == nil {
		return nil
	}
	if document.Kind == yaml.DocumentNode {
		if len(document.Content) == 0 {
			return nil
		}
		return document.Content[0]
	}
	return document
}

func redactYAMLNode(node *yaml.Node) bool {
	if node == nil {
		return false
	}
	changed := false
	if node.Kind == yaml.MappingNode {
		for index := 0; index+1 < len(node.Content); index += 2 {
			keyNode := node.Content[index]
			valueNode := node.Content[index+1]
			if isSensitiveKey(keyNode.Value) && valueNode.Kind == yaml.ScalarNode && strings.TrimSpace(valueNode.Value) != "" && !IsVariablePlaceholder(valueNode.Value) {
				if valueNode.Value != redactedValue || valueNode.Tag != "!!str" || valueNode.Style != 0 {
					valueNode.Value = redactedValue
					valueNode.Tag = "!!str"
					valueNode.Style = 0
					changed = true
				}
				continue
			}
			if valueNode.Kind == yaml.ScalarNode && valueNode.Tag == "!!str" && strings.TrimSpace(valueNode.Value) != "" {
				if redacted := RedactText(valueNode.Value); redacted != valueNode.Value {
					valueNode.Value = redacted
					valueNode.Style = 0
					changed = true
				}
			}
			if redactYAMLNode(valueNode) {
				changed = true
			}
		}
		return changed
	}
	for _, child := range node.Content {
		if redactYAMLNode(child) {
			changed = true
		}
	}
	return changed
}

func restoreYAMLNode(saved, incoming *yaml.Node, path string) (int, error) {
	if incoming == nil {
		return 0, nil
	}
	if incoming.Kind == yaml.DocumentNode {
		var savedChild *yaml.Node
		if saved != nil && saved.Kind == yaml.DocumentNode && len(saved.Content) > 0 {
			savedChild = saved.Content[0]
		}
		if len(incoming.Content) == 0 {
			return 0, nil
		}
		return restoreYAMLNode(savedChild, incoming.Content[0], path)
	}
	if incoming.Kind == yaml.MappingNode {
		restored := 0
		for index := 0; index+1 < len(incoming.Content); index += 2 {
			keyNode := incoming.Content[index]
			valueNode := incoming.Content[index+1]
			childPath := keyNode.Value
			if path != "" {
				childPath = path + "." + keyNode.Value
			}
			var savedChild *yaml.Node
			if saved != nil && saved.Kind == yaml.MappingNode {
				savedChild = findYAMLMappingValue(saved, keyNode.Value)
			}
			if isSensitiveKey(keyNode.Value) && valueNode.Kind == yaml.ScalarNode && strings.TrimSpace(valueNode.Value) == redactedValue {
				if savedChild == nil || savedChild.Kind != yaml.ScalarNode || strings.TrimSpace(savedChild.Value) == "" {
					return restored, fmt.Errorf("%w: %s", ErrMaskedSecretCannotBeRestored, childPath)
				}
				valueNode.Value = savedChild.Value
				valueNode.Tag = savedChild.Tag
				valueNode.Style = 0
				restored++
				continue
			}
			count, err := restoreYAMLNode(savedChild, valueNode, childPath)
			if err != nil {
				return restored + count, err
			}
			restored += count
		}
		return restored, nil
	}
	if incoming.Kind == yaml.ScalarNode && incoming.Tag == "!!str" && strings.Contains(incoming.Value, redactedValue) {
		if saved == nil || saved.Kind != yaml.ScalarNode || strings.TrimSpace(saved.Value) == "" {
			return 0, fmt.Errorf("%w: %s", ErrMaskedSecretCannotBeRestored, path)
		}
		if incoming.Value == RedactText(saved.Value) {
			incoming.Value = saved.Value
			incoming.Tag = saved.Tag
			incoming.Style = 0
			return 1, nil
		}
		restoredText, restoredCount := restoreMaskedURLCredentials(saved.Value, incoming.Value)
		if restoredCount > 0 {
			incoming.Value = restoredText
			incoming.Style = 0
		}
		if strings.Contains(incoming.Value, redactedValue) {
			return restoredCount, fmt.Errorf("%w: %s", ErrMaskedSecretCannotBeRestored, path)
		}
		return restoredCount, nil
	}
	if incoming.Kind == yaml.SequenceNode {
		restored := 0
		for index, child := range incoming.Content {
			var savedChild *yaml.Node
			if saved != nil && saved.Kind == yaml.SequenceNode && index < len(saved.Content) {
				savedChild = saved.Content[index]
			}
			count, err := restoreYAMLNode(savedChild, child, fmt.Sprintf("%s[%d]", path, index))
			if err != nil {
				return restored + count, err
			}
			restored += count
		}
		return restored, nil
	}
	return 0, nil
}

func restoreMaskedURLCredentials(saved, incoming string) (string, int) {
	restored := 0
	savedPasswords := make([]string, 0)
	for _, parts := range urlUserinfoSecretPattern.FindAllStringSubmatch(saved, -1) {
		if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
			savedPasswords = append(savedPasswords, parts[1])
		}
	}
	passwordIndex := 0
	incoming = maskedURLUserinfoPattern.ReplaceAllStringFunc(incoming, func(match string) string {
		parts := maskedURLUserinfoPattern.FindStringSubmatch(match)
		if len(parts) != 3 || passwordIndex >= len(savedPasswords) {
			return match
		}
		password := savedPasswords[passwordIndex]
		passwordIndex++
		restored++
		return parts[1] + password + parts[2]
	})

	savedQueryValues := make(map[string][]string)
	for _, parts := range urlQueryPattern.FindAllStringSubmatch(saved, -1) {
		if len(parts) == 5 && strings.TrimSpace(parts[4]) != "" {
			savedQueryValues[parts[2]] = append(savedQueryValues[parts[2]], parts[4])
		}
	}
	incoming = urlQueryPattern.ReplaceAllStringFunc(incoming, func(match string) string {
		parts := urlQueryPattern.FindStringSubmatch(match)
		if len(parts) != 5 || !isSensitiveKey(parts[2]) || parts[4] != redactedValue {
			return match
		}
		values := savedQueryValues[parts[2]]
		if len(values) == 0 {
			return match
		}
		value := values[0]
		savedQueryValues[parts[2]] = values[1:]
		restored++
		return parts[1] + parts[2] + parts[3] + value
	})
	return incoming, restored
}

func findYAMLMappingValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == key {
			return mapping.Content[index+1]
		}
	}
	return nil
}

func restoreMaskedTextAssignments(saved, incoming string) (string, error) {
	savedValues := textAssignmentValues(saved)
	savedLines := strings.Split(saved, "\n")
	lines := strings.Split(incoming, "\n")
	restored := 0
	for index, line := range lines {
		if !strings.Contains(line, redactedValue) {
			continue
		}
		parts := maskedTextAssignmentPattern.FindStringSubmatch(line)
		if len(parts) == 6 && isSensitiveKey(parts[2]) {
			savedValue, ok := savedValues[parts[2]]
			if !ok || strings.TrimSpace(savedValue) == "" {
				return "", fmt.Errorf("%w: %s", ErrMaskedSecretCannotBeRestored, parts[2])
			}
			quote := parts[3]
			if quote != parts[4] {
				quote = ""
			}
			lines[index] = parts[1] + quote + savedValue + quote + parts[5]
			restored++
			continue
		}
		if index >= len(savedLines) || strings.TrimSpace(savedLines[index]) == "" {
			return "", fmt.Errorf("%w: line %d", ErrMaskedSecretCannotBeRestored, index+1)
		}
		if line == RedactText(savedLines[index]) {
			lines[index] = savedLines[index]
			restored++
			continue
		}
		restoredLine, count := restoreMaskedURLCredentials(savedLines[index], line)
		if count > 0 {
			lines[index] = restoredLine
			restored += count
		}
		if strings.Contains(lines[index], redactedValue) {
			return "", fmt.Errorf("%w: line %d", ErrMaskedSecretCannotBeRestored, index+1)
		}
	}
	if restored == 0 {
		return incoming, nil
	}
	return strings.Join(lines, "\n"), nil
}

func textAssignmentValues(content string) map[string]string {
	values := make(map[string]string)
	for _, parts := range tripleQuotedValuePattern.FindAllStringSubmatch(content, -1) {
		if len(parts) == 3 && isSensitiveKey(parts[1]) && strings.TrimSpace(parts[2]) != "" {
			values[parts[1]] = `"""` + parts[2] + `"""`
		}
	}
	for _, line := range strings.Split(content, "\n") {
		parts := textAssignmentLinePattern.FindStringSubmatch(line)
		if len(parts) != 3 || !isSensitiveKey(parts[1]) {
			continue
		}
		if _, exists := values[parts[1]]; exists {
			continue
		}
		values[parts[1]] = unquoteTextAssignmentValue(strings.TrimSpace(parts[2]))
	}
	return values
}

func unquoteTextAssignmentValue(value string) string {
	if len(value) >= 2 {
		first := value[0]
		if first == '"' || first == '\'' {
			for index := len(value) - 1; index > 0; index-- {
				if value[index] == first {
					return value[1:index]
				}
			}
		}
	}
	if comment := strings.Index(value, " #"); comment >= 0 {
		value = strings.TrimSpace(value[:comment])
	}
	if comment := strings.Index(value, " ;"); comment >= 0 {
		value = strings.TrimSpace(value[:comment])
	}
	return value
}

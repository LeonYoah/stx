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
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

var ErrMaskedSecretCannotBeRestored = errors.New("masked secret cannot be restored")

var (
	maskedTextAssignmentPattern = regexp.MustCompile(`^(\s*(?:export\s+)?(?:-D)?["']?([A-Za-z_][A-Za-z0-9_.-]*)["']?[ \t]*[:=][ \t]*)(["']?)\*\*\*\*\*\*(["']?)([ \t]*(?:[#;].*)?)$`)
	textAssignmentLinePattern   = regexp.MustCompile(`^\s*(?:export\s+)?(?:-D)?["']?([A-Za-z_][A-Za-z0-9_.-]*)["']?[ \t]*[:=][ \t]*(.*)$`)
	tripleQuotedValuePattern    = regexp.MustCompile(`(?ms)(?:^|\n)\s*(?:export\s+)?["']?([A-Za-z_][A-Za-z0-9_.-]*)["']?[ \t]*[:=][ \t]*"""([\s\S]*?)"""`)
	maskedURLUserinfoPattern    = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://[^\s/@:'"<>]+:)\*\*\*\*\*\*(@)`)
	urlUserinfoSecretPattern    = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s/@:'"<>]+:([^\s/@'"<>]+)@`)
)

func RedactYAML(content string) string {
	if strings.TrimSpace(content) == "" {
		return content
	}
	documents, roots, ok := parseYAMLMappingDocuments(content)
	if !ok {
		return RedactText(content)
	}
	changed := false
	for _, root := range roots {
		if redactYAMLNode(root) {
			changed = true
		}
	}
	if !changed {
		return content
	}
	encoded, err := encodeYAMLDocuments(documents)
	if err != nil {
		return RedactText(content)
	}
	return encoded
}

func RestoreMaskedYAML(saved, incoming string) (string, error) {
	if !strings.Contains(incoming, redactedValue) {
		return incoming, nil
	}
	savedDocuments, savedRoots, savedOK := parseYAMLMappingDocuments(saved)
	incomingDocuments, incomingRoots, incomingOK := parseYAMLMappingDocuments(incoming)
	if savedOK && incomingOK {
		if len(savedRoots) != len(incomingRoots) {
			return "", fmt.Errorf("%w: document count", ErrMaskedSecretCannotBeRestored)
		}
		if len(incomingRoots) > 1 {
			if err := validatePositionalYAMLChildren(savedRoots, incomingRoots, "document"); err != nil {
				return "", err
			}
		}
		restored := 0
		for index, incomingRoot := range incomingRoots {
			count, err := restoreYAMLNode(savedRoots[index], incomingRoot, "")
			if err != nil {
				return "", err
			}
			restored += count
		}
		if restored == 0 {
			return incoming, nil
		}
		encoded, err := encodeYAMLDocuments(incomingDocuments)
		if err != nil {
			return "", err
		}
		if savedEncoded, marshalErr := encodeYAMLDocuments(savedDocuments); marshalErr == nil && savedEncoded == encoded {
			return saved, nil
		}
		return encoded, nil
	}
	if incomingOK && !savedOK {
		for _, root := range incomingRoots {
			if _, err := restoreYAMLNode(nil, root, ""); err != nil {
				return "", err
			}
		}
	}
	return restoreMaskedTextAssignments(saved, incoming)
}

func parseYAMLMappingDocuments(content string) ([]*yaml.Node, []*yaml.Node, bool) {
	decoder := yaml.NewDecoder(strings.NewReader(content))
	documents := make([]*yaml.Node, 0, 1)
	roots := make([]*yaml.Node, 0, 1)
	for {
		document := &yaml.Node{}
		if err := decoder.Decode(document); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, nil, false
		}
		root := yamlDocumentRoot(document)
		if root == nil || (root.Kind != yaml.MappingNode && root.Kind != yaml.SequenceNode) {
			return nil, nil, false
		}
		documents = append(documents, document)
		roots = append(roots, root)
	}
	if len(documents) == 0 {
		return nil, nil, false
	}
	return documents, roots, true
}

func encodeYAMLDocuments(documents []*yaml.Node) (string, error) {
	var output bytes.Buffer
	encoder := yaml.NewEncoder(&output)
	for _, document := range documents {
		if err := encoder.Encode(document); err != nil {
			encoder.Close()
			return "", err
		}
	}
	if err := encoder.Close(); err != nil {
		return "", err
	}
	return output.String(), nil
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
	if node.Kind == yaml.ScalarNode {
		if node.Tag != "!!str" || strings.TrimSpace(node.Value) == "" {
			return false
		}
		if redacted := RedactText(node.Value); redacted != node.Value {
			node.Value = redacted
			node.Style = 0
			return true
		}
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
			if isSensitiveKey(keyNode.Value) && valueNode.Kind == yaml.AliasNode && valueNode.Alias != nil && valueNode.Alias.Kind == yaml.ScalarNode && strings.TrimSpace(valueNode.Alias.Value) != "" && !IsVariablePlaceholder(valueNode.Alias.Value) {
				if valueNode.Alias.Value != redactedValue || valueNode.Alias.Tag != "!!str" || valueNode.Alias.Style != 0 {
					valueNode.Alias.Value = redactedValue
					valueNode.Alias.Tag = "!!str"
					valueNode.Alias.Style = 0
					changed = true
				}
				continue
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
		if incoming.Value == redactedValue && incoming.Anchor != "" && saved != nil && saved.Kind == yaml.ScalarNode && saved.Anchor == incoming.Anchor && strings.TrimSpace(saved.Value) != "" {
			incoming.Value = saved.Value
			incoming.Tag = saved.Tag
			incoming.Style = 0
			return 1, nil
		}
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
		var savedChildren []*yaml.Node
		if saved != nil && saved.Kind == yaml.SequenceNode {
			savedChildren = saved.Content
		}
		if err := validatePositionalYAMLChildren(savedChildren, incoming.Content, path); err != nil {
			return 0, err
		}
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

func validatePositionalYAMLChildren(savedChildren, incomingChildren []*yaml.Node, path string) error {
	hasMaskedValue := false
	for _, child := range incomingChildren {
		if containsMaskedYAMLValue(child) {
			hasMaskedValue = true
			break
		}
	}
	if !hasMaskedValue {
		return nil
	}
	if len(savedChildren) != len(incomingChildren) {
		return fmt.Errorf("%w: %s", ErrMaskedSecretCannotBeRestored, path)
	}
	for index, incomingChild := range incomingChildren {
		savedFingerprint := positionalYAMLFingerprint(savedChildren[index])
		incomingFingerprint := positionalYAMLFingerprint(incomingChild)
		if savedFingerprint != incomingFingerprint {
			return fmt.Errorf("%w: %s[%d]", ErrMaskedSecretCannotBeRestored, path, index)
		}
	}
	return nil
}

func containsMaskedYAMLValue(node *yaml.Node) bool {
	if node == nil {
		return false
	}
	if node.Kind == yaml.ScalarNode && strings.Contains(node.Value, redactedValue) {
		return true
	}
	if node.Kind == yaml.AliasNode && containsMaskedYAMLValue(node.Alias) {
		return true
	}
	for _, child := range node.Content {
		if containsMaskedYAMLValue(child) {
			return true
		}
	}
	return false
}

func positionalYAMLFingerprint(node *yaml.Node) string {
	if node == nil {
		return "null"
	}
	var output strings.Builder
	writePositionalYAMLFingerprint(&output, node)
	return output.String()
}

func writePositionalYAMLFingerprint(output *strings.Builder, node *yaml.Node) {
	fmt.Fprintf(output, "k%d:", node.Kind)
	switch node.Kind {
	case yaml.ScalarNode:
		value := node.Value
		if node.Anchor != "" {
			value = "<anchored>"
		} else {
			value = RedactText(value)
		}
		fmt.Fprintf(output, "%q;", value)
	case yaml.AliasNode:
		if node.Alias != nil && node.Alias.Anchor != "" {
			fmt.Fprintf(output, "alias:%q;", node.Alias.Anchor)
		} else {
			output.WriteString("alias;")
		}
	case yaml.MappingNode:
		for index := 0; index+1 < len(node.Content); index += 2 {
			keyNode := node.Content[index]
			valueNode := node.Content[index+1]
			fmt.Fprintf(output, "%q:", keyNode.Value)
			if isSensitiveKey(keyNode.Value) && (valueNode.Kind == yaml.ScalarNode || valueNode.Kind == yaml.AliasNode) {
				output.WriteString("<secret>;")
				continue
			}
			writePositionalYAMLFingerprint(output, valueNode)
		}
	default:
		for _, child := range node.Content {
			writePositionalYAMLFingerprint(output, child)
		}
	}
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
	usedKeys := make(map[string]bool)
	savedLines := strings.Split(saved, "\n")
	lines := strings.Split(incoming, "\n")
	restored := 0
	for index, line := range lines {
		if !strings.Contains(line, redactedValue) {
			continue
		}
		parts := maskedTextAssignmentPattern.FindStringSubmatch(line)
		if len(parts) == 6 && isSensitiveKey(parts[2]) {
			savedValuesForKey := savedValues[parts[2]]
			if len(savedValuesForKey) == 0 || strings.TrimSpace(savedValuesForKey[0]) == "" {
				return "", fmt.Errorf("%w: %s", ErrMaskedSecretCannotBeRestored, parts[2])
			}
			savedValue := savedValuesForKey[0]
			savedValues[parts[2]] = savedValuesForKey[1:]
			usedKeys[parts[2]] = true
			lines[index] = parts[1] + savedValue + parts[5]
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
	for key := range usedKeys {
		if len(savedValues[key]) > 0 {
			return "", fmt.Errorf("%w: %s", ErrMaskedSecretCannotBeRestored, key)
		}
	}
	if restored == 0 {
		return incoming, nil
	}
	return strings.Join(lines, "\n"), nil
}

func textAssignmentValues(content string) map[string][]string {
	values := make(map[string][]string)
	tripleQuotedKeys := make(map[string]bool)
	for _, parts := range tripleQuotedValuePattern.FindAllStringSubmatch(content, -1) {
		if len(parts) == 3 && isSensitiveKey(parts[1]) && strings.TrimSpace(parts[2]) != "" {
			values[parts[1]] = append(values[parts[1]], `"""`+parts[2]+`"""`)
			tripleQuotedKeys[parts[1]] = true
		}
	}
	for _, line := range strings.Split(content, "\n") {
		parts := textAssignmentLinePattern.FindStringSubmatch(line)
		if len(parts) != 3 || !isSensitiveKey(parts[1]) || tripleQuotedKeys[parts[1]] {
			continue
		}
		values[parts[1]] = append(values[parts[1]], rawTextAssignmentValue(parts[2]))
	}
	return values
}

func rawTextAssignmentValue(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if value[0] == '"' || value[0] == '\'' {
		quote := value[0]
		escaped := false
		for index := 1; index < len(value); index++ {
			if escaped {
				escaped = false
				continue
			}
			if value[index] == '\\' && quote == '"' {
				escaped = true
				continue
			}
			if value[index] == quote {
				return value[:index+1]
			}
		}
		return value
	}
	if comment := strings.Index(value, " #"); comment >= 0 {
		value = strings.TrimSpace(value[:comment])
	}
	if comment := strings.Index(value, " ;"); comment >= 0 {
		value = strings.TrimSpace(value[:comment])
	}
	return value
}

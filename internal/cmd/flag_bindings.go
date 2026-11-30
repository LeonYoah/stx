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

package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

type flagBinding struct {
	flagNames []string
	apply     func(command *cobra.Command, body map[string]any) error
}

type bodyFlagSet struct {
	bindings []flagBinding
}

func resolveFlagJSONKey(flagName string, jsonKey ...string) string {
	if len(jsonKey) > 0 && strings.TrimSpace(jsonKey[0]) != "" {
		return strings.TrimSpace(jsonKey[0])
	}
	return strings.ReplaceAll(flagName, "-", "_")
}

func flagNamesChanged(command *cobra.Command, flagNames []string) (bool, error) {
	for _, name := range flagNames {
		if command.Flags().Lookup(name) == nil {
			return false, fmt.Errorf("internal CLI error: flag %q is not registered on %s", name, command.CommandPath())
		}
		if command.Flags().Changed(name) {
			return true, nil
		}
	}
	return false, nil
}

func (s *bodyFlagSet) bindString(command *cobra.Command, target *string, flagName, defaultValue, usage string, jsonKey ...string) {
	key := resolveFlagJSONKey(flagName, jsonKey...)
	command.Flags().StringVar(target, flagName, defaultValue, usage)
	s.bindings = append(s.bindings, flagBinding{
		flagNames: []string{flagName},
		apply: func(cmd *cobra.Command, body map[string]any) error {
			changed, err := flagNamesChanged(cmd, []string{flagName})
			if err != nil || !changed {
				return err
			}
			body[key] = strings.TrimSpace(*target)
			return nil
		},
	})
}

func (s *bodyFlagSet) bindCSV(command *cobra.Command, target *string, flagName, defaultValue, usage string, omitWhenEmpty bool, jsonKey ...string) {
	key := resolveFlagJSONKey(flagName, jsonKey...)
	command.Flags().StringVar(target, flagName, defaultValue, usage)
	s.bindings = append(s.bindings, flagBinding{
		flagNames: []string{flagName},
		apply: func(cmd *cobra.Command, body map[string]any) error {
			changed, err := flagNamesChanged(cmd, []string{flagName})
			if err != nil || !changed {
				return err
			}
			values := splitCSVFlags(*target)
			if omitWhenEmpty && len(values) == 0 {
				return nil
			}
			body[key] = values
			return nil
		},
	})
}

func (s *bodyFlagSet) bindInt(command *cobra.Command, target *int, flagName string, defaultValue int, usage string, jsonKey ...string) {
	s.bindIntAliases(command, target, flagName, nil, defaultValue, usage, jsonKey...)
}

func (s *bodyFlagSet) bindIntAliases(command *cobra.Command, target *int, flagName string, aliases []string, defaultValue int, usage string, jsonKey ...string) {
	key := resolveFlagJSONKey(flagName, jsonKey...)
	command.Flags().IntVar(target, flagName, defaultValue, usage)
	names := make([]string, 0, 1+len(aliases))
	names = append(names, flagName)
	for _, alias := range aliases {
		trimmed := strings.TrimSpace(alias)
		if trimmed == "" || trimmed == flagName {
			continue
		}
		command.Flags().IntVar(target, trimmed, defaultValue, usage)
		_ = command.Flags().MarkHidden(trimmed)
		names = append(names, trimmed)
	}
	s.bindings = append(s.bindings, flagBinding{
		flagNames: names,
		apply: func(cmd *cobra.Command, body map[string]any) error {
			changed, err := flagNamesChanged(cmd, names)
			if err != nil || !changed {
				return err
			}
			body[key] = *target
			return nil
		},
	})
}

func (s *bodyFlagSet) bindInt64(command *cobra.Command, target *int64, flagName string, defaultValue int64, usage string, jsonKey ...string) {
	key := resolveFlagJSONKey(flagName, jsonKey...)
	command.Flags().Int64Var(target, flagName, defaultValue, usage)
	s.bindings = append(s.bindings, flagBinding{
		flagNames: []string{flagName},
		apply: func(cmd *cobra.Command, body map[string]any) error {
			changed, err := flagNamesChanged(cmd, []string{flagName})
			if err != nil || !changed {
				return err
			}
			body[key] = *target
			return nil
		},
	})
}

func (s *bodyFlagSet) bindBool(command *cobra.Command, target *bool, flagName string, defaultValue bool, usage string, jsonKey ...string) {
	key := resolveFlagJSONKey(flagName, jsonKey...)
	command.Flags().BoolVar(target, flagName, defaultValue, usage)
	s.bindings = append(s.bindings, flagBinding{
		flagNames: []string{flagName},
		apply: func(cmd *cobra.Command, body map[string]any) error {
			changed, err := flagNamesChanged(cmd, []string{flagName})
			if err != nil || !changed {
				return err
			}
			body[key] = *target
			return nil
		},
	})
}

func (s *bodyFlagSet) anyChanged(command *cobra.Command) bool {
	for _, b := range s.bindings {
		changed, err := flagNamesChanged(command, b.flagNames)
		if err == nil && changed {
			return true
		}
	}
	return false
}

func (s *bodyFlagSet) applyChanged(command *cobra.Command, body map[string]any) error {
	for _, b := range s.bindings {
		if err := b.apply(command, body); err != nil {
			return err
		}
	}
	return nil
}

func setChangedString(command *cobra.Command, body map[string]any, flagName, value string) {
	if command.Flags().Changed(flagName) {
		body[strings.ReplaceAll(flagName, "-", "_")] = strings.TrimSpace(value)
	}
}

func setChangedInt(command *cobra.Command, body map[string]any, flagName string, value int) {
	if command.Flags().Changed(flagName) {
		body[strings.ReplaceAll(flagName, "-", "_")] = value
	}
}

func setChangedBool(command *cobra.Command, body map[string]any, flagName string, value bool) {
	if command.Flags().Changed(flagName) {
		body[strings.ReplaceAll(flagName, "-", "_")] = value
	}
}

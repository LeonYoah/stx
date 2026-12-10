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

package config

import "github.com/LeonYoah/stx/internal/apps/audit"

func sanitizeConfigInfoForResponse(info *ConfigInfo) *ConfigInfo {
	if info == nil {
		return nil
	}
	clone := *info
	clone.Content = audit.RedactYAML(clone.Content)
	if clone.PendingContent != "" {
		clone.PendingContent = audit.RedactYAML(clone.PendingContent)
	}
	return &clone
}

func sanitizeConfigInfosForResponse(items []*ConfigInfo) []*ConfigInfo {
	if items == nil {
		return nil
	}
	out := make([]*ConfigInfo, len(items))
	for index, item := range items {
		out[index] = sanitizeConfigInfoForResponse(item)
	}
	return out
}

func sanitizeConfigVersionsForResponse(items []*ConfigVersionInfo) []*ConfigVersionInfo {
	if items == nil {
		return nil
	}
	out := make([]*ConfigVersionInfo, len(items))
	for index, item := range items {
		if item == nil {
			continue
		}
		clone := *item
		clone.Content = audit.RedactYAML(clone.Content)
		out[index] = &clone
	}
	return out
}

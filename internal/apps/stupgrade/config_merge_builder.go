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

package stupgrade

import (
	"context"
	"fmt"
	"sort"
	"strings"

	appconfig "github.com/LeonYoah/stx/internal/apps/config"
	"github.com/LeonYoah/stx/internal/pkg/locale"
)

type configMergeInput struct {
	ConfigType   string
	TargetPath   string
	VariantKey   string
	HostIDs      []uint
	HostNames    []string
	IsDefault    bool
	BaseContent  string
	LocalContent string
}

type configVariantGroup struct {
	normalizedContent     string
	representativeContent string
	matchesTemplate       bool
	hostIDs               []uint
	hostNames             []string
}

func buildConfigMergeInputs(configs []*appconfig.ConfigInfo) ([]configMergeInput, []BlockingIssue) {
	return buildConfigMergeInputsForTargets(context.Background(), configs, nil)
}

// buildConfigMergeInputsForTargets 按节点有效内容把 DB 配置分组为集群级或按变体的合并输入。
// 目标主机集合非空时，已移除节点的配置记录被丢弃，缺行主机按模板补齐。
// buildConfigMergeInputsForTargets groups DB configs into cluster-wide or per-variant merge inputs
// by effective node content. With a non-empty target host set, configs of removed hosts are dropped
// and target hosts without a node row are filled with the template content.
func buildConfigMergeInputsForTargets(ctx context.Context, configs []*appconfig.ConfigInfo, nodeTargets []NodeTarget) ([]configMergeInput, []BlockingIssue) {
	templates := make(map[string]*appconfig.ConfigInfo)
	nodeConfigs := make(map[string][]*appconfig.ConfigInfo)
	configTypes := make(map[string]struct{})
	issues := make([]BlockingIssue, 0)

	for _, cfg := range configs {
		configType := string(cfg.ConfigType)
		configTypes[configType] = struct{}{}
		if cfg.IsTemplate {
			templates[configType] = cfg
			continue
		}
		nodeConfigs[configType] = append(nodeConfigs[configType], cfg)
	}

	targetHostNames := make(map[uint]string, len(nodeTargets))
	for _, target := range nodeTargets {
		if target.HostID == 0 {
			continue
		}
		name := strings.TrimSpace(target.HostName)
		if name == "" {
			name = fmt.Sprintf("host-%d", target.HostID)
		}
		targetHostNames[target.HostID] = name
	}

	sortedTypes := make([]string, 0, len(configTypes))
	for configType := range configTypes {
		sortedTypes = append(sortedTypes, configType)
	}
	sort.Strings(sortedTypes)

	inputs := make([]configMergeInput, 0, len(sortedTypes))
	for _, configType := range sortedTypes {
		template := templates[configType]
		nodes := filterNodeConfigsForTargets(nodeConfigs[configType], targetHostNames)

		baseContent := ""
		targetPath := ""
		if template != nil {
			baseContent = template.Content
			targetPath = normalizeConfigArchivePath(template.FilePath)
		}
		if targetPath == "" {
			targetPath = normalizeConfigArchivePath(appconfig.GetConfigFilePath(appconfig.ConfigType(configType)))
		}

		if len(targetHostNames) > 0 && template != nil && len(nodes) > 0 {
			nodes = appendMissingTargetNodes(nodes, template, configType, targetHostNames)
		}
		if len(nodes) == 0 {
			inputs = append(inputs, configMergeInput{
				ConfigType:   configType,
				TargetPath:   targetPath,
				BaseContent:  baseContent,
				LocalContent: baseContent,
			})
			continue
		}
		if targetPath == "" {
			targetPath = normalizeConfigArchivePath(nodes[0].FilePath)
		}

		groups := groupNodeConfigsByContent(configType, nodes, template, targetHostNames)
		if len(groups) <= 1 {
			localContent := baseContent
			if len(groups) == 1 {
				localContent = groups[0].representativeContent
			}
			inputs = append(inputs, configMergeInput{
				ConfigType:   configType,
				TargetPath:   targetPath,
				BaseContent:  baseContent,
				LocalContent: localContent,
			})
			continue
		}

		sort.Slice(groups, func(i, j int) bool {
			if groups[i].matchesTemplate != groups[j].matchesTemplate {
				return groups[i].matchesTemplate
			}
			if len(groups[i].hostIDs) != len(groups[j].hostIDs) {
				return len(groups[i].hostIDs) > len(groups[j].hostIDs)
			}
			return firstGroupHostID(groups[i]) < firstGroupHostID(groups[j])
		})
		assignUncoveredTargetHosts(groups[0], groups, targetHostNames)

		variantSummaries := make([]string, 0, len(groups))
		allHostIDs := make([]uint, 0)
		hostNamesByID := make(map[uint]string)
		for idx, group := range groups {
			variantKey := "default"
			if idx > 0 {
				variantKey = fmt.Sprintf("variant-%d", idx+1)
			}
			variantSummaries = append(variantSummaries, fmt.Sprintf("%s: %s", variantKey, strings.Join(group.hostNames, ",")))
			allHostIDs = append(allHostIDs, group.hostIDs...)
			for index, hostID := range group.hostIDs {
				hostNamesByID[hostID] = group.hostNames[index]
			}
			inputs = append(inputs, configMergeInput{
				ConfigType:   configType,
				TargetPath:   targetPath,
				VariantKey:   variantKey,
				HostIDs:      group.hostIDs,
				HostNames:    group.hostNames,
				IsDefault:    idx == 0,
				BaseContent:  baseContent,
				LocalContent: group.representativeContent,
			})
		}
		sort.Slice(allHostIDs, func(i, j int) bool { return allHostIDs[i] < allHostIDs[j] })
		hostIDStrings := make([]string, 0, len(allHostIDs))
		hostNameStrings := make([]string, 0, len(allHostIDs))
		for _, hostID := range allHostIDs {
			hostIDStrings = append(hostIDStrings, fmt.Sprintf("%d", hostID))
			hostNameStrings = append(hostNameStrings, hostNamesByID[hostID])
		}
		variantsSummary := strings.Join(variantSummaries, "; ")
		issues = append(issues, warningIssue(
			CheckCategoryConfig,
			"config_node_variants",
			locale.Pick(ctx, fmt.Sprintf("配置 %s 在不同节点存在 %d 个版本（%s），可在配置合并页按变体分别合并或一键统一", configType, len(groups), variantsSummary), fmt.Sprintf("config %s has %d node-specific variants (%s); merge each variant or unify them on the config merge page", configType, len(groups), variantsSummary)),
			map[string]string{
				"config_type":   configType,
				"variant_count": fmt.Sprintf("%d", len(groups)),
				"host_ids":      strings.Join(hostIDStrings, ","),
				"host_names":    strings.Join(hostNameStrings, ","),
				"variants":      variantsSummary,
			},
		))
	}
	return inputs, issues
}

// filterNodeConfigsForTargets 只保留仍属于升级目标主机的节点配置，并按 HostID 去重排序。
// 无目标主机集合时保留全部节点配置（兼容旧调用路径）。
// filterNodeConfigsForTargets keeps node configs that belong to upgrade target hosts, deduplicated
// and sorted by HostID. Without a target host set every node config is kept (legacy call path).
func filterNodeConfigsForTargets(nodes []*appconfig.ConfigInfo, targetHostNames map[uint]string) []*appconfig.ConfigInfo {
	filtered := make([]*appconfig.ConfigInfo, 0, len(nodes))
	seen := make(map[uint]struct{}, len(nodes))
	for _, node := range nodes {
		if node == nil {
			continue
		}
		if len(targetHostNames) > 0 {
			if node.HostID == nil {
				continue
			}
			if _, ok := targetHostNames[*node.HostID]; !ok {
				continue
			}
		}
		if node.HostID != nil {
			if _, ok := seen[*node.HostID]; ok {
				continue
			}
			seen[*node.HostID] = struct{}{}
		}
		filtered = append(filtered, node)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		return nodeConfigHostSortKey(filtered[i]) < nodeConfigHostSortKey(filtered[j])
	})
	return filtered
}

func nodeConfigHostSortKey(node *appconfig.ConfigInfo) uint {
	if node == nil || node.HostID == nil {
		return ^uint(0)
	}
	return *node.HostID
}

// appendMissingTargetNodes 为没有节点配置行的目标主机合成模板内容条目，
// 让变体分组能覆盖每一台目标主机。
// appendMissingTargetNodes synthesizes template-content entries for target hosts that have no
// node config row so every target host is accounted for in variant grouping.
func appendMissingTargetNodes(nodes []*appconfig.ConfigInfo, template *appconfig.ConfigInfo, configType string, targetHostNames map[uint]string) []*appconfig.ConfigInfo {
	present := make(map[uint]struct{}, len(nodes))
	for _, node := range nodes {
		if node.HostID != nil {
			present[*node.HostID] = struct{}{}
		}
	}
	missingIDs := make([]uint, 0)
	for hostID := range targetHostNames {
		if _, ok := present[hostID]; !ok {
			missingIDs = append(missingIDs, hostID)
		}
	}
	sort.Slice(missingIDs, func(i, j int) bool { return missingIDs[i] < missingIDs[j] })
	for _, hostID := range missingIDs {
		id := hostID
		nodes = append(nodes, &appconfig.ConfigInfo{
			HostID:     &id,
			HostName:   targetHostNames[hostID],
			ConfigType: appconfig.ConfigType(configType),
			FilePath:   template.FilePath,
			Content:    template.Content,
		})
	}
	return nodes
}

// normalizeConfigForVariantCompare 归一化配置内容用于变体分组比较：
// 统一换行与尾部空行，member-list 类配置再剥离 Hazelcast endpoint 差异。
// normalizeConfigForVariantCompare normalizes config content for variant grouping: line endings
// and trailing newlines are unified, and member-list configs additionally drop the
// host-specific Hazelcast endpoint.
func normalizeConfigForVariantCompare(configType string, content string) string {
	normalize := func(value string) string {
		return strings.TrimRight(strings.ReplaceAll(value, "\r\n", "\n"), "\n")
	}
	normalized := normalize(content)
	if appconfig.IsMemberListConfigType(appconfig.ConfigType(configType)) {
		normalized = normalize(appconfig.NormalizeHazelcastEndpoint(normalized))
	}
	return normalized
}

// groupNodeConfigsByContent 按归一化内容把节点配置分组成变体，每组带升序主机列表与代表内容。
// 与模板归一化一致的组以模板内容为代表；否则取组内最小 HostID 的节点内容。
// groupNodeConfigsByContent groups node configs into variants by normalized content, each carrying
// ascending host lists and a representative content: the template content when the group matches the
// template, otherwise the content of the node with the lowest HostID.
func groupNodeConfigsByContent(configType string, nodes []*appconfig.ConfigInfo, template *appconfig.ConfigInfo, targetHostNames map[uint]string) []*configVariantGroup {
	templateNormalized := ""
	if template != nil {
		templateNormalized = normalizeConfigForVariantCompare(configType, template.Content)
	}
	byContent := make(map[string][]*appconfig.ConfigInfo)
	order := make([]string, 0)
	for _, node := range nodes {
		normalized := normalizeConfigForVariantCompare(configType, node.Content)
		if _, ok := byContent[normalized]; !ok {
			order = append(order, normalized)
		}
		byContent[normalized] = append(byContent[normalized], node)
	}
	groups := make([]*configVariantGroup, 0, len(byContent))
	for _, normalized := range order {
		members := byContent[normalized]
		sort.SliceStable(members, func(i, j int) bool {
			return nodeConfigHostSortKey(members[i]) < nodeConfigHostSortKey(members[j])
		})
		group := &configVariantGroup{
			normalizedContent: normalized,
			matchesTemplate:   template != nil && normalized == templateNormalized,
		}
		if group.matchesTemplate {
			group.representativeContent = template.Content
		} else {
			group.representativeContent = members[0].Content
		}
		for _, node := range members {
			if node.HostID == nil {
				continue
			}
			group.hostIDs = append(group.hostIDs, *node.HostID)
			hostName := targetHostNames[*node.HostID]
			if hostName == "" {
				hostName = strings.TrimSpace(node.HostName)
			}
			if hostName == "" {
				hostName = fmt.Sprintf("host-%d", *node.HostID)
			}
			group.hostNames = append(group.hostNames, hostName)
		}
		groups = append(groups, group)
	}
	return groups
}

func firstGroupHostID(group *configVariantGroup) uint {
	if group == nil || len(group.hostIDs) == 0 {
		return ^uint(0)
	}
	return group.hostIDs[0]
}

// assignUncoveredTargetHosts 把没有被任何变体覆盖的目标主机并入首个变体（如模板缺失时
// 无节点配置行的主机），保持 hostIDs 升序与 hostNames 顺序一致。
// assignUncoveredTargetHosts folds target hosts not covered by any variant (e.g. a target
// host without a node config row when no template exists) into the first group, keeping
// hostIDs ascending and hostNames aligned.
func assignUncoveredTargetHosts(first *configVariantGroup, groups []*configVariantGroup, targetHostNames map[uint]string) {
	if first == nil || len(targetHostNames) == 0 {
		return
	}
	covered := make(map[uint]struct{}, len(targetHostNames))
	for _, group := range groups {
		for _, hostID := range group.hostIDs {
			covered[hostID] = struct{}{}
		}
	}
	missing := make([]uint, 0)
	for hostID := range targetHostNames {
		if _, ok := covered[hostID]; !ok {
			missing = append(missing, hostID)
		}
	}
	sort.Slice(missing, func(i, j int) bool { return missing[i] < missing[j] })
	for _, hostID := range missing {
		insertGroupHost(first, hostID, targetHostNames[hostID])
	}
}

func insertGroupHost(group *configVariantGroup, hostID uint, hostName string) {
	idx := sort.Search(len(group.hostIDs), func(i int) bool { return group.hostIDs[i] >= hostID })
	group.hostIDs = append(group.hostIDs, 0)
	copy(group.hostIDs[idx+1:], group.hostIDs[idx:])
	group.hostIDs[idx] = hostID
	group.hostNames = append(group.hostNames, "")
	copy(group.hostNames[idx+1:], group.hostNames[idx:])
	group.hostNames[idx] = hostName
}

func buildConfigMergeFile(input configMergeInput, targetContent string) ConfigMergeFile {
	mergedContent, conflicts := mergeConfigContents(input.ConfigType, input.VariantKey, input.BaseContent, input.LocalContent, targetContent)
	conflictCount := len(conflicts)
	return ConfigMergeFile{
		ConfigType:    input.ConfigType,
		TargetPath:    input.TargetPath,
		VariantKey:    input.VariantKey,
		HostIDs:       input.HostIDs,
		HostNames:     input.HostNames,
		IsDefault:     input.IsDefault,
		BaseContent:   input.BaseContent,
		LocalContent:  input.LocalContent,
		TargetContent: targetContent,
		MergedContent: mergedContent,
		ConflictCount: conflictCount,
		Resolved:      conflictCount == 0,
		Conflicts:     conflicts,
	}
}

func mergeConfigContents(configType, variantKey, baseContent, localContent, targetContent string) (string, []ConfigConflict) {
	baseLines := splitConfigLines(baseContent)
	localLines := splitConfigLines(localContent)
	targetLines := splitConfigLines(targetContent)
	maxLines := maxInt(len(baseLines), len(localLines), len(targetLines))
	if maxLines == 0 {
		return "", []ConfigConflict{}
	}

	mergedLines := make([]string, 0, maxLines)
	conflicts := make([]ConfigConflict, 0)
	currentConflict := configConflictAccumulator{}

	flushConflict := func() {
		if currentConflict.StartLine == 0 {
			return
		}
		conflict := currentConflict.toConflict(configType, variantKey)
		conflicts = append(conflicts, conflict)
		mergedLines = append(mergedLines, buildConflictMarker(conflict)...)
		currentConflict = configConflictAccumulator{}
	}

	for idx := 0; idx < maxLines; idx++ {
		baseLine := lineAt(baseLines, idx)
		localLine := lineAt(localLines, idx)
		targetLine := lineAt(targetLines, idx)

		if localLine == targetLine {
			flushConflict()
			mergedLines = append(mergedLines, localLine)
			continue
		}

		currentConflict.append(idx+1, baseLine, localLine, targetLine)
	}

	flushConflict()
	return strings.Join(mergedLines, "\n"), conflicts
}

type configConflictAccumulator struct {
	StartLine   int
	EndLine     int
	BaseLines   []string
	LocalLines  []string
	TargetLines []string
}

func (a *configConflictAccumulator) append(lineNumber int, baseLine, localLine, targetLine string) {
	if a.StartLine == 0 {
		a.StartLine = lineNumber
	}
	a.EndLine = lineNumber
	a.BaseLines = append(a.BaseLines, baseLine)
	a.LocalLines = append(a.LocalLines, localLine)
	a.TargetLines = append(a.TargetLines, targetLine)
}

func (a configConflictAccumulator) toConflict(configType, variantKey string) ConfigConflict {
	path := fmt.Sprintf("lines %d-%d", a.StartLine, a.EndLine)
	if a.StartLine == a.EndLine {
		path = fmt.Sprintf("line %d", a.StartLine)
	}
	id := fmt.Sprintf("%s:%d-%d", configType, a.StartLine, a.EndLine)
	if variantKey != "" {
		id = fmt.Sprintf("%s@%s:%d-%d", configType, variantKey, a.StartLine, a.EndLine)
	}
	return ConfigConflict{
		ID:          id,
		ConfigType:  configType,
		Path:        path,
		BaseValue:   strings.Join(a.BaseLines, "\n"),
		LocalValue:  strings.Join(a.LocalLines, "\n"),
		TargetValue: strings.Join(a.TargetLines, "\n"),
		Status:      ConfigConflictPending,
	}
}

func buildConflictMarker(conflict ConfigConflict) []string {
	return []string{
		fmt.Sprintf("<<<<<<< LOCAL [%s]", conflict.ID),
		conflict.LocalValue,
		"||||||| BASE",
		conflict.BaseValue,
		"=======",
		conflict.TargetValue,
		fmt.Sprintf(">>>>>>> TARGET [%s]", conflict.ID),
	}
}

// containsConflictMarkers 判断合并结果里是否仍残留三方冲突标记。
// containsConflictMarkers reports whether merged content still carries three-way conflict markers.
func containsConflictMarkers(content string) bool {
	return strings.Contains(content, "<<<<<<< LOCAL") || strings.Contains(content, ">>>>>>> TARGET")
}

func splitConfigLines(content string) []string {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	if normalized == "" {
		return nil
	}
	return strings.Split(normalized, "\n")
}

func lineAt(lines []string, idx int) string {
	if idx < 0 || idx >= len(lines) {
		return ""
	}
	return lines[idx]
}

func maxInt(values ...int) int {
	result := 0
	for _, value := range values {
		if value > result {
			result = value
		}
	}
	return result
}

// MergeStrategy 指定批量解决合并冲突时选用的版本来源。
// MergeStrategy selects which side wins when bulk-resolving merge conflicts.
type MergeStrategy string

const (
	// MergeStrategyKeepLocal 对所有未决冲突保留本地配置内容。
	// MergeStrategyKeepLocal keeps the local config content for every pending conflict.
	MergeStrategyKeepLocal MergeStrategy = "keep-local"
	// MergeStrategyUseTarget 对所有未决冲突采用目标版本包内配置内容。
	// MergeStrategyUseTarget takes the target package config content for every pending conflict.
	MergeStrategyUseTarget MergeStrategy = "use-target"
)

// visualDeleteSentinel 与前端合并编辑器保持一致：resolved_value 取该值表示该行被用户删除。
// visualDeleteSentinel mirrors the frontend merge editor: this resolved_value means the line was dropped.
const visualDeleteSentinel = "__ST_UPGRADE_DELETE_LINE__"

// ParseMergeStrategy 校验并返回合并冲突批量解决策略。
// ParseMergeStrategy validates and returns a bulk conflict-resolution strategy.
func ParseMergeStrategy(value string) (MergeStrategy, error) {
	switch MergeStrategy(strings.TrimSpace(value)) {
	case MergeStrategyKeepLocal:
		return MergeStrategyKeepLocal, nil
	case MergeStrategyUseTarget:
		return MergeStrategyUseTarget, nil
	default:
		return "", fmt.Errorf("invalid merge strategy %q: expected %q or %q", value, value, MergeStrategyKeepLocal)
	}
}

// ApplyMergeStrategy 按策略批量解决合并计划中所有未决冲突，并重建 merged_content，
// 使结果满足 plan create 的 ready 契约（无冲突标记残留）。
// ApplyMergeStrategy bulk-resolves every pending conflict of the merge plan with the
// chosen side and rebuilds merged_content so the result satisfies the plan-create
// ready contract (no leftover conflict markers).
func ApplyMergeStrategy(plan *ConfigMergePlan, strategy MergeStrategy) error {
	if plan == nil {
		return fmt.Errorf("config merge plan is required")
	}
	if strategy != MergeStrategyKeepLocal && strategy != MergeStrategyUseTarget {
		return fmt.Errorf("invalid merge strategy %q", strategy)
	}
	for index := range plan.Files {
		file := &plan.Files[index]
		conflictsByID := make(map[string]*ConfigConflict, len(file.Conflicts))
		for conflictIndex := range file.Conflicts {
			conflict := &file.Conflicts[conflictIndex]
			conflictsByID[conflict.ID] = conflict
			if conflict.Status == ConfigConflictPending {
				// 未决冲突按策略选定整段内容。
				// Pending conflicts take the whole side selected by the strategy.
				if strategy == MergeStrategyKeepLocal {
					conflict.ResolvedValue = conflict.LocalValue
				} else {
					conflict.ResolvedValue = conflict.TargetValue
				}
				conflict.Status = ConfigConflictResolved
			}
		}
		file.MergedContent = resolveMergedMarkers(file.MergedContent, conflictsByID)
		pending := 0
		for _, conflict := range file.Conflicts {
			if conflict.Status != ConfigConflictResolved && conflict.LocalValue != conflict.TargetValue {
				pending++
			}
		}
		file.ConflictCount = pending
		file.Resolved = pending == 0
	}
	total := 0
	for _, file := range plan.Files {
		total += file.ConflictCount
	}
	plan.ConflictCount = total
	plan.HasConflicts = total > 0
	plan.Ready = total == 0
	return nil
}

// resolveMergedMarkers 用各冲突的解决值替换 merged_content 中的三方冲突标记块；
// 未决且无 resolved_value 的块保持原样，避免静默写错配置。
// resolveMergedMarkers replaces three-way conflict marker blocks in merged_content
// with each conflict's resolved value; blocks that stay unresolved keep their
// markers instead of silently writing wrong config.
func resolveMergedMarkers(mergedContent string, conflictsByID map[string]*ConfigConflict) string {
	lines := splitConfigLines(mergedContent)
	out := make([]string, 0, len(lines))
	for index := 0; index < len(lines); index++ {
		line := lines[index]
		id, ok := conflictMarkerID(line, "<<<<<<< LOCAL [")
		if !ok {
			out = append(out, line)
			continue
		}
		// 跳过整个标记块直到匹配的 TARGET 结尾行。
		// Skip the whole marker block up to the matching TARGET end line.
		end := index
		for end < len(lines) {
			endID, endOK := conflictMarkerID(lines[end], ">>>>>>> TARGET [")
			if endOK && endID == id {
				break
			}
			end++
		}
		if end >= len(lines) {
			// 标记块不完整时保守保留原行。
			// Keep the original line when the marker block is incomplete.
			out = append(out, line)
			continue
		}
		conflict := conflictsByID[id]
		if conflict != nil && conflict.Status == ConfigConflictResolved && conflict.ResolvedValue != visualDeleteSentinel {
			resolved := strings.TrimRight(conflict.ResolvedValue, "\n")
			if resolved != "" {
				out = append(out, strings.Split(resolved, "\n")...)
			}
		} else {
			// 未解决的块原样保留，交由服务端契约继续拦截。
			// Unresolved blocks are preserved so the server-side contract still blocks them.
			out = append(out, lines[index:end+1]...)
		}
		index = end
	}
	return strings.Join(out, "\n")
}

// conflictMarkerID 从 <<<<<<< LOCAL [id] / >>>>>>> TARGET [id] 行提取冲突编号。
// conflictMarkerID extracts the conflict ID from marker lines like
// <<<<<<< LOCAL [id] or >>>>>>> TARGET [id].
func conflictMarkerID(line, prefix string) (string, bool) {
	if !strings.HasPrefix(line, prefix) || !strings.HasSuffix(line, "]") {
		return "", false
	}
	return strings.TrimSuffix(strings.TrimPrefix(line, prefix), "]"), true
}

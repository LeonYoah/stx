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

import (
	"context"
	"errors"

	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
)

var ErrSeatunnelConfigMissing = errors.New("config: cluster has no seatunnel.yaml in STX; initialize cluster configs first")

type EventReportSettings struct {
	URL               string
	Headers           map[string]string
	ReportNonTerminal bool
}

type EventReportNodeResult struct {
	ConfigID uint   `json:"config_id"`
	HostID   *uint  `json:"host_id,omitempty"`
	Template bool   `json:"template"`
	Changed  bool   `json:"changed"`
	Pushed   bool   `json:"pushed"`
	Pending  bool   `json:"pending"`
	Error    string `json:"error,omitempty"`
}

type EventReportApplyResult struct {
	Configs []EventReportNodeResult `json:"configs"`
}

type k8sAppTemplateSource interface {
	IsKubernetesApplicationTemplate(ctx context.Context, clusterID uint) bool
}

func PatchSeatunnelYAMLEventReport(rawYAML, callbackURL, authToken string, reportNonTerminal bool) (string, error) {
	return k8s.PatchSeatunnelYAMLEventReport(rawYAML, callbackURL, authToken, reportNonTerminal)
}

func PatchEventReportHTTP(content string, settings *EventReportSettings) (string, error) {
	if settings == nil {
		return k8s.PatchEventReportHTTPYAML(content, "", nil, false, true)
	}
	return k8s.PatchEventReportHTTPYAML(content, settings.URL, settings.Headers, settings.ReportNonTerminal, false)
}

func (s *Service) ApplyEventReportConfig(ctx context.Context, clusterID uint, settings *EventReportSettings, userID uint) (*EventReportApplyResult, error) {
	if s.k8sConfigMapSource != nil && s.k8sConfigMapSource.IsKubernetesCluster(ctx, clusterID) {
		if detector, ok := s.k8sConfigMapSource.(k8sAppTemplateSource); ok && detector.IsKubernetesApplicationTemplate(ctx, clusterID) {
			return &EventReportApplyResult{
				Configs: []EventReportNodeResult{{Template: true, Changed: true, Pushed: true}},
			}, nil
		}
		files, err := s.k8sConfigMapSource.ReadK8sConfigMapByID(ctx, clusterID)
		if err != nil {
			return nil, err
		}
		base, ok := files["seatunnel.yaml"]
		if !ok {
			return nil, ErrSeatunnelConfigMissing
		}
		outcome := EventReportNodeResult{Template: true}
		patched, patchErr := PatchEventReportHTTP(base, settings)
		if patchErr != nil {
			outcome.Error = patchErr.Error()
			return &EventReportApplyResult{Configs: []EventReportNodeResult{outcome}}, nil
		}
		if patched != base {
			outcome.Changed = true
			if err := s.k8sConfigMapSource.WriteK8sConfigMapFileByID(ctx, clusterID, "seatunnel.yaml", patched); err != nil {
				outcome.Error = err.Error()
			} else {
				outcome.Pushed = true
			}
		}
		return &EventReportApplyResult{Configs: []EventReportNodeResult{outcome}}, nil
	}

	configs, err := s.repo.ListByCluster(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	comment := locale.Pick(ctx, "开启 SeaTunnel 事件上报", "Enable SeaTunnel event reporting to STX")
	if settings == nil {
		comment = locale.Pick(ctx, "关闭 SeaTunnel 事件上报", "Disable SeaTunnel event reporting to STX")
	}
	result := &EventReportApplyResult{Configs: []EventReportNodeResult{}}
	for _, item := range configs {
		if item == nil || item.ConfigType != ConfigTypeSeatunnel {
			continue
		}
		base := item.Content.String()
		if item.HasPendingPush() {
			base = item.PendingContent.String()
		}
		outcome := EventReportNodeResult{ConfigID: item.ID, HostID: item.HostID, Template: item.IsTemplate()}
		patched, patchErr := PatchEventReportHTTP(base, settings)
		if patchErr != nil {
			outcome.Error = patchErr.Error()
			result.Configs = append(result.Configs, outcome)
			continue
		}
		if patched == base && !item.HasPendingPush() {
			result.Configs = append(result.Configs, outcome)
			continue
		}
		outcome.Changed = true
		info, updateErr := s.Update(ctx, item.ID, &UpdateConfigRequest{Content: patched, Comment: comment}, userID)
		switch {
		case updateErr != nil:
			outcome.Error = updateErr.Error()
		case info != nil && info.PushError != "":
			outcome.Pending = true
			outcome.Error = info.PushError
		default:
			outcome.Pushed = !outcome.Template
		}
		result.Configs = append(result.Configs, outcome)
	}
	if len(result.Configs) == 0 {
		return nil, ErrSeatunnelConfigMissing
	}
	return result, nil
}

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

package monitoring

import (
	"testing"

	"github.com/LeonYoah/stx/internal/apps/monitor"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDeleteAlertInstancesOnlyRemovesEndedAlerts(t *testing.T) {
	service, repo, _, ctx := setupMonitoringAlertPolicyService(t)
	now := time.Now().UTC()
	firing := &SyncAlertEpisode{Scope: "task", TaskID: 1, RuleKey: "job_failed", Status: SyncAlertEpisodeFiring, FirstFiredAt: now}
	ended := &SyncAlertEpisode{Scope: "task", TaskID: 2, RuleKey: "job_failed", Status: SyncAlertEpisodeResolved, FirstFiredAt: now, ResolvedAt: &now}
	require.NoError(t, repo.CreateSyncAlertEpisode(ctx, firing))
	require.NoError(t, repo.CreateSyncAlertEpisode(ctx, ended))
	old := now.Add(-48 * time.Hour)
	remoteEnded := &RemoteAlertRecord{Fingerprint: "fp1", StartsAt: 100, Status: "firing", EndsAt: old.Unix(), LastReceivedAt: old}
	remoteLive := &RemoteAlertRecord{Fingerprint: "fp2", StartsAt: 200, Status: "firing", LastReceivedAt: now}
	require.NoError(t, repo.db.Create(remoteEnded).Error)
	require.NoError(t, repo.db.Create(remoteLive).Error)

	require.NoError(t, repo.db.Create(&NotificationDelivery{SourceKey: "remote:fp1:100", ChannelID: 1, EventType: string(NotificationDeliveryEventTypeFiring), Status: string(NotificationDeliveryStatusSent)}).Error)
	require.NoError(t, repo.db.Create(&AlertState{SourceType: AlertSourceTypeMetric, SourceKey: "remote:fp2:200", HandlingStatus: AlertHandlingStatusClosed}).Error)
	endedKey := buildSyncAlertSourceKey(ended.ID)
	firingKey := buildSyncAlertSourceKey(firing.ID)
	data, err := service.DeleteAlertInstances(ctx, []string{endedKey, firingKey, "remote:fp1:100", "remote:fp2:200", "bogus", "remote:none:1"})
	require.NoError(t, err)
	got := map[string]AlertInstanceDeleteResultCode{}
	for _, r := range data.Results {
		got[r.ID] = r.Result
	}
	require.Equal(t, AlertInstanceDeleteResultDeleted, got[endedKey])
	require.Equal(t, AlertInstanceDeleteResultActive, got[firingKey])
	require.Equal(t, AlertInstanceDeleteResultDeleted, got["remote:fp1:100"])
	require.Equal(t, AlertInstanceDeleteResultActive, got["remote:fp2:200"])
	require.Equal(t, AlertInstanceDeleteResultInvalidID, got["bogus"])
	require.Equal(t, AlertInstanceDeleteResultNotFound, got["remote:none:1"])
	require.Equal(t, 2, data.Deleted)
	var deliveries int64
	require.NoError(t, repo.db.Model(&NotificationDelivery{}).Where("source_key = ?", "remote:fp1:100").Count(&deliveries).Error)
	require.Zero(t, deliveries)

	_, err = service.DeleteAlertInstances(ctx, nil)
	require.ErrorIs(t, err, ErrAlertInstanceBatchInvalid)
}

func TestUnresolvedLocalAlertEventIDsSkipsNonAlertableEvents(t *testing.T) {
	service, _, _, ctx := setupMonitoringAlertPolicyService(t)
	now := time.Now().UTC()
	unresolved, err := service.UnresolvedLocalAlertEventIDs(ctx, []monitor.ProcessEvent{
		{ID: 1, EventType: monitor.EventTypeCrashed, CreatedAt: now},
		{ID: 2, EventType: monitor.EventTypeNodeRecovered, CreatedAt: now},
	})
	require.NoError(t, err)
	require.Contains(t, unresolved, uint(1))
	require.NotContains(t, unresolved, uint(2))
}

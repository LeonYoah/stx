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
	"context"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/utils/secretbox"
)

func TestSchedulerConnectionTokenEncryptedAtRestAndDecryptedForClient(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()
	created, err := service.CreateSchedulerConnection(ctx, &SchedulerConnectionRequest{
		Name:    "dolphin",
		Kind:    SchedulerKindDolphin,
		BaseURL: "http://dolphin.example.com",
		Token:   "dolphin-secret-token",
	}, 1)
	if err != nil {
		t.Fatalf("CreateSchedulerConnection failed: %v", err)
	}
	if created.Token != "" || !created.TokenSet {
		t.Fatalf("create response must only expose token_set metadata: %+v", created)
	}
	stored, err := service.repo.GetSchedulerConnectionByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("reload scheduler connection failed: %v", err)
	}
	if !strings.HasPrefix(stored.Token, secretbox.EncryptedPrefix) || strings.Contains(stored.Token, "dolphin-secret-token") {
		t.Fatalf("scheduler token was not encrypted at rest: %q", stored.Token)
	}
	client, _, err := service.dolphinClient(ctx, created.ID)
	if err != nil {
		t.Fatalf("dolphinClient failed: %v", err)
	}
	if client.token != "dolphin-secret-token" {
		t.Fatalf("dolphin client did not receive decrypted token: %q", client.token)
	}
}

func TestLegacyPlaintextSchedulerTokenStillBuildsClient(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()
	conn := &SchedulerConnection{
		Name:     "legacy-dolphin",
		Kind:     SchedulerKindDolphin,
		BaseURL:  "http://dolphin.example.com",
		Token:    "legacy-plain-token",
		APIStyle: SchedulerAPIStyleAuto,
	}
	if err := service.repo.CreateSchedulerConnection(ctx, conn); err != nil {
		t.Fatalf("create legacy scheduler connection failed: %v", err)
	}
	client, _, err := service.dolphinClient(ctx, conn.ID)
	if err != nil {
		t.Fatalf("dolphinClient failed: %v", err)
	}
	if client.token != "legacy-plain-token" {
		t.Fatalf("legacy plaintext token was not passed through, got %q", client.token)
	}
}

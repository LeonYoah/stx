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

package cluster

import (
	"context"
	"os"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/timex"
)

const engineLocationQueryTimeout = 2 * time.Second

func (s *Service) EngineLocation(ctx context.Context, clusterID uint) *time.Location {
	if s == nil || clusterID == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, engineLocationQueryTimeout)
		defer cancel()
	}
	if s.repo != nil {
		if c, err := s.repo.GetByID(ctx, clusterID, false); err == nil && c != nil && c.IsKubernetes() {
			if loc := timex.LoadIANA(os.Getenv("STX_SEATUNNEL_TIMEZONE")); loc != nil {
				return loc
			}
			return time.UTC
		}
	}
	if s.hostProvider == nil {
		return nil
	}
	if _, hostInfo, err := s.pickSTXJavaProxyNode(ctx, clusterID); err == nil && hostInfo != nil {
		if loc := timex.LoadIANA(hostInfo.Timezone); loc != nil {
			return loc
		}
	}
	nodes, err := s.GetNodes(ctx, clusterID)
	if err != nil {
		return nil
	}
	for _, node := range nodes {
		if node == nil {
			continue
		}
		if node.Role != NodeRoleMaster && node.Role != NodeRoleMasterWorker {
			continue
		}
		hostInfo, err := s.hostProvider.GetHostByID(ctx, node.HostID)
		if err != nil || hostInfo == nil {
			continue
		}
		if loc := timex.LoadIANA(hostInfo.Timezone); loc != nil {
			return loc
		}
	}
	return nil
}

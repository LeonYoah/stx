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

import {AuthService} from './auth/index';
import {ProjectService} from './project/index';
import {DashboardService} from './dashboard/index';
import {
  AdminUserService,
  AdminTokenService,
  AdminRetentionService,
} from './admin/index';
import {HostService} from './host/index';
import {ClusterService, ClusterScaleService} from './cluster/index';
import {AuditService} from './audit/index';
import {installerService} from './installer/index';
import {pluginService} from './plugin/index';
import {ConfigService} from './config/index';
import * as MonitorService from './monitor/index';
import {MonitoringService} from './monitoring/index';
import * as DiscoveryService from './discovery/index';
import {StUpgradeService} from './st-upgrade/index';
import {DiagnosticsService} from './diagnostics/index';
import {SyncService} from './sync/index';
import {troubleshootingService} from './troubleshooting/index';
import {CapabilityService} from './capability/index';
import {SelfUpgradeService} from './self-upgrade/index';


const services = {
  auth: AuthService,

  capability: CapabilityService,

  project: ProjectService,

  dashboard: DashboardService,

  adminUser: AdminUserService,

  adminToken: AdminTokenService,

  adminRetention: AdminRetentionService,

  host: HostService,

  cluster: ClusterService,

  clusterScale: ClusterScaleService,

  audit: AuditService,

  installer: installerService,

  plugin: pluginService,

  config: ConfigService,

  monitor: MonitorService,

  monitoring: MonitoringService,

  diagnostics: DiagnosticsService,

  sync: SyncService,

  discovery: DiscoveryService,

  stUpgrade: StUpgradeService,

  troubleshooting: troubleshootingService,

  selfUpgrade: SelfUpgradeService,
};

export default services;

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

export {SelfUpgradeService} from './self-upgrade.service';
export type {
  AgentNodeUpgrade,
  AgentVersionInfo,
  AssetState,
  CheckResult,
  ExecutionMode,
  ProcessRestart,
  RestartPlanInfo,
  RolloutAgentsPayload,
  StageState,
  StagedBundleCandidate,
  StatusResponse,
  StepState,
  TaskState,
  UpgradeHistoryRecord,
} from './types';
export {SelfUpgradeApiError} from './types';
export {summarizeAgentNodes, agentNodeTone} from './agent-nodes';
export type {AgentNodeSummary, AgentNodeTone} from './agent-nodes';
export {
  buildExecutePayload,
  countUpgradeNodes,
  restartingProcesses,
} from './execute';
export type {
  ExecutePayload,
  RestartingProcess,
  UpgradeNodeCounts,
} from './execute';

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

export type EngineEventLabelKey =
  | 'jobFailed'
  | 'jobRecovered'
  | 'status'
  | 'schema'
  | 'schemaAdd'
  | 'schemaDrop'
  | 'schemaUpdate'
  | 'delay'
  | 'lifecycle'
  | 'lifecycleStarted'
  | 'lifecycleRunning'
  | 'lifecycleFinished'
  | 'lifecycleFailed'
  | 'lifecycleEnumeratorOpen'
  | 'lifecycleEnumeratorClose'
  | 'lifecycleReaderOpen'
  | 'lifecycleReaderClose'
  | 'lifecycleWriterOpen'
  | 'lifecycleWriterClose'
  | 'other';

export type JobStatusLabelKey =
  | 'running'
  | 'finished'
  | 'failed'
  | 'failing'
  | 'canceled'
  | 'cancelRequested'
  | 'cancelling'
  | 'doingSavepoint'
  | 'savepointDone'
  | 'savepointFailed'
  | 'scheduled'
  | 'pending'
  | 'other';


export function engineEventLabelKey(eventType: string): EngineEventLabelKey {
  const value = eventType.trim().toUpperCase();
  if (value === 'JOB_STATUS') {
    return 'status';
  }
  if (value === 'READER_MESSAGE_DELAYED') {
    return 'delay';
  }
  if (value === 'LIFECYCLE_STARTED') {
    return 'lifecycleStarted';
  }
  if (value === 'LIFECYCLE_RUNNING') {
    return 'lifecycleRunning';
  }
  if (value === 'LIFECYCLE_FINISHED') {
    return 'lifecycleFinished';
  }
  if (value === 'LIFECYCLE_FAILED') {
    return 'lifecycleFailed';
  }
  if (value === 'LIFECYCLE_ENUMERATOR_OPEN') {
    return 'lifecycleEnumeratorOpen';
  }
  if (value === 'LIFECYCLE_ENUMERATOR_CLOSE') {
    return 'lifecycleEnumeratorClose';
  }
  if (value === 'LIFECYCLE_READER_OPEN') {
    return 'lifecycleReaderOpen';
  }
  if (value === 'LIFECYCLE_READER_CLOSE') {
    return 'lifecycleReaderClose';
  }
  if (value === 'LIFECYCLE_WRITER_OPEN') {
    return 'lifecycleWriterOpen';
  }
  if (value === 'LIFECYCLE_WRITER_CLOSE') {
    return 'lifecycleWriterClose';
  }
  if (value.startsWith('LIFECYCLE_')) {
    return 'lifecycle';
  }
  if (value === 'SCHEMA_CHANGE_ADD_COLUMN' || value === 'ADD_COLUMN' || value.endsWith('ADD_COLUMNS')) {
    return 'schemaAdd';
  }
  if (value === 'SCHEMA_CHANGE_DROP_COLUMN' || value === 'DROP_COLUMN' || value.endsWith('DROP_COLUMNS')) {
    return 'schemaDrop';
  }
  if (
    value === 'SCHEMA_CHANGE_UPDATE_COLUMN' ||
    value === 'UPDATE_COLUMN' ||
    value.endsWith('UPDATE_COLUMNS') ||
    value.endsWith('MODIFY_COLUMN') ||
    value.endsWith('MODIFY_COLUMNS') ||
    value.includes('ALTER')
  ) {
    return 'schemaUpdate';
  }
  if (value.startsWith('SCHEMA_CHANGE') || value === 'SCHEMA_CHANGE') {
    return 'schema';
  }
  return 'other';
}

export function dashboardAnnotationLabelKey(kind: string, title = ''): EngineEventLabelKey {
  if (kind === 'schema_change') {
    const head = title.split('·')[0] ?? title;
    return engineEventLabelKey(head);
  }
  if (kind === 'job_failed') {
    return 'jobFailed';
  }
  if (kind === 'job_recovered') {
    return 'jobRecovered';
  }
  return 'other';
}

export function jobStatusLabelKey(value: string): JobStatusLabelKey {
  const normalized = value.trim().toUpperCase();
  if (normalized === 'RUNNING') {
    return 'running';
  }
  if (normalized === 'FINISHED' || normalized === 'SUCCESS' || normalized === 'COMPLETED') {
    return 'finished';
  }
  if (normalized === 'FAILED' || normalized === 'ERROR') {
    return 'failed';
  }
  if (normalized === 'FAILING') {
    return 'failing';
  }
  if (normalized === 'CANCELED' || normalized === 'CANCELLED') {
    return 'canceled';
  }
  if (normalized === 'CANCEL_REQUESTED') {
    return 'cancelRequested';
  }
  if (normalized === 'CANCELLING' || normalized === 'CANCELING') {
    return 'cancelling';
  }
  if (normalized === 'DOING_SAVEPOINT') {
    return 'doingSavepoint';
  }
  if (normalized === 'SAVEPOINT_DONE') {
    return 'savepointDone';
  }
  if (normalized === 'SAVEPOINT_FAILED') {
    return 'savepointFailed';
  }
  if (normalized === 'SCHEDULED') {
    return 'scheduled';
  }
  if (normalized === 'PENDING' || normalized === 'CREATED' || normalized === 'SUBMITTED') {
    return 'pending';
  }
  return 'other';
}

export function delayMilliseconds(payload: unknown): number | null {
  if (!payload || typeof payload !== 'object') {
    return null;
  }
  const value = (payload as Record<string, unknown>).delay_ms;
  const parsed = Number(value);
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : null;
}


export function checkpointStatusLabelKey(value: string): 'completed' | 'failed' | 'running' | 'other' {
  const normalized = value.trim().toUpperCase();
  if (normalized === 'COMPLETED' || normalized === 'SUCCESS' || normalized === 'FINISHED') {
    return 'completed';
  }
  if (normalized === 'FAILED' || normalized === 'ERROR') {
    return 'failed';
  }
  if (normalized === 'RUNNING' || normalized === 'IN_PROGRESS' || normalized === 'SAVING') {
    return 'running';
  }
  return 'other';
}

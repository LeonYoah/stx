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
    return engineEventLabelKey(title);
  }
  if (kind === 'job_failed') {
    return 'jobFailed';
  }
  if (kind === 'job_recovered') {
    return 'jobRecovered';
  }
  return 'other';
}

export function jobStatusLabelKey(value: string): 'running' | 'finished' | 'failed' | 'canceled' | 'pending' | 'other' {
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
  if (normalized === 'CANCELED' || normalized === 'CANCELLED') {
    return 'canceled';
  }
  if (normalized === 'PENDING' || normalized === 'CREATED' || normalized === 'SUBMITTED') {
    return 'pending';
  }
  return 'other';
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

export type PartialErrorKey =
  | 'calendar'
  | 'annotations'
  | 'read'
  | 'write'
  | 'read_bytes'
  | 'write_bytes'
  | 'written'
  | 'cdc'
  | 'ckpt_duration'
  | 'ckpt_failed'
  | 'busy'
  | 'backpressure'
  | 'jobs'
  | 'partial';

const PARTIAL_ERROR_KEYS: Record<string, PartialErrorKey> = {
  calendar: 'calendar',
  annotations: 'annotations',
  read: 'read',
  write: 'write',
  read_bytes: 'read_bytes',
  write_bytes: 'write_bytes',
  written: 'written',
  cdc: 'cdc',
  ckpt_duration: 'ckpt_duration',
  ckpt_failed: 'ckpt_failed',
  busy: 'busy',
  backpressure: 'backpressure',
  jobs: 'jobs',
};

export function formatPartialErrorKeys(keys: string[]): PartialErrorKey[] {
  return keys.map((key) => PARTIAL_ERROR_KEYS[key] ?? 'partial');
}

import { createHash } from 'node:crypto';

import { stableStringify } from '../contract/json.js';

export function sha256Json(value: unknown): string {
  return createHash('sha256').update(stableStringify(value), 'utf8').digest('hex');
}

export function sha256Text(value: string): string {
  return createHash('sha256').update(value, 'utf8').digest('hex');
}

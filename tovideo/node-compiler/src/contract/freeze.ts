/**
 * Small deep-freeze helpers. They freeze object graphs, not closures: a
 * function captured by a frozen object can still close over mutable state, so
 * third-party algorithm purity remains a trust boundary, not a proof.
 */

import { defineOwn } from './json.js';

function isFreezable(value: unknown): value is object {
  return value !== null && (typeof value === 'object' || typeof value === 'function');
}

export function deepFreeze<T>(value: T, seen: WeakSet<object> = new WeakSet()): T {
  if (!isFreezable(value)) return value;
  if (seen.has(value)) return value;
  seen.add(value);
  Object.freeze(value);
  for (const key of Object.getOwnPropertyNames(value)) {
    const descriptor = Object.getOwnPropertyDescriptor(value, key);
    if (descriptor === undefined || !('value' in descriptor)) continue;
    deepFreeze(descriptor.value, seen);
  }
  return value;
}

/**
 * Copies plain objects/arrays recursively, keeps functions and class instances
 * by reference, then deep-freezes the copy. Used when a registry takes
 * ownership of a caller-owned definition or algorithm descriptor.
 */
export function cloneAndFreeze<T>(value: T): T {
  return deepFreeze(cloneValue(value));
}

function cloneValue<T>(value: T): T {
  if (Array.isArray(value)) return value.map((item) => cloneValue(item)) as T;
  if (isPlainRecord(value)) {
    const result: Record<string, unknown> = Object.getPrototypeOf(value) === null
      ? Object.create(null) as Record<string, unknown>
      : {};
    for (const [key, child] of Object.entries(value)) defineOwn(result, key, cloneValue(child));
    return result as T;
  }
  return value;
}

function isPlainRecord(value: unknown): value is Record<string, unknown> {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) return false;
  const prototype = Object.getPrototypeOf(value);
  return prototype === Object.prototype || prototype === null;
}

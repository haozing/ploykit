/**
 * JSON safety utilities. Public DTOs must survive a real JSON round trip:
 * no undefined, functions, NaN, Infinity, bigint, class instances or cycles.
 */
export type JsonPrimitive = string | number | boolean | null;
export type JsonValue = JsonPrimitive | JsonValue[] | { [key: string]: JsonValue };
export type JsonObject = { [key: string]: JsonValue };

/** Structural check used by every layer; deliberately lives in contract. */
export function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return false;
  const prototype = Object.getPrototypeOf(value);
  return prototype === Object.prototype || prototype === null;
}

/**
 * True when `key` collides with the object prototype chain (`__proto__`,
 * `constructor`, `toString`, ...). Caller-controlled ids and names use this
 * gate before they may enter any dictionary.
 */
export function isUnsafeKey(key: string): boolean {
  return key === 'prototype' || Object.prototype.hasOwnProperty.call(Object.prototype, key);
}

/**
 * Defines an own enumerable data property without consulting inherited
 * setters (`__proto__`) or inherited accessors.
 */
export function defineOwn(target: object, key: string, value: unknown): void {
  Object.defineProperty(target, key, {
    value,
    writable: true,
    enumerable: true,
    configurable: true,
  });
}

export class JsonSafetyError extends Error {
  override readonly name = 'JsonSafetyError';
  readonly path: string;

  constructor(path: string, reason: string) {
    super(`Value at ${path} is not JSON-safe: ${reason}`);
    this.path = path;
  }
}

function visit(value: unknown, path: string, seen: WeakSet<object>): void {
  if (value === null) return;
  const kind = typeof value;
  if (kind === 'string' || kind === 'boolean') return;
  if (kind === 'number') {
    if (!Number.isFinite(value as number)) {
      throw new JsonSafetyError(path, 'numbers must be finite (NaN/Infinity are not portable)');
    }
    return;
  }
  if (kind === 'undefined') throw new JsonSafetyError(path, 'undefined must be omitted, not stored');
  if (kind === 'bigint') throw new JsonSafetyError(path, 'bigint must be normalized before publication');
  if (kind === 'function') throw new JsonSafetyError(path, 'functions cannot enter a snapshot');
  if (kind === 'symbol') throw new JsonSafetyError(path, 'symbols cannot enter a snapshot');
  if (kind !== 'object') throw new JsonSafetyError(path, `unsupported type ${kind}`);

  const object = value as object;
  if (seen.has(object)) throw new JsonSafetyError(path, 'circular reference');
  seen.add(object);
  try {
    if (Array.isArray(object)) {
      for (let index = 0; index < object.length; index += 1) {
        if (!(index in object)) throw new JsonSafetyError(`${path}[${index}]`, 'sparse arrays are not valid JSON');
        visit(object[index], `${path}[${index}]`, seen);
      }
      return;
    }
    const prototype = Object.getPrototypeOf(object);
    if (prototype !== Object.prototype && prototype !== null) {
      throw new JsonSafetyError(path, 'only plain objects may enter a snapshot');
    }
    for (const [key, child] of Object.entries(object)) {
      visit(child, `${path}.${key}`, seen);
    }
  } finally {
    seen.delete(object);
  }
}

export function assertJsonSafe(value: unknown, path = '$'): asserts value is JsonValue {
  visit(value, path, new WeakSet<object>());
}

/**
 * Deep-clones a JSON value into its canonical form: object keys are sorted,
 * `-0` becomes `0`, and any value that cannot survive a JSON round trip is
 * rejected. Canonical values are byte-stable and deep-equal after a real
 * serialize/parse round trip.
 */
export function canonicalizeJson(value: unknown, path = '$'): JsonValue {
  return canonicalizeValue(value, path, new WeakSet<object>());
}

function canonicalizeValue(value: unknown, path: string, seen: WeakSet<object>): JsonValue {
  if (value === null) return null;
  const kind = typeof value;
  if (kind === 'string' || kind === 'boolean') return value as string | boolean;
  if (kind === 'number') {
    const number = value as number;
    if (!Number.isFinite(number)) {
      throw new JsonSafetyError(path, 'numbers must be finite (NaN/Infinity are not portable)');
    }
    return Object.is(number, -0) ? 0 : number;
  }
  if (kind === 'undefined') throw new JsonSafetyError(path, 'undefined must be omitted, not stored');
  if (kind === 'bigint') throw new JsonSafetyError(path, 'bigint must be normalized before publication');
  if (kind === 'function') throw new JsonSafetyError(path, 'functions cannot enter a snapshot');
  if (kind === 'symbol') throw new JsonSafetyError(path, 'symbols cannot enter a snapshot');
  if (kind !== 'object') throw new JsonSafetyError(path, `unsupported type ${kind}`);

  const object = value as object;
  if (seen.has(object)) throw new JsonSafetyError(path, 'circular reference');
  seen.add(object);
  try {
    if (Array.isArray(object)) {
      const items: JsonValue[] = [];
      for (let index = 0; index < object.length; index += 1) {
        if (!(index in object)) throw new JsonSafetyError(`${path}[${index}]`, 'sparse arrays are not valid JSON');
        items.push(canonicalizeValue(object[index], `${path}[${index}]`, seen));
      }
      return items;
    }
    const prototype = Object.getPrototypeOf(object);
    if (prototype !== Object.prototype && prototype !== null) {
      throw new JsonSafetyError(path, 'only plain objects may enter a snapshot');
    }
    const result: JsonObject = {};
    for (const key of Object.keys(object).sort()) {
      defineOwn(result, key, canonicalizeValue((object as Record<string, unknown>)[key], `${path}.${key}`, seen));
    }
    return result;
  } finally {
    seen.delete(object);
  }
}

function canonicalize(value: JsonValue): string {
  if (value === null) return 'null';
  if (typeof value === 'string') return JSON.stringify(value);
  if (typeof value === 'number') return JSON.stringify(value);
  if (typeof value === 'boolean') return value ? 'true' : 'false';
  if (Array.isArray(value)) return `[${value.map(canonicalize).join(',')}]`;
  const keys = Object.keys(value).sort();
  return `{${keys.map((key) => `${JSON.stringify(key)}:${canonicalize(value[key] as JsonValue)}`).join(',')}}`;
}

/**
 * Deterministic serialization for hashing. Object keys are sorted, array order
 * is preserved, and every value is verified to be JSON-safe first.
 */
export function stableStringify(value: unknown): string {
  assertJsonSafe(value);
  return canonicalize(value);
}

export function deepCloneJson<T extends JsonValue>(value: T): T {
  return canonicalizeJson(value) as T;
}

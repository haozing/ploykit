import type { Diagnostic, DiagnosticPhase } from './diagnostics.js';
import { diagnostic } from './diagnostics.js';
import { defineOwn } from './json.js';

/**
 * Tiny strict schema combinators. They are deliberately boring: no coercion,
 * no defaults, no unknown fields, and every failure carries a stable code and
 * a JSON path. Used for untrusted inputs (provider snapshots, artifact JSON)
 * so the compiler and its parser agree on exactly one shape.
 */

export interface SchemaIssue {
  readonly code: string;
  readonly path: string;
  readonly message: string;
  readonly detail?: string;
}

export interface SchemaContext {
  readonly issues: SchemaIssue[];
  readonly code: string;
  fail(path: string, message: string, detail?: string): void;
}

export interface Schema<T> {
  parse(value: unknown, path: string, context: SchemaContext): T | undefined;
}

export type ObjectShape = Readonly<Record<string, Schema<unknown>>>;
export type Infer<S> = S extends Schema<infer T> ? T : never;

function createContext(code: string): SchemaContext {
  const issues: SchemaIssue[] = [];
  return {
    issues,
    code,
    fail(path, message, detail) {
      issues.push({ code, path, message, ...(detail !== undefined ? { detail } : {}) });
    },
  };
}

export interface ValidateOptions {
  phase?: DiagnosticPhase;
  code?: string;
}

export interface ValidationResult<T> {
  readonly value?: T;
  readonly diagnostics: Diagnostic[];
}

/** Runs a schema over an untrusted value and turns issues into diagnostics. */
export function validateWith<T>(
  schema: Schema<T>,
  value: unknown,
  options: ValidateOptions = {},
): ValidationResult<T> {
  const context = createContext(options.code ?? 'SCHEMA_INVALID');
  const parsed = schema.parse(value, '$', context);
  const phase = options.phase ?? 'boundary';
  const diagnostics = context.issues.map((issue) => diagnostic({
    code: issue.code,
    phase,
    path: issue.path,
    message: issue.message,
    ...(issue.detail !== undefined ? { detail: issue.detail } : {}),
  }));
  return {
    ...(parsed !== undefined ? { value: parsed } : {}),
    diagnostics,
  };
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) return false;
  const prototype = Object.getPrototypeOf(value);
  return prototype === Object.prototype || prototype === null;
}

export interface ObjectOptions {
  optional?: readonly string[];
  /** Reject fields that are not declared. Defaults to true. */
  strict?: boolean;
  /** Override the issue code for this node. */
  code?: string;
}

export function object(shape: ObjectShape, options: ObjectOptions = {}): Schema<Record<string, unknown>> {
  const optional = new Set(options.optional ?? []);
  return {
    parse(value, path, context) {
      if (!isPlainObject(value)) {
        context.fail(path, 'Expected an object.');
        return undefined;
      }
      const before = context.issues.length;
      if (options.strict !== false) {
        for (const key of Object.keys(value)) {
          if (!Object.hasOwn(shape, key)) {
            context.fail(`${path}.${key}`, `Unknown field "${key}".`);
          }
        }
      }
      const result: Record<string, unknown> = {};
      for (const [key, schema] of Object.entries(shape)) {
        const fieldPath = `${path}.${key}`;
        const fieldValue = Object.hasOwn(value, key) ? value[key] : undefined;
        if (fieldValue === undefined) {
          if (!optional.has(key)) context.fail(fieldPath, `Missing required field "${key}".`);
          continue;
        }
        const parsed = schema.parse(fieldValue, fieldPath, context);
        if (parsed !== undefined) defineOwn(result, key, parsed);
      }
      return context.issues.length === before ? result : undefined;
    },
  };
}

export interface ArrayOptions {
  minLength?: number;
  maxLength?: number;
}

export function array<T>(item: Schema<T>, options: ArrayOptions = {}): Schema<T[]> {
  return {
    parse(value, path, context) {
      if (!Array.isArray(value)) {
        context.fail(path, 'Expected an array.');
        return undefined;
      }
      const before = context.issues.length;
      if (options.minLength !== undefined && value.length < options.minLength) {
        context.fail(path, `Expected at least ${options.minLength} item(s).`);
      }
      if (options.maxLength !== undefined && value.length > options.maxLength) {
        context.fail(path, `Expected at most ${options.maxLength} item(s).`);
      }
      const result: T[] = [];
      value.forEach((entry, index) => {
        const parsed = item.parse(entry, `${path}[${index}]`, context);
        if (parsed !== undefined) result.push(parsed);
      });
      return context.issues.length === before ? result : undefined;
    },
  };
}

export interface StringOptions {
  nonEmpty?: boolean;
  values?: readonly string[];
  pattern?: RegExp;
  patternMessage?: string;
}

export function string(options: StringOptions = {}): Schema<string> {
  return {
    parse(value, path, context) {
      if (typeof value !== 'string') {
        context.fail(path, 'Expected a string.');
        return undefined;
      }
      if (options.nonEmpty === true && value.trim().length === 0) {
        context.fail(path, 'String cannot be empty.');
        return undefined;
      }
      if (options.values !== undefined && !options.values.includes(value)) {
        context.fail(path, `Unsupported value "${value}".`, `Allowed: ${options.values.join(', ')}.`);
        return undefined;
      }
      if (options.pattern !== undefined && !options.pattern.test(value)) {
        context.fail(path, options.patternMessage ?? `Value "${value}" has an unsupported shape.`);
        return undefined;
      }
      return value;
    },
  };
}

export interface NumberOptions {
  integer?: boolean;
  safeInteger?: boolean;
  min?: number;
  max?: number;
  positive?: boolean;
}

export function number(options: NumberOptions = {}): Schema<number> {
  return {
    parse(value, path, context) {
      if (typeof value !== 'number' || !Number.isFinite(value)) {
        context.fail(path, 'Expected a finite number.');
        return undefined;
      }
      if (options.integer === true && !Number.isInteger(value)) {
        context.fail(path, 'Expected an integer.');
        return undefined;
      }
      if (options.safeInteger === true && !Number.isSafeInteger(value)) {
        context.fail(path, 'Expected a safe integer.');
        return undefined;
      }
      if (options.positive === true && value <= 0) {
        context.fail(path, 'Expected a positive number.');
        return undefined;
      }
      if (options.min !== undefined && value < options.min) {
        context.fail(path, `Value must be >= ${options.min}.`);
        return undefined;
      }
      if (options.max !== undefined && value > options.max) {
        context.fail(path, `Value must be <= ${options.max}.`);
        return undefined;
      }
      return Object.is(value, -0) ? 0 : value;
    },
  };
}

export function boolean(): Schema<boolean> {
  return {
    parse(value, path, context) {
      if (typeof value !== 'boolean') {
        context.fail(path, 'Expected a boolean.');
        return undefined;
      }
      return value;
    },
  };
}

export function literal<T extends string | number | boolean | null>(expected: T): Schema<T> {
  return {
    parse(value, path, context) {
      if (value !== expected) {
        context.fail(path, `Expected ${JSON.stringify(expected)}.`);
        return undefined;
      }
      return expected;
    },
  };
}

export function record<T>(valueSchema: Schema<T>): Schema<Record<string, T>> {
  return {
    parse(value, path, context) {
      if (!isPlainObject(value)) {
        context.fail(path, 'Expected an object record.');
        return undefined;
      }
      const before = context.issues.length;
      const result: Record<string, T> = {};
      for (const key of Object.keys(value)) {
        const parsed = valueSchema.parse(value[key], `${path}.${key}`, context);
        if (parsed !== undefined) defineOwn(result, key, parsed);
      }
      return context.issues.length === before ? result : undefined;
    },
  };
}

export function discriminatedUnion(
  discriminant: string,
  variants: Readonly<Record<string, Schema<unknown>>>,
): Schema<unknown> {
  return {
    parse(value, path, context) {
      if (!isPlainObject(value)) {
        context.fail(path, 'Expected an object.');
        return undefined;
      }
      const tag = Object.hasOwn(value, discriminant) ? value[discriminant] : undefined;
      if (typeof tag !== 'string') {
        context.fail(`${path}.${discriminant}`, `Expected a string discriminant "${discriminant}".`);
        return undefined;
      }
      const variant = Object.hasOwn(variants, tag) ? variants[tag] : undefined;
      if (variant === undefined) {
        context.fail(`${path}.${discriminant}`, `Unsupported "${discriminant}" value "${tag}".`, `Allowed: ${Object.keys(variants).join(', ')}.`);
        return undefined;
      }
      return variant.parse(value, path, context);
    },
  };
}

/**
 * A schema with an extra cross-field check. The check runs only when the base
 * shape parsed successfully.
 */
export function refine<T>(schema: Schema<T>, check: (value: T, path: string, context: SchemaContext) => void): Schema<T> {
  return {
    parse(value, path, context) {
      const parsed = schema.parse(value, path, context);
      if (parsed === undefined) return undefined;
      const before = context.issues.length;
      check(parsed, path, context);
      return context.issues.length === before ? parsed : undefined;
    },
  };
}

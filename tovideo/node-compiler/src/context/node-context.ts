import type { NodeContext } from '../contract/context.js';
import { MAX_TYPE_SCALE } from '../contract/context.js';
import type { Diagnostic } from '../contract/diagnostics.js';
import { diagnostic } from '../contract/diagnostics.js';
import { isPlainObject } from '../contract/json.js';
import { isRational } from '../contract/rational.js';
import { sha256Json } from './hash.js';
import { isValidTypeScale } from './type-scale.js';

/**
 * Node Context is pure data. It is validated here, never mutated, and hashed
 * into provenance so a replay can prove it saw the same inputs.
 */
export function validateNodeContext(value: unknown): Diagnostic[] {
  const diagnostics: Diagnostic[] = [];
  const error = (code: string, path: string, message: string): void => {
    diagnostics.push(diagnostic({ code, phase: 'context', path, message }));
  };

  if (!isPlainObject(value)) {
    error('CONTEXT_INVALID', '$', 'Node context must be an object.');
    return diagnostics;
  }
  const context = value as Record<string, unknown>;

  const viewport = context.viewport;
  if (!isPlainObject(viewport)) {
    error('CONTEXT_INVALID', '$.viewport', 'Viewport must be an object.');
  } else {
    for (const key of ['width', 'height'] as const) {
      const size = viewport[key];
      if (typeof size !== 'number' || !Number.isFinite(size) || size <= 0) {
        error('CONTEXT_INVALID', `$.viewport.${key}`, 'Viewport size must be a positive finite number.');
      }
    }
    for (const key of Object.keys(viewport)) {
      if (key !== 'width' && key !== 'height') error('CONTEXT_UNKNOWN_FIELD', `$.viewport.${key}`, `Unknown viewport field "${key}".`);
    }
  }

  if (!isRational(context.frameRate) || context.frameRate.numerator <= 0) {
    error('CONTEXT_INVALID', '$.frameRate', 'Frame rate must be a positive rational with safe integer parts.');
  }

  const styleRef = context.styleRef;
  if (!isPlainObject(styleRef) || typeof styleRef.name !== 'string' || styleRef.name.trim().length === 0
    || typeof styleRef.version !== 'string' || styleRef.version.trim().length === 0) {
    error('CONTEXT_INVALID', '$.styleRef', 'styleRef must be { name, version } with non-empty strings.');
  }

  if (typeof context.algorithmSetVersion !== 'string' || context.algorithmSetVersion.trim().length === 0) {
    error('CONTEXT_INVALID', '$.algorithmSetVersion', 'algorithmSetVersion must be a non-empty string.');
  }

  if (!Number.isSafeInteger(context.seed)) {
    error('CONTEXT_INVALID', '$.seed', 'seed must be a safe integer.');
  }

  if (context.assetSnapshotRef !== undefined && (typeof context.assetSnapshotRef !== 'string' || context.assetSnapshotRef.trim().length === 0)) {
    error('CONTEXT_INVALID', '$.assetSnapshotRef', 'assetSnapshotRef must be a non-empty string when present.');
  }

  if (context.typeScale !== undefined && !isValidTypeScale(context.typeScale)) {
    error('CONTEXT_INVALID', '$.typeScale', `typeScale must be a finite number in (0, ${MAX_TYPE_SCALE}] when present.`);
  }

  for (const key of Object.keys(context)) {
    if (!['viewport', 'frameRate', 'styleRef', 'algorithmSetVersion', 'seed', 'assetSnapshotRef', 'typeScale'].includes(key)) {
      error('CONTEXT_UNKNOWN_FIELD', `$.${key}`, `Unknown node context field "${key}".`);
    }
  }

  return diagnostics;
}

export function hashNodeContext(context: NodeContext): string {
  // `typeScale` joins the hash only when it is set: a context that never named
  // it must keep hashing to what every already-published artifact recorded.
  return sha256Json({
    viewport: context.viewport,
    frameRate: context.frameRate,
    styleRef: context.styleRef,
    algorithmSetVersion: context.algorithmSetVersion,
    seed: context.seed,
    assetSnapshotRef: context.assetSnapshotRef ?? null,
    ...(context.typeScale !== undefined ? { typeScale: context.typeScale } : {}),
  });
}

import type { NodeArtifact } from '../contract/artifact.js';
import type { Capability, CapabilitySet } from '../contract/capabilities.js';
import { missingCapabilities } from '../contract/capabilities.js';
import type { Diagnostic } from '../contract/diagnostics.js';
import { diagnostic } from '../contract/diagnostics.js';
import { isPlainObject } from '../contract/json.js';
import { CAPABILITIES } from '../contract/vocabulary.js';
import type { AnimationBackend } from './animation.js';
import type { AssetResolver } from './assets.js';
import type { RenderBackend } from './render.js';

export interface ContractCheckResult {
  ok: boolean;
  diagnostics: Diagnostic[];
}

function fail(code: string, path: string, message: string, detail?: string): Diagnostic {
  return diagnostic({ code, phase: 'backend', path, message, ...(detail !== undefined ? { detail } : {}) });
}

function checkCapabilities(value: unknown, path: string): Diagnostic[] {
  if (!isPlainObject(value)) return [fail('SPI_CAPABILITIES_INVALID', path, 'capabilities() must return an object.')];
  const diagnostics: Diagnostic[] = [];
  for (const key of ['required', 'optional'] as const) {
    const list = value[key];
    if (!Array.isArray(list) || list.some((item) => typeof item !== 'string')) {
      diagnostics.push(fail('SPI_CAPABILITIES_INVALID', `${path}.${key}`, `${key} must be an array of capability strings.`));
      continue;
    }
    const unknown = list.filter((item) => !(CAPABILITIES as readonly string[]).includes(item));
    if (unknown.length > 0) {
      diagnostics.push(fail(
        'SPI_CAPABILITIES_INVALID',
        `${path}.${key}`,
        `Unknown capabilit${unknown.length === 1 ? 'y' : 'ies'}: ${unknown.join(', ')}.`,
      ));
    }
  }
  return diagnostics;
}

function readBackendCapabilities(
  backend: { capabilities(): unknown },
  path: string,
): { value: unknown; diagnostics: Diagnostic[] } {
  try {
    const value = backend.capabilities();
    return { value, diagnostics: checkCapabilities(value, path) };
  } catch (error) {
    return {
      value: undefined,
      diagnostics: [fail(
        'SPI_CAPABILITIES_INVALID',
        path,
        'capabilities() threw while reading backend capabilities.',
        error instanceof Error ? error.message : String(error),
      )],
    };
  }
}

/**
 * Shared AnimationBackend contract check. External adapters can call this in
 * their own test suites; the core never imports the adapter.
 */
export async function checkAnimationBackendContract(
  backend: AnimationBackend,
  artifact: NodeArtifact,
  target: unknown = {},
): Promise<ContractCheckResult> {
  const capabilities = readBackendCapabilities(backend, '$.capabilities');
  const diagnostics = [...capabilities.diagnostics];
  let session: Awaited<ReturnType<AnimationBackend['createSession']>> | undefined;
  try {
    session = await backend.createSession({ artifact, target, assets: { resolve: () => undefined } });
    if (session.frameCount !== artifact.temporal.frameCount) {
      diagnostics.push(fail(
        'SPI_FRAME_COUNT_MISMATCH',
        '$.session.frameCount',
        `Session frameCount ${session.frameCount} does not match artifact frameCount ${artifact.temporal.frameCount}.`,
      ));
    }
    const supported = isPlainObject(capabilities.value) && Array.isArray(capabilities.value.required)
      ? capabilities.value.required as Capability[]
      : [];
    const missing = missingCapabilities(artifact.requirements, supported);
    if (missing.length > 0) {
      diagnostics.push(fail(
        'SPI_SILENT_DEGRADATION',
        '$.requirements',
        'Animation backend accepted the artifact while missing required capabilities.',
        `Missing: ${missing.join(', ')}. It must reject or explicitly report a degradation.`,
      ));
    }
    const frames = [0, Math.floor(artifact.temporal.frameCount / 2), Math.max(0, artifact.temporal.frameCount - 1)];
    for (const frame of frames) {
      await session.seek(frame);
    }
  } catch (error) {
    diagnostics.push(fail(
      'SPI_ANIMATION_SESSION_FAILED',
      '$.session',
      'Animation session failed during the contract check.',
      error instanceof Error ? error.message : String(error),
    ));
  } finally {
    if (session !== undefined) {
      try {
        await session.destroy();
      } catch (error) {
        diagnostics.push(fail(
          'SPI_ANIMATION_SESSION_FAILED',
          '$.session.destroy',
          'Animation session destroy failed during the contract check.',
          error instanceof Error ? error.message : String(error),
        ));
      }
    }
  }
  return { ok: diagnostics.every((item) => item.severity !== 'error'), diagnostics };
}

/**
 * Shared RenderBackend contract check. It verifies shape and that a backend
 * which cannot satisfy `requirements` rejects or reports a failure instead of
 * silently producing partial output.
 */
export async function checkRenderBackendContract(
  backend: RenderBackend,
  artifact: NodeArtifact,
  assets: AssetResolver = { resolve: () => undefined },
  target: unknown = {},
): Promise<ContractCheckResult> {
  const capabilities = readBackendCapabilities(backend, '$.capabilities');
  const diagnostics = [...capabilities.diagnostics];
  try {
    const supported = isPlainObject(capabilities.value) && Array.isArray(capabilities.value.required)
      ? capabilities.value.required as Capability[]
      : [];
    const missing = missingCapabilities(artifact.requirements, supported);
    const result = await backend.render({ artifact, target, assets });
    if (isPlainObject(result) && typeof result.ok === 'boolean' && typeof result.frameCount === 'number') {
      if (result.ok && result.frameCount !== artifact.temporal.frameCount) {
        diagnostics.push(fail(
          'SPI_FRAME_COUNT_MISMATCH',
          '$.render.frameCount',
          `Backend reported ${result.frameCount} frames, artifact has ${artifact.temporal.frameCount}.`,
        ));
      }
      if (result.ok && missing.length > 0) {
        diagnostics.push(fail(
          'SPI_SILENT_DEGRADATION',
          '$.requirements',
          'Backend accepted the artifact while missing required capabilities.',
          `Missing: ${missing.join(', ')}. It must reject or explicitly report a degradation.`,
        ));
      }
      if (!result.ok && result.error === undefined) {
        diagnostics.push(fail('SPI_ERROR_MISSING', '$.render.error', 'A failed render must carry a diagnostic.'));
      }
    } else {
      diagnostics.push(fail('SPI_RENDER_RESULT_INVALID', '$.render', 'render() must return { ok, frameCount }.'));
    }
  } catch (error) {
    diagnostics.push(fail(
      'SPI_RENDER_FAILED',
      '$.render',
      'Render backend threw during the contract check.',
      error instanceof Error ? error.message : String(error),
    ));
  }
  return { ok: diagnostics.every((item) => item.severity !== 'error'), diagnostics };
}

/** Exposed for adapters that want to assert their declared capabilities. */
export function checkRequiredCapabilities(artifact: NodeArtifact, supported: Capability[]): Capability[] {
  return missingCapabilities(artifact.requirements, supported);
}

export type { CapabilitySet };

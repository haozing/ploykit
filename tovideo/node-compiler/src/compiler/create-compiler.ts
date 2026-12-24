import type { CompileResult } from '../contract/artifact.js';
import { diagnostic } from '../contract/diagnostics.js';
import { isPlainObject } from '../contract/json.js';
import type { MeasurementSnapshot } from '../contract/measurements.js';
import type { SemanticCapabilityCatalog } from '../contract/semantics.js';
import type { AlgorithmRegistrySet } from '../registry/algorithm-set.js';
import { buildSemanticCatalogs, describeSealedCapabilities } from '../registry/semantic-catalog.js';
import type { NodeDefinitionRegistry } from '../scene/definitions.js';
import type { ShapeDefinitionRegistry } from '../scene/shapes.js';
import { createDefaultShapeRegistry } from '../scene/shape-library.js';
import type { AssetProvider } from '../spi/assets.js';
import type { MeasurementProvider } from '../spi/measurements.js';
import { compileNode } from './node.js';
import { createDefaultAlgorithmRegistrySet, DEFAULT_COMPILER_DEFAULTS } from './defaults.js';
import type { CanvasInsets, CompilerDefaults, CompilerServices } from './types.js';
import { createDefaultDefinitionRegistry } from '../scene/definitions.js';

export interface CreateNodeCompilerOptions {
  services: {
    assets: AssetProvider;
    measurements: MeasurementProvider;
    /** Omit to get the built-in registries with the default algorithm set. */
    algorithms?: AlgorithmRegistrySet;
    definitions?: NodeDefinitionRegistry;
    /** Omit for arrow/bracket/badge; the registry is sealed with the compiler. */
    shapes?: ShapeDefinitionRegistry;
    /** Optional root-level safe-band policy (pixels); see `CanvasInsets`. */
    canvasInsetPolicy?: CanvasInsets;
  };
  defaults?: Partial<CompilerDefaults>;
}

/**
 * The Agent-facing surface. Ports and registries are injected here, once. The
 * compiler snapshots and seals its world at construction, then exposes only
 * `compile`: no registries, no defaults, no services.
 */
export interface NodeCompiler {
  compile(intent: unknown, context: unknown): Promise<CompileResult>;
  /**
   * The semantic capability catalog published by one Algorithm Set. The set
   * must be named explicitly so a compiler holding several sets can never
   * return the wrong vocabulary.
   */
  describeCapabilities(algorithmSetVersion: string): SemanticCapabilityCatalog;
}

function assertProvider(name: string, provider: unknown, method: string): void {
  if (provider === null || typeof provider !== 'object' || typeof (provider as Record<string, unknown>)[method] !== 'function') {
    throw new TypeError(`createNodeCompiler requires services.${name} with a ${method}() method.`);
  }
}

function assertCanvasInsetPolicy(policy: unknown): void {
  if (policy === null || typeof policy !== 'object') {
    throw new TypeError('createNodeCompiler: services.canvasInsetPolicy must be an object with top/right/bottom/left.');
  }
  for (const edge of ['top', 'right', 'bottom', 'left'] as const) {
    const value = (policy as Record<string, unknown>)[edge];
    if (typeof value !== 'number' || !Number.isFinite(value) || value < 0) {
      throw new TypeError(`createNodeCompiler: services.canvasInsetPolicy.${edge} must be a finite non-negative number.`);
    }
  }
}

function internalFailure(error: unknown): CompileResult {
  const failure = diagnostic({
    code: 'COMPILER_INTERNAL',
    phase: 'intent',
    path: '$',
    message: 'Compile failed with an unexpected internal error.',
    detail: error instanceof Error ? `${error.name}: ${error.message}` : String(error),
  });
  return { ok: false, errors: [failure], diagnostics: [failure] };
}

/**
 * The root retry only applies to the exact shape `compileNode` expands from a
 * template: an explicit definition with a template, no children and no layout.
 * Anything else keeps its first (and only) result.
 */
function rootTemplateDefinition(
  intent: unknown,
  definitions: NodeDefinitionRegistry,
  defaultDefinition: string,
) {
  if (!isPlainObject(intent)) return undefined;
  const definitionName = typeof intent.definition === 'string' ? intent.definition : defaultDefinition;
  if (intent.children !== undefined || intent.layout !== undefined) return undefined;
  try {
    return definitions.get(definitionName).template !== undefined
      ? definitions.get(definitionName)
      : undefined;
  } catch {
    return undefined;
  }
}

export function createNodeCompiler(options: CreateNodeCompilerOptions): NodeCompiler {
  if (options === null || typeof options !== 'object' || options.services === undefined) {
    throw new TypeError('createNodeCompiler requires a services object.');
  }
  assertProvider('assets', options.services.assets, 'prepare');
  assertProvider('measurements', options.services.measurements, 'measure');
  assertProvider('measurements', options.services.measurements, 'identity');
  let canvasInsetPolicy: CanvasInsets | undefined;
  if (options.services.canvasInsetPolicy !== undefined) {
    assertCanvasInsetPolicy(options.services.canvasInsetPolicy);
    canvasInsetPolicy = Object.freeze({ ...options.services.canvasInsetPolicy });
  }

  const algorithms = options.services.algorithms ?? createDefaultAlgorithmRegistrySet();
  const definitions = options.services.definitions ?? createDefaultDefinitionRegistry();
  const shapes = options.services.shapes ?? createDefaultShapeRegistry();

  if (algorithms.setVersions().length === 0) {
    throw new Error('createNodeCompiler: the provided algorithm registry defines no algorithm set.');
  }

  const defaults: CompilerDefaults = {
    definition: options.defaults?.definition ?? DEFAULT_COMPILER_DEFAULTS.definition,
    motionMood: options.defaults?.motionMood ?? DEFAULT_COMPILER_DEFAULTS.motionMood,
    strictTotality: options.defaults?.strictTotality ?? DEFAULT_COMPILER_DEFAULTS.strictTotality,
  };

  // Snapshot the world: no later registration, no object mutation and no
  // registry access can change what this compiler resolves. Catalogs are built
  // from the pre-seal registries, then everything (including the catalogs)
  // becomes read-only.
  const catalogs = buildSemanticCatalogs({
    algorithms,
    definitions,
    extraEntries: shapes.entries().map((shape) => ({
      family: 'shape',
      name: shape.name,
      summary: shape.description,
      targets: [...shape.anchors],
      inputSchema: shape.inputs,
      implementation: { name: shape.name, version: shape.version },
    })),
  });
  definitions.seal();
  algorithms.seal();
  shapes.seal();

  const services: CompilerServices = {
    assets: options.services.assets,
    measurements: options.services.measurements,
    algorithms,
    definitions,
    shapes,
    catalogs,
  };
  if (canvasInsetPolicy !== undefined) services.canvasInsetPolicy = canvasInsetPolicy;

  return {
    async compile(intent: unknown, context: unknown): Promise<CompileResult> {
      try {
        let snapshot: MeasurementSnapshot | undefined;
        const first = await compileNode({
          services,
          defaults,
          intent,
          context,
          onMeasurements: (value) => {
            snapshot = value;
          },
        });
        // Bounded template feedback: at most one extra expansion. It runs when
        // the first pass truncated, or when the definition opted into
        // `measurementFeedback` so its template can size frames from real
        // metrics even on an otherwise successful pass. A failed feedback pass
        // is returned as-is; the original truncation keeps its detail.
        const rootDefinition = rootTemplateDefinition(intent, definitions, defaults.definition);
        const truncated = !first.ok && first.errors.some((item) => item.code === 'TEXT_TRUNCATED');
        const feedback = rootDefinition?.measurementFeedback === true;
        if (snapshot === undefined || rootDefinition === undefined || (!truncated && !feedback)) {
          return first;
        }
        const retried: CompileResult = await compileNode({
          services,
          defaults,
          intent,
          context,
          templateMeasurements: snapshot.texts,
        });
        if (retried.ok) return retried;
        if (first.ok) return retried;
        const exhausted = diagnostic({
          code: 'TEXT_MEASURE_RETRY_EXHAUSTED',
          phase: 'definition',
          path: '$.template',
          message: 'A fixed-frame template still truncates its text after one measurement-informed retry.',
          detail: [
            `first=${first.errors.map((item) => `${item.code}@${item.path}`).join(',')}`,
            `retry=${retried.errors.map((item) => `${item.code}@${item.path}`).join(',')}`,
          ].join(' '),
          severity: 'warning',
          degraded: true,
        });
        return {
          ok: false,
          errors: retried.errors,
          diagnostics: [exhausted, ...retried.diagnostics],
        };
      } catch (error) {
        return internalFailure(error);
      }
    },
    describeCapabilities: describeSealedCapabilities(catalogs),
  };
}

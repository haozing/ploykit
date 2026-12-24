import { createNodeCompiler } from 'semantic-node-compiler';
import type { CompileResult, Diagnostic, NodeCompiler, NodeContext, NodeIntent } from 'semantic-node-compiler';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';
import { createResvgMeasurementProvider } from 'measurement-resvg';

import type { MeasurementMode } from './types.js';

let fakeCompiler: NodeCompiler | undefined;
let realCompiler: NodeCompiler | undefined;

/**
 * Build the compiler once per measurement backend. The compiler seals its
 * world at construction, so reuse is safe. `resvg` measures real ink widths;
 * `fake` is a fast deterministic approximation for tests.
 */
function compiler(mode: MeasurementMode): NodeCompiler {
  if (mode === 'resvg') {
    realCompiler ??= createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createResvgMeasurementProvider(),
      },
    });
    return realCompiler;
  }
  fakeCompiler ??= createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
    },
  });
  return fakeCompiler;
}

function unexpectedFailure(_error: unknown): CompileResult {
  const failure: Diagnostic = {
    code: 'COMPILER_INTERNAL',
    phase: 'intent',
    severity: 'error',
    path: '$',
    message: 'Compilation failed with an unexpected internal error.',
  };
  // The compiler normally converts throws into diagnostics; this is the last
  // guard so a review call never rejects.
  return { ok: false, errors: [failure], diagnostics: [failure] };
}

/** Compiles an intent through public entries only and never throws. */
export async function compileNodeIntent(
  intent: NodeIntent,
  context: NodeContext,
  providedCompiler?: NodeCompiler,
  measurement: MeasurementMode = 'fake',
): Promise<CompileResult> {
  try {
    return await (providedCompiler ?? compiler(measurement)).compile(intent, context);
  } catch (error) {
    return unexpectedFailure(error);
  }
}

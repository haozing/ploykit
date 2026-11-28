// Smoke test for the one published package: import it by its SUBPATH names,
// build a compiler out of those imports, and compile a real definition from the
// open pack. If the exports map or a re-export were wrong, this fails.
import assert from 'node:assert/strict';

import { createNodeCompiler } from './dist/index.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from './dist/testing.js';
import { createExplainerDefinitionRegistry } from './dist/packs/explainer.js';

const context = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'studio-default@4',
  seed: 42,
};

const registry = createExplainerDefinitionRegistry();
const definitions = [...registry.entries()];
assert.ok(definitions.length >= 20, `the open explainer vocabulary is present (${definitions.length} definitions)`);

const compiler = createNodeCompiler({
  services: {
    assets: createFakeAssetProvider(),
    measurements: createFakeMeasurementProvider(),
    definitions: registry,
  },
});

const result = await compiler.compile(
  { specVersion: '5', nodeId: 'hero', definition: 'hero-title', inputs: { title: 'tovideo' } },
  context,
);

assert.equal(result.ok, true, JSON.stringify(result.errors ?? result.diagnostics ?? []));
assert.equal(result.artifact?.nodeId, 'hero', 'the artifact is for the compiled node');

console.log(`tovideo umbrella: hero-title compiled through the subpaths (${definitions.length} explainer definitions)`);

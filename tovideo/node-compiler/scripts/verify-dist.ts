/**
 * Dist-entry conformance suite.
 *
 * The north-star audit proved a set of counterexamples against the source
 * tree. This script proves the same behaviours through the *published* entry
 * points only (`dist/index.js`, `dist/algorithms.js`, `dist/artifacts.js`,
 * `dist/testing.js`, `dist/spi/index.js`): a consumer that installs the package
 * never sees `src/`.
 *
 * Run after `npm run build`:
 *
 *   npx tsx scripts/verify-dist.ts
 *
 * Exits non-zero if any check fails.
 */

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

import {
  DEFAULT_ALGORITHM_SET_VERSION,
  createNodeCompiler,
  type CompileResult,
  type NodeArtifact,
} from '../dist/index.js';
import {
  AlgorithmRegistrySet,
  createConnectResolver,
  createDefaultDefinitionRegistry,
  createDefaultStyleExpander,
  createDrawPreset,
  createFadeInPreset,
  createFlowOverlayLayoutResolver,
  createHandDrawnStyleExpander,
  createTimelineDagResolver,
  type RelationResolver,
} from '../dist/algorithms.js';
import {
  ArtifactError,
  type ArtifactBundle,
  parseArtifact,
  parseBundle,
  serializeArtifact,
  validateArtifact,
  validateBundle,
} from '../dist/artifacts.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../dist/testing.js';
import { missingCapabilities } from '../dist/spi/index.js';

const CONTEXT = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: DEFAULT_ALGORITHM_SET_VERSION,
  seed: 42,
};

/** Two rectangles, one connector, fade-in + draw: no pixel frame anywhere. */
const MINIMAL_INTENT = {
  specVersion: '5',
  nodeId: 'dist-minimal',
  children: [
    { id: 'a', type: 'rect', fill: 'accent' },
    { id: 'b', type: 'rect', fill: '#dcfce7' },
  ],
  relations: [{ id: 'flow', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' }, avoid: 'none' }],
  motions: [
    { id: 'cards', preset: 'fade-in', target: ['a', 'b'] },
    { id: 'draw', preset: 'draw', target: 'flow', after: ['a.enter.end', 'b.enter.end'] },
  ],
};

/** Minimal declaration metadata for implementations registered by this suite. */
function testSemantics(
  family: 'layout' | 'relation' | 'temporal' | 'motion' | 'style',
  name: string,
) {
  return { semantics: [{ family, name, summary: `${family} ${name} registered by the dist conformance suite.` }] };
}

/** The default algorithm set, built from the public Algorithm SDK only. */
function createDefaultAlgorithms(): AlgorithmRegistrySet {
  const algorithms = new AlgorithmRegistrySet();
  algorithms.layout.register('flow-overlay', 'v1', createFlowOverlayLayoutResolver(), testSemantics('layout', 'flow-overlay'));
  algorithms.relation.register('connect', 'v1', createConnectResolver(), testSemantics('relation', 'connect'));
  algorithms.temporal.register('timeline-dag', 'v1', createTimelineDagResolver(), testSemantics('temporal', 'timeline-dag'));
  algorithms.motion.register('fade-in', 'v1', createFadeInPreset(), testSemantics('motion', 'fade-in'));
  algorithms.motion.register('draw', 'v1', createDrawPreset(), testSemantics('motion', 'draw'));
  algorithms.style.register('default', '1', createDefaultStyleExpander(), testSemantics('style', 'default'));
  algorithms.style.register('hand-drawn', 'v1', createHandDrawnStyleExpander(), testSemantics('style', 'hand-drawn'));
  algorithms.defineSet({
    version: DEFAULT_ALGORITHM_SET_VERSION,
    selections: {
      layout: { 'flow-overlay': 'v1' },
      relation: { connect: 'v1' },
      temporal: { 'timeline-dag': 'v1' },
      motion: { 'fade-in': 'v1', draw: 'v1' },
      style: { default: '1', 'hand-drawn': 'v1' },
    },
  });
  return algorithms;
}

interface CompilerOverrides {
  assets?: ReturnType<typeof createFakeAssetProvider>;
  measurements?: ReturnType<typeof createFakeMeasurementProvider>;
  algorithms?: AlgorithmRegistrySet;
}

function createConformanceCompiler(overrides: CompilerOverrides = {}) {
  return createNodeCompiler({
    services: {
      assets: overrides.assets ?? createFakeAssetProvider(),
      measurements: overrides.measurements ?? createFakeMeasurementProvider(),
      algorithms: overrides.algorithms ?? createDefaultAlgorithms(),
      definitions: createDefaultDefinitionRegistry(),
    },
  });
}

function artifactOf(result: CompileResult): NodeArtifact {
  if (!result.ok) {
    throw new Error(`expected ok, got: ${result.errors.map((item) => `${item.code}@${item.path}`).join(', ')}`);
  }
  return result.artifact;
}

function failureOf(result: CompileResult): Extract<CompileResult, { ok: false }> {
  if (result.ok) throw new Error('expected compilation to fail, but it produced an artifact');
  return result;
}

function bundleOf(result: CompileResult): ArtifactBundle {
  if (!result.ok) {
    throw new Error(`expected ok, got: ${result.errors.map((item) => `${item.code}@${item.path}`).join(', ')}`);
  }
  return { artifact: result.artifact, children: result.children };
}

function errorDiagnostics(diagnostics: readonly { severity: string }[]): { code: string; path: string; severity: string }[] {
  return diagnostics.filter((item) => item.severity === 'error') as { code: string; path: string; severity: string }[];
}

function hasArtifact(result: CompileResult): boolean {
  return Object.hasOwn(result, 'artifact');
}

interface Check {
  id: string;
  title: string;
  run: () => Promise<void>;
}

const CHECKS: Check[] = [
  {
    id: 'a',
    title: '无 frame 两矩形 + connect + fade/draw 编译成功',
    async run() {
      const artifact = artifactOf(await createConformanceCompiler().compile(MINIMAL_INTENT, CONTEXT));
      assert.equal(artifact.scene.elements.length, 2);
      assert.equal(artifact.scene.relations.length, 1);
      assert.ok(artifact.temporal.frameCount > 1, 'expected a multi-frame timeline');
      for (const element of artifact.scene.elements) {
        assert.ok(element.frame.width > 0, `element ${element.id} has no width`);
        assert.ok(element.frame.height > 0, `element ${element.id} has no height`);
      }
      const targets = artifact.motion.tracks.map((track) => track.target);
      assert.ok(targets.includes('a.opacity'), `missing a.opacity in ${targets.join(', ')}`);
      assert.ok(targets.includes('b.opacity'), `missing b.opacity in ${targets.join(', ')}`);
      assert.ok(targets.includes('flow.progress'), `missing flow.progress in ${targets.join(', ')}`);
      assert.equal(errorDiagnostics(validateArtifact(artifact)).length, 0);
    },
  },
  {
    id: 'b',
    title: "fill: 'url(https://...)' 与 CSS var 被拒",
    async run() {
      const result = await createConformanceCompiler().compile({
        specVersion: '5',
        nodeId: 'dist-css-escape',
        children: [
          { id: 'a', type: 'rect', fill: 'url(https://example.invalid/remote.svg#paint)' },
          { id: 'b', type: 'rect', fill: 'var(--x)' },
        ],
      }, CONTEXT);
      const failure = failureOf(result);
      assert.equal(hasArtifact(result), false);
      assert.ok(
        failure.errors.some((item) => item.code === 'INTENT_PAINT_INVALID'),
        `unexpected codes: ${failure.errors.map((item) => item.code).join(', ')}`,
      );
    },
  },
  {
    id: 'c',
    title: '子实例 inputs 传函数被拒且 path 精确',
    async run() {
      const result = await createConformanceCompiler().compile({
        specVersion: '5',
        nodeId: 'dist-bad-inputs',
        children: [{
          id: 'card',
          type: 'node-instance',
          definition: 'card',
          inputs: { title: 'ok', callback: () => 1, missing: undefined },
          size: { width: 200, height: 120 },
        }],
      }, CONTEXT);
      const failure = failureOf(result);
      assert.equal(hasArtifact(result), false);
      assert.equal(failure.errors[0]?.code, 'INTENT_NON_SERIALIZABLE');
      assert.equal(failure.errors[0]?.path, '$.children[0].inputs.callback');
    },
  },
  {
    id: 'd',
    title: 'Style 版本 pin 不匹配报 STYLE_VERSION_MISMATCH',
    async run() {
      const result = await createConformanceCompiler().compile(MINIMAL_INTENT, {
        ...CONTEXT,
        styleRef: { name: 'default', version: 'does-not-exist@999' },
      });
      const failure = failureOf(result);
      assert.equal(hasArtifact(result), false);
      assert.equal(failure.errors[0]?.code, 'STYLE_VERSION_MISMATCH');
      assert.equal(failure.errors[0]?.path, '$.styleRef.version');
    },
  },
  {
    id: 'e',
    title: '畸形测量成功值 {ok:true,value:null} 不 throw，返回 MEASUREMENT_SNAPSHOT_INVALID',
    async run() {
      const measurements = {
        identity: () => ({ id: 'malformed-test', version: '1', fontFingerprint: 'test-font' }),
        measure: async () => ({ ok: true, value: null, diagnostics: [] }),
      } as unknown as ReturnType<typeof createFakeMeasurementProvider>;
      const result = await createConformanceCompiler({ measurements }).compile({
        specVersion: '5',
        nodeId: 'dist-bad-measurement',
        children: [{ id: 't', type: 'text', text: 'hello' }],
      }, CONTEXT);
      const failure = failureOf(result);
      assert.equal(hasArtifact(result), false);
      assert.ok(
        failure.errors.some((item) => item.code === 'MEASUREMENT_SNAPSHOT_INVALID'),
        `unexpected codes: ${failure.errors.map((item) => item.code).join(', ')}`,
      );
    },
  },
  {
    id: 'f',
    title: '数字 asset snapshot hash 被拒，不产 Artifact',
    async run() {
      const assets = {
        prepare: async () => ({
          ok: true,
          value: {
            hash: 1,
            requestedIds: ['logo'],
            assets: {
              logo: {
                assetId: 'logo',
                mimeType: 'image/png',
                hash: 'h',
                status: 'ready',
                intrinsicSize: { width: 10, height: 10 },
              },
            },
          },
          diagnostics: [],
        }),
      } as unknown as ReturnType<typeof createFakeAssetProvider>;
      const result = await createConformanceCompiler({ assets }).compile({
        specVersion: '5',
        nodeId: 'dist-bad-asset',
        children: [{ id: 'logo', type: 'image', asset: 'logo' }],
      }, CONTEXT);
      const failure = failureOf(result);
      assert.equal(hasArtifact(result), false);
      assert.ok(
        failure.errors.some((item) => item.code === 'ASSET_SNAPSHOT_INVALID'),
        `unexpected codes: ${failure.errors.map((item) => item.code).join(', ')}`,
      );
    },
  },
  {
    id: 'g',
    title: 'parseArtifact 拒绝顶层 children、缺 nodeDefinitionVersions、分数帧',
    async run() {
      const artifact = artifactOf(await createConformanceCompiler().compile(MINIMAL_INTENT, CONTEXT));
      const canonical = JSON.parse(serializeArtifact(artifact)) as Record<string, unknown>;

      const withChildren = { ...canonical, children: [] };
      assert.ok(
        errorDiagnostics(validateArtifact(withChildren))
          .some((item) => item.code === 'ARTIFACT_INVALID' && item.path === '$.children'),
        'validateArtifact did not reject top-level children at $.children',
      );
      assert.throws(
        () => parseArtifact(JSON.stringify(withChildren)),
        (error: unknown) => error instanceof ArtifactError
          && error.code === 'ARTIFACT_INVALID'
          && /children/u.test(error.message),
      );

      const missingProvenance = JSON.parse(serializeArtifact(artifact)) as { provenance: Record<string, unknown> };
      delete missingProvenance.provenance.nodeDefinitionVersions;
      assert.ok(
        errorDiagnostics(validateArtifact(missingProvenance))
          .some((item) => item.path === '$.provenance.nodeDefinitionVersions'),
        'validateArtifact did not report the missing nodeDefinitionVersions',
      );
      assert.throws(
        () => parseArtifact(JSON.stringify(missingProvenance)),
        (error: unknown) => error instanceof ArtifactError
          && error.code === 'ARTIFACT_INVALID'
          && /nodeDefinitionVersions/u.test(error.message),
      );

      const fractional = JSON.parse(serializeArtifact(artifact)) as {
        boundary: { events: Record<string, { start: number; end: number }> };
      };
      const enter = fractional.boundary.events.enter;
      assert.ok(enter !== undefined, 'fixture has no boundary enter event');
      enter.start = 0.5;
      assert.ok(
        errorDiagnostics(validateArtifact(fractional))
          .some((item) => item.path === '$.boundary.events.enter.start'),
        'validateArtifact did not report the fractional boundary frame',
      );
      assert.throws(
        () => parseArtifact(JSON.stringify(fractional)),
        (error: unknown) => error instanceof ArtifactError
          && error.code === 'ARTIFACT_INVALID'
          && /safe integer/u.test(error.message),
      );
    },
  },
  {
    id: 'h',
    title: 'Bundle boundaryHash 被篡改时 validateBundle 报 ARTIFACT_BOUNDARY_HASH_MISMATCH',
    async run() {
      const result = await createConformanceCompiler().compile({
        specVersion: '5',
        nodeId: 'dist-parent',
        layout: { mode: 'free' },
        children: [{
          id: 'card-a',
          type: 'node-instance',
          definition: 'card',
          inputs: { title: 'A' },
          frame: { x: 40, y: 40, width: 200, height: 120 },
        }],
      }, CONTEXT);
      const bundle = bundleOf(result);
      assert.equal(bundle.children.length, 1);
      assert.equal(errorDiagnostics(validateBundle(bundle)).length, 0);
      assert.doesNotThrow(() => parseBundle(JSON.stringify(bundle)));

      const tampered = JSON.parse(JSON.stringify(bundle)) as ArtifactBundle;
      const instance = tampered.artifact.scene.instances[0];
      assert.ok(instance !== undefined, 'bundle parent has no scene instance');
      instance.boundaryHash = '0'.repeat(64);

      assert.ok(
        errorDiagnostics(validateBundle(tampered))
          .some((item) => item.code === 'ARTIFACT_BOUNDARY_HASH_MISMATCH'
            && item.path === '$.artifact.scene.instances[0].boundaryHash'),
        'validateBundle did not report the tampered boundary hash',
      );
      assert.throws(
        () => parseBundle(JSON.stringify(tampered)),
        (error: unknown) => error instanceof ArtifactError
          && error.code === 'ARTIFACT_BOUNDARY_HASH_MISMATCH'
          && /boundary hash/u.test(error.message),
      );
    },
  },
  {
    id: 'i',
    title: '-0 往返 deep-equal',
    async run() {
      const artifact = artifactOf(await createConformanceCompiler().compile({
        specVersion: '5',
        nodeId: 'dist-negative-zero',
        children: [
          { id: 'line', type: 'path', points: [{ x: -0, y: 10 }, { x: 80, y: 10 }] },
        ],
      }, CONTEXT));
      const content = artifact.scene.elements[0]?.content;
      if (content === undefined || content.type !== 'path') throw new Error('expected a resolved path element');
      const first = content.points[0];
      assert.ok(first !== undefined, 'path has no first point');
      assert.equal(Object.is(first.x, -0), false, 'artifact still contains -0');
      const roundTripped = parseArtifact(serializeArtifact(artifact));
      assert.deepEqual(roundTripped, artifact);
    },
  },
  {
    id: 'j',
    title: '自定义 Relation capability 进入 requirements',
    async run() {
      const algorithms = createDefaultAlgorithms();
      const custom: RelationResolver = (input) => {
        const from = input.elements.find((element) => element.id === input.relation.from.ref);
        const to = input.elements.find((element) => element.id === input.relation.to.ref);
        if (from === undefined || to === undefined) throw new Error('missing endpoint');
        const points = [
          { x: from.frame.x + from.frame.width, y: from.frame.y + from.frame.height / 2 },
          { x: to.frame.x, y: to.frame.y + to.frame.height / 2 },
        ];
        const first = points[0]!;
        const second = points[1]!;
        return {
          ok: true,
          value: {
            path: { points },
            fromAnchor: 'right',
            toAnchor: 'left',
            length: Math.abs(first.x - second.x),
            bbox: {
              x: Math.min(first.x, second.x),
              y: first.y,
              width: Math.abs(first.x - second.x),
              height: 0,
            },
            capabilities: ['svg-path', 'video-frame-sampling'],
          },
          diagnostics: [],
        };
      };
      algorithms.relation.register('connect', 'v2', custom, testSemantics('relation', 'connect'));
      algorithms.defineSet({
        version: 'dist-audit@relation',
        selections: {
          layout: { 'flow-overlay': 'v1' },
          relation: { connect: 'v2' },
          temporal: { 'timeline-dag': 'v1' },
          motion: { 'fade-in': 'v1', draw: 'v1' },
          style: { default: '1', 'hand-drawn': 'v1' },
        },
      });
      const artifact = artifactOf(await createConformanceCompiler({ algorithms }).compile({
        specVersion: '5',
        nodeId: 'dist-capability',
        children: [{ id: 'a', type: 'rect' }, { id: 'b', type: 'rect' }],
        relations: [{ id: 'flow', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' } }],
      }, { ...CONTEXT, algorithmSetVersion: 'dist-audit@relation' }));
      assert.ok(
        artifact.requirements.includes('video-frame-sampling'),
        `requirements: ${artifact.requirements.join(', ')}`,
      );
      assert.deepEqual(
        missingCapabilities(artifact.requirements, [...artifact.requirements]),
        [],
        `SPI helper reported unsatisfied capabilities: ${artifact.requirements.join(', ')}`,
      );
    },
  },
  {
    id: 'k',
    title: 'compiler 只暴露 compile/describeCapabilities，不泄漏 services/defaults',
    async run() {
      const compiler = createConformanceCompiler();
      assert.deepEqual(Object.keys(compiler), ['compile', 'describeCapabilities']);
      assert.equal(Object.getOwnPropertyNames(compiler).length, 2);
      assert.equal('services' in compiler, false);
      assert.equal('defaults' in compiler, false);
    },
  },
];

interface CheckResult {
  id: string;
  title: string;
  pass: boolean;
  detail?: string;
}

async function main(): Promise<void> {
  const results: CheckResult[] = [];
  for (const check of CHECKS) {
    try {
      await check.run();
      results.push({ id: check.id, title: check.title, pass: true });
    } catch (error) {
      results.push({
        id: check.id,
        title: check.title,
        pass: false,
        detail: error instanceof Error ? `${error.name}: ${error.message}` : String(error),
      });
    }
  }

  const distEntry = fileURLToPath(new URL('../dist/index.js', import.meta.url));
  console.log(`dist: ${distEntry}`);
  console.log(`node: ${process.version} ${process.platform}/${process.arch}`);
  console.log('');
  console.log('ID  RESULT  CHECK');
  for (const result of results) {
    console.log(`${result.id.padEnd(2)}  ${result.pass ? 'PASS' : 'FAIL'}    ${result.title}`);
    if (result.detail !== undefined) console.log(`    ${result.detail}`);
  }
  const passed = results.filter((result) => result.pass).length;
  const failed = results.length - passed;
  console.log('');
  console.log(`SUMMARY total=${results.length} passed=${passed} failed=${failed}`);
  if (failed > 0) process.exitCode = 1;
}

await main();

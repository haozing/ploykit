#!/usr/bin/env node
/**
 * Executable conformance check for the Agent surface.
 *
 * For every example it:
 *   1. validates the raw JSON against intent.schema.json (Ajv draft 2020-12);
 *   2. compiles it through the public dist entry with the deterministic fakes;
 *   3. asserts the expected outcome (ok, or a stable set of error codes);
 *   4. asserts a few semantic facts about the produced artifact.
 *
 * Only public entry points are imported: ../dist/index.js and ../dist/testing.js.
 * Nothing from ../src is imported.
 */

import { readFile } from 'node:fs/promises';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import Ajv2020 from 'ajv/dist/2020.js';

import { createNodeCompiler } from '../dist/index.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../dist/testing.js';

const here = dirname(fileURLToPath(import.meta.url));
const schemaPath = resolve(here, 'intent.schema.json');
const examplesDirectory = resolve(here, 'examples');
const schemaOnly = process.argv.includes('--schema-only');

const BASE_CONTEXT = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'studio-default@4',
  seed: 42,
};

const ASSETS = {
  'chart.png': { mimeType: 'image/png', intrinsicSize: { width: 640, height: 360 } },
};

function near(actual, expected, tolerance = 1e-6) {
  return Math.abs(actual - expected) <= tolerance;
}

const CASES = [
  {
    file: '01-connect-fade-draw.json',
    expect: 'ok',
    check(artifact) {
      const problems = [];
      if (artifact.scene.relations.length !== 1) problems.push('expected exactly one relation');
      if (artifact.scene.relations[0]?.id !== 'link') problems.push('relation id should be "link"');
      const targets = artifact.motion.tracks.map((track) => track.target);
      if (!targets.includes('box-a.opacity')) problems.push('missing box-a.opacity track');
      if (!targets.includes('link.progress')) problems.push('missing link.progress track');
      if (!(artifact.temporal.frameCount === 48)) problems.push('frameCount should honor timeline.end=48');
      return problems;
    },
  },
  {
    file: '02-document-flow-overlay.json',
    expect: 'ok',
    check(artifact) {
      const problems = [];
      const label = artifact.scene.elements.find((element) => element.id === 'panel-label');
      const panel = artifact.scene.elements.find((element) => element.id === 'panel');
      if (!label || !panel) {
        problems.push('missing panel or panel-label');
        return problems;
      }
      if (label.frame.x < panel.frame.x || label.frame.y < panel.frame.y) {
        problems.push('overlay label should sit inside the panel origin');
      }
      if (label.frame.x >= panel.frame.x + panel.frame.width || label.frame.y >= panel.frame.y + panel.frame.height) {
        problems.push('overlay label escaped the panel');
      }
      return problems;
    },
  },
  {
    file: '03-row-fill-split.json',
    expect: 'ok',
    check(artifact) {
      const problems = [];
      const widths = artifact.scene.elements.map((element) => element.frame.width);
      if (widths.length !== 3) problems.push('expected 3 columns');
      if (widths.some((width) => !near(width, widths[0]))) problems.push('fill columns should split equally');
      const ys = artifact.scene.elements.map((element) => element.frame.y);
      if (ys.some((y) => !near(y, ys[0]))) problems.push('row layout should align columns on one axis');
      return problems;
    },
  },
  {
    file: '04-image-text-icon-path.json',
    expect: 'ok',
    check(artifact) {
      const problems = [];
      if (!artifact.assets.some((asset) => asset.assetId === 'chart.png')) problems.push('chart.png missing from artifact assets');
      const icon = artifact.scene.elements.find((element) => element.id === 'icon');
      if (icon?.content?.type !== 'path') problems.push('icon should resolve to path content');
      if (!artifact.requirements.includes('image')) problems.push('image capability missing');
      if (!artifact.requirements.includes('svg-path')) problems.push('svg-path capability missing');
      return problems;
    },
  },
  {
    file: '05-hand-drawn.json',
    expect: 'ok',
    context: { styleRef: { name: 'hand-drawn', version: 'v1' } },
    check(artifact) {
      const problems = [];
      if (artifact.scene.style.stroke !== 'rough') problems.push('hand-drawn style should declare rough strokes');
      for (const capability of ['rough-path', 'stroke-draw', 'line-boil']) {
        if (!artifact.requirements.includes(capability)) problems.push(`missing requirement ${capability}`);
      }
      if (artifact.provenance.styleVersion !== 'hand-drawn@v1') problems.push('style version should come from the Algorithm Set');
      return problems;
    },
  },
  {
    file: '06-explicit-timeline-windows.json',
    expect: 'ok',
    check(artifact) {
      const problems = [];
      const intro = artifact.temporal.windows.intro;
      const body = artifact.temporal.windows.body;
      if (intro?.start !== 0 || intro?.end !== 18) problems.push('intro window should resolve to [0, 18)');
      if (body?.start !== 18 || body?.end !== 42) problems.push('body window should chain after intro');
      if (artifact.temporal.instants.mid !== 9) problems.push('mid instant should be frame 9');
      if (artifact.temporal.frameCount !== 42) problems.push('end latest should resolve to 42');
      return problems;
    },
  },
  {
    file: '07-card-composition-free.json',
    expect: 'ok',
    check(artifact) {
      const problems = [];
      if (artifact.scene.instances.length !== 2) problems.push('expected two black-box instances');
      for (const instance of artifact.scene.instances) {
        if (!/^[0-9a-f]{64}$/u.test(instance.boundaryHash)) problems.push(`bad boundaryHash for ${instance.id}`);
      }
      if (artifact.scene.relations.length !== 1) problems.push('expected the connector between cards');
      return problems;
    },
    checkChildren(children) {
      const problems = [];
      if (children.length !== 2) problems.push('expected two child bundles');
      for (const child of children) {
        if (child.artifact.scene.elements.length !== 2) problems.push(`child ${child.artifact.nodeId} should have panel+title`);
      }
      return problems;
    },
  },
  {
    file: '10-hero-flash-yellow.json',
    expect: 'ok',
    check(artifact) {
      const problems = [];
      const panel = artifact.scene.elements.find((element) => element.id === 'panel');
      const message = artifact.scene.elements.find((element) => element.id === 'message');
      if (!panel || !message) {
        problems.push('missing panel or message');
        return problems;
      }
      // 960x540, padding 24: content 912x492, large = 0.5 * shortSide = 246.
      if (!near(panel.frame.width, 246)) problems.push(`large panel width should be 246, got ${panel.frame.width}`);
      if (!near(panel.frame.height, 246)) problems.push('large panel should be square');
      if (!near(panel.frame.x + panel.frame.width / 2, 480)) problems.push('panel should be horizontally centered');
      if (!near(panel.frame.y + panel.frame.height / 2, 270)) problems.push('panel should be vertically centered');
      if (message.frame.x < panel.frame.x || message.frame.y < panel.frame.y) problems.push('message escaped the panel');
      if (message.frame.x + message.frame.width > panel.frame.x + panel.frame.width) problems.push('message is wider than the panel');
      if (artifact.scene.style.stroke !== 'rough') problems.push('yellow-hand-drawn should declare rough strokes');
      if (artifact.scene.style.background !== '#fffdf0') problems.push('yellow background should come from the style');
      if (artifact.provenance.styleVersion !== 'yellow-hand-drawn@v1') problems.push('style version should be yellow-hand-drawn@v1');
      if (artifact.provenance.layoutVersion !== 'flow-overlay@v2') problems.push('layout version should be flow-overlay@v2');
      const flash = artifact.motion.tracks.find((track) => track.target === 'message.opacity');
      if (!flash) problems.push('missing message.opacity track');
      if (flash && flash.keys[flash.keys.length - 1]?.value !== 1) problems.push('flash-in must end fully visible');
      return problems;
    },
  },
  {
    file: '11-relation-label.json',
    expect: 'ok',
    check(artifact) {
      const problems = [];
      const relation = artifact.scene.relations[0];
      if (!relation || relation.id !== 'improve') {
        problems.push('expected the improve connector');
        return problems;
      }
      const label = relation.label;
      if (!label) {
        problems.push('relation label missing from the artifact');
        return problems;
      }
      const points = relation.path.points;
      const start = points[0];
      const end = points[points.length - 1];
      if (!start || !end) {
        problems.push('connector path is empty');
        return problems;
      }
      const minX = Math.min(start.x, end.x);
      const maxX = Math.max(start.x, end.x);
      if (label.frame.x < minX - 1e-6 || label.frame.x + label.frame.width > maxX + 1e-6) {
        problems.push('label frame should lie between the connector endpoints');
      }
      if (!near(label.anchorLength, relation.length / 2, 1e-6)) {
        problems.push(`label anchorLength should be length/2, got ${label.anchorLength} of ${relation.length}`);
      }
      const viewport = artifact.scene.viewport;
      if (label.frame.x < 0
        || label.frame.y < 0
        || label.frame.x + label.frame.width > viewport.width
        || label.frame.y + label.frame.height > viewport.height) {
        problems.push('label frame should stay inside the viewport');
      }
      if (!/^#[0-9a-fA-F]{6}$/u.test(label.fill)) problems.push('label fill should be a #rrggbb literal');
      for (const capability of ['text', 'text-metrics', 'svg-path']) {
        if (!artifact.requirements.includes(capability)) problems.push(`missing requirement ${capability}`);
      }
      return problems;
    },
    async extraCheck({ intent, compiler, context }) {
      const problems = [];
      const long = JSON.parse(JSON.stringify(intent));
      long.relations[0].label.text = 'x'.repeat(33);
      const result = await compiler.compile(long, context);
      if (result.ok) {
        problems.push('a 33-character relation label must be rejected');
        return problems;
      }
      const codes = new Set(result.errors.map((error) => error.code));
      if (!codes.has('RELATION_LABEL_INVALID')) {
        problems.push(`long label should fail with RELATION_LABEL_INVALID, got ${[...codes].join(', ')}`);
      }
      return problems;
    },
  },
  {
    file: '12-bar-chart.json',
    expect: 'ok',
    check(artifact) {
      const problems = [];
      if (artifact.scene.instances.length !== 1) problems.push('expected one bar-chart instance');
      if (!artifact.requirements.includes('rect')) problems.push('bar chart should require rect');
      return problems;
    },
    checkChildren(children) {
      const problems = [];
      const bars = children[0]?.artifact.scene.elements.filter((element) => element.id.startsWith('bar-') && !element.id.startsWith('bar-value-') && !element.id.startsWith('bar-label-')) ?? [];
      if (bars.length !== 4) problems.push(`expected 4 bars, got ${bars.length}`);
      const heights = bars.map((bar) => bar.frame.height);
      if (!(heights[1] > heights[0] && heights[3] > heights[1])) problems.push('bar heights should follow values');
      return problems;
    },
  },
  {
    file: '08-invalid-mixed-frames.json',
    expect: 'fail',
    codes: ['INTENT_PAINT_INVALID', 'INTENT_UNKNOWN_FIELD', 'LAYOUT_FRAME_NOT_ALLOWED', 'PATH_LAYOUT_FORBIDDEN'],
    schemaMustFail: true,
  },
  {
    file: '09-invalid-free-layout.json',
    expect: 'fail',
    codes: ['LAYOUT_FIELD_NOT_APPLICABLE', 'LAYOUT_FRAME_REQUIRED'],
    schemaMustFail: true,
  },
];

async function main() {
  const schema = JSON.parse(await readFile(schemaPath, 'utf8'));
  const ajv = new Ajv2020({ strict: false, allErrors: true });
  const validate = ajv.compile(schema);

  const rows = [];
  let failed = 0;

  for (const testCase of CASES) {
    const path = resolve(examplesDirectory, testCase.file);
    const raw = await readFile(path, 'utf8');
    let intent;
    try {
      intent = JSON.parse(raw);
    } catch (error) {
      rows.push({ file: testCase.file, schema: 'FAIL', compile: '-', notes: `invalid JSON: ${error.message}` });
      failed += 1;
      continue;
    }

    const schemaValid = await validate(intent);
    const schemaErrors = (validate.errors ?? []).map((error) => `${error.instancePath || '$'} ${error.message}`);
    let schemaStatus = schemaValid ? 'PASS' : 'FAIL';

    if (testCase.expect === 'ok' && !schemaValid) {
      rows.push({ file: testCase.file, schema: schemaStatus, compile: '-', notes: schemaErrors.join('; ') });
      failed += 1;
      continue;
    }
    if (testCase.expect === 'fail' && testCase.schemaMustFail !== false && schemaValid) {
      rows.push({ file: testCase.file, schema: schemaStatus, compile: '-', notes: 'illegal example unexpectedly passed the schema' });
      failed += 1;
      continue;
    }
    if (testCase.expect === 'fail' && !schemaValid) schemaStatus = 'PASS (rejects)';

    if (schemaOnly) {
      rows.push({ file: testCase.file, schema: schemaStatus, compile: 'skipped', notes: '' });
      continue;
    }

    const compiler = createNodeCompiler({
      services: {
        assets: createFakeAssetProvider({ assets: ASSETS }),
        measurements: createFakeMeasurementProvider(),
      },
    });
    const context = {
      ...BASE_CONTEXT,
      ...(testCase.context ?? {}),
      ...(testCase.context?.styleRef !== undefined
        ? { styleRef: { ...testCase.context.styleRef } }
        : {}),
    };
    const result = await compiler.compile(intent, context);
    const codes = [...new Set(result.diagnostics.map((diagnostic) => diagnostic.code))].sort();
    const notes = [];

    if (testCase.expect === 'ok') {
      if (!result.ok) {
        rows.push({ file: testCase.file, schema: schemaStatus, compile: 'FAIL', notes: result.errors.map((error) => `${error.code}@${error.path}: ${error.message}`).join('; ') });
        failed += 1;
        continue;
      }
      notes.push(...testCase.check(result.artifact));
      if (testCase.checkChildren !== undefined) notes.push(...testCase.checkChildren(result.children));
      if (testCase.extraCheck !== undefined) {
        notes.push(...await testCase.extraCheck({ intent, compiler, context }));
      }
      const summary = codes.length > 0 ? `diagnostics: ${codes.join(', ')}` : 'no diagnostics';
      if (notes.length > 0) {
        rows.push({ file: testCase.file, schema: schemaStatus, compile: 'FAIL', notes: notes.join('; ') });
        failed += 1;
      } else {
        rows.push({ file: testCase.file, schema: schemaStatus, compile: 'PASS', notes: summary });
      }
      continue;
    }

    if (result.ok) {
      rows.push({ file: testCase.file, schema: schemaStatus, compile: 'FAIL', notes: 'expected a compile failure, got ok:true' });
      failed += 1;
      continue;
    }
    const actualErrorCodes = [...new Set(result.errors.map((error) => error.code))].sort();
    const expected = [...testCase.codes].sort();
    const missing = expected.filter((code) => !actualErrorCodes.includes(code));
    const unexpected = actualErrorCodes.filter((code) => !expected.includes(code));
    if (missing.length > 0) notes.push(`missing codes: ${missing.join(', ')}`);
    if (unexpected.length > 0) notes.push(`unexpected codes: ${unexpected.join(', ')}`);
    if (notes.length > 0) {
      rows.push({ file: testCase.file, schema: schemaStatus, compile: 'FAIL', notes: notes.join('; ') });
      failed += 1;
    } else {
      rows.push({ file: testCase.file, schema: schemaStatus, compile: 'PASS', notes: `expected codes: ${expected.join(', ')}` });
    }
  }

  const width = Math.max(...rows.map((row) => row.file.length), 7);
  console.log(`${'example'.padEnd(width)}  schema        compile  notes`);
  console.log(`${'-'.repeat(width)}  ------------  -------  -----`);
  for (const row of rows) {
    console.log(`${row.file.padEnd(width)}  ${row.schema.padEnd(12)}  ${row.compile.padEnd(7)}  ${row.notes}`);
  }

  // Rule-level schema assertions that are not tied to an example file. They
  // prove the conditional rules (layout mode, path, duration, timing) really
  // discriminate, not just that the files happen to pass.
  const SCHEMA_CASES = [
    {
      name: 'free layout accepts a path without frame',
      valid: true,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        layout: { mode: 'free' },
        children: [{ id: 'p', type: 'path', points: [{ x: 0, y: 0 }, { x: 10, y: 10 }] }],
      },
    },
    {
      name: 'free layout rejects a node-instance without frame',
      valid: false,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        layout: { mode: 'free' },
        children: [{ id: 'i', type: 'node-instance', definition: 'card' }],
      },
    },
    {
      name: 'overlay rejects direction/align/justify',
      valid: false,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        layout: { mode: 'overlay', direction: 'row' },
        children: [],
      },
    },
    {
      name: 'flow layout rejects a child frame',
      valid: false,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        children: [{ id: 'a', type: 'rect', frame: { x: 0, y: 0, width: 10, height: 10 } }],
      },
    },
    {
      name: 'path rejects size in every layout mode',
      valid: false,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        children: [{ id: 'p', type: 'path', points: [{ x: 0, y: 0 }, { x: 1, y: 1 }], size: { width: 10 } }],
      },
    },
    {
      name: 'flow layout accepts place on a later sibling',
      valid: true,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        children: [
          { id: 'a', type: 'rect', size: { height: 40 } },
          { id: 'b', type: 'text', text: 'label', place: { within: 'a', at: 'top-left' } },
        ],
      },
    },
    {
      name: 'motion rejects after + with',
      valid: false,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        children: [{ id: 'a', type: 'rect', size: { height: 40 } }],
        motions: [{ preset: 'fade-in', target: 'a', after: ['a.enter'], with: ['a.enter'] }],
      },
    },
    {
      name: 'motion window rejects duration',
      valid: false,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        children: [{ id: 'a', type: 'rect', size: { height: 40 } }],
        timeline: { windows: [{ id: 'w', from: 0, for: { frames: 10 } }] },
        motions: [{ preset: 'fade-in', target: 'a', window: 'w', duration: { frames: 10 } }],
      },
    },
    {
      name: 'timeline window rejects three-way arity',
      valid: false,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        timeline: { windows: [{ id: 'w', from: 0, until: 10, for: { frames: 5 } }] },
      },
    },
    {
      name: 'paint rejects 3-digit hex',
      valid: false,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        children: [{ id: 'a', type: 'rect', fill: '#abc' }],
      },
    },
    {
      name: 'size rejects zero',
      valid: false,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        children: [{ id: 'a', type: 'rect', size: { width: 0 } }],
      },
    },
    {
      name: 'empty text is structurally legal',
      valid: true,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        children: [{ id: 't', type: 'text', text: '' }],
      },
    },
    {
      name: 'group containers are structurally legal',
      valid: true,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        layout: { mode: 'flow' },
        children: [
          {
            id: 'g',
            type: 'group',
            layout: { direction: 'row', gap: 8, padding: 0 },
            children: [{ id: 'a', type: 'rect' }],
          },
        ],
      },
    },
    {
      name: 'place.between is structurally legal',
      valid: true,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        layout: { mode: 'flow' },
        children: [
          { id: 'a', type: 'rect' },
          { id: 'b', type: 'rect' },
          { id: 'vs', type: 'text', text: 'VS', place: { between: ['a', 'b'], at: 'center' } },
        ],
      },
    },
    {
      name: 'relation label rejects more than 32 characters',
      valid: false,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        layout: { mode: 'flow' },
        children: [{ id: 'a', type: 'rect' }, { id: 'b', type: 'rect' }],
        relations: [
          { id: 'r', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' }, label: { text: 'x'.repeat(33) } },
        ],
      },
    },
    {
      name: 'relation accepts algorithm and render policy',
      valid: true,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        layout: { mode: 'flow' },
        children: [{ id: 'a', type: 'rect' }, { id: 'b', type: 'rect' }],
        relations: [
          {
            id: 'r',
            type: 'connect',
            from: { ref: 'a' },
            to: { ref: 'b' },
            algorithm: 'connect',
            render: { strokePattern: 'dashed', markerEnd: 'arrow', crossing: 'allow' },
          },
        ],
      },
    },
    {
      name: 'relation rejects an unknown render enum',
      valid: false,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        layout: { mode: 'flow' },
        children: [{ id: 'a', type: 'rect' }, { id: 'b', type: 'rect' }],
        relations: [
          { id: 'r', type: 'connect', from: { ref: 'a' }, to: { ref: 'b' }, render: { markerEnd: 'triangle' } },
        ],
      },
    },
    {
      name: 'callout relation requires target instead of from/to',
      valid: true,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        layout: { mode: 'flow' },
        children: [{ id: 'a', type: 'rect' }],
        relations: [
          { id: 'r', type: 'callout', target: { ref: 'a' }, text: 'note', preferred: 'below' },
        ],
      },
    },
    {
      name: 'callout relation rejects a missing target',
      valid: false,
      intent: {
        specVersion: '5',
        nodeId: 'schema-case',
        layout: { mode: 'flow' },
        children: [{ id: 'a', type: 'rect' }],
        relations: [{ id: 'r', type: 'callout', text: 'note' }],
      },
    },
  ];

  let schemaCaseFailures = 0;
  for (const schemaCase of SCHEMA_CASES) {
    const accepted = validate(schemaCase.intent);
    if (accepted !== schemaCase.valid) {
      schemaCaseFailures += 1;
      console.log(`SCHEMA RULE FAIL  ${schemaCase.name} (expected ${schemaCase.valid ? 'valid' : 'invalid'})`);
    }
  }
  console.log('');
  console.log(`schema rule checks: ${SCHEMA_CASES.length - schemaCaseFailures}/${SCHEMA_CASES.length} passed`);
  console.log(`${rows.length} example(s), ${failed} failure(s).`);
  if (failed > 0 || schemaCaseFailures > 0) process.exitCode = 1;
}

await main();

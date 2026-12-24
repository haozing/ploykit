// Semantic conformance harness for node-consumer.js (Task 25).
//
// Runs the FIXED consumer in Node/V8 with no DOM use (sampling is pure), then
// compares every vector produced by the TypeScript exporter. Pixel equality is
// out of scope; this locks tracks/state/progress at 1e-9.
'use strict';

import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));

const consumerPath = path.join(__dirname, '..', 'app', 'node-consumer.js');
const vectorsPath = path.join(__dirname, 'node_consumer_vectors.json');
const bundlePath = path.join(__dirname, 'node_consumer_bundle.json');

const sandbox = {
  window: {},
  console,
  document: {
    createElementNS: () => ({ setAttribute() {}, appendChild() {} }),
    getElementById: () => null,
    head: { appendChild() {} }
  }
};
vm.runInNewContext(fs.readFileSync(consumerPath, 'utf8'), sandbox, { filename: consumerPath });
const consumer = sandbox.window.NodeConsumer;
if (!consumer) throw new Error('node-consumer.js did not expose window.NodeConsumer');

const vectors = JSON.parse(fs.readFileSync(vectorsPath, 'utf8'));
const bundle = JSON.parse(fs.readFileSync(bundlePath, 'utf8'));
const tolerance = 1e-9;

function fail(message) {
  throw new Error(message);
}

function near(actual, expected, where) {
  if (typeof expected !== 'number') fail(`${where}: expected number, got ${typeof expected}`);
  if (!(Math.abs(actual - expected) <= tolerance)) {
    fail(`${where}: ${actual} != ${expected} (tol ${tolerance})`);
  }
}

function same(actual, expected, where) {
  if (actual !== expected) fail(`${where}: ${JSON.stringify(actual)} != ${JSON.stringify(expected)}`);
}

let checked = 0;
for (const vector of vectors.vectors) {
  const sample = consumer.sampleArtifact(bundle.artifact, vector.frame);
  same(sample.frame, vector.frame, `vector ${vector.frame}.frame`);
  same(sample.nodeId, vector.nodeId, `vector ${vector.frame}.nodeId`);

  if (sample.tracks.length !== vector.tracks.length) {
    fail(`vector ${vector.frame}: track count ${sample.tracks.length} != ${vector.tracks.length}`);
  }
  vector.tracks.forEach((expected, index) => {
    const actual = sample.tracks[index];
    same(actual.target, expected.target, `vector ${vector.frame}.track[${index}].target`);
    same(actual.property, expected.property, `vector ${vector.frame}.track[${index}].property`);
    near(actual.value, expected.value, `vector ${vector.frame}.track[${index}].value`);
    checked += 1;
  });

  if (sample.elements.length !== vector.elements.length) fail(`vector ${vector.frame}: element count`);
  vector.elements.forEach((expected, index) => {
    const actual = sample.elements[index];
    same(actual.id, expected.id, `vector ${vector.frame}.element[${index}].id`);
    for (const key of ['x', 'y', 'width', 'height']) {
      near(actual.frame[key], expected.frame[key], `vector ${vector.frame}.element[${index}].frame.${key}`);
    }
    for (const key of ['opacity', 'translateX', 'translateY', 'scaleX', 'scaleY', 'rotation', 'progress']) {
      near(actual[key], expected[key], `vector ${vector.frame}.element[${index}].${key}`);
      checked += 1;
    }
  });

  if (sample.instances.length !== vector.instances.length) fail(`vector ${vector.frame}: instance count`);
  vector.instances.forEach((expected, index) => {
    const actual = sample.instances[index];
    same(actual.id, expected.id, `vector ${vector.frame}.instance[${index}].id`);
    same(actual.childIndex, expected.childIndex, `vector ${vector.frame}.instance[${index}].childIndex`);
    same(actual.frameOffset, expected.frameOffset, `vector ${vector.frame}.instance[${index}].frameOffset`);
    same(actual.boundaryHash, expected.boundaryHash, `vector ${vector.frame}.instance[${index}].boundaryHash`);
    for (const key of ['opacity', 'translateX', 'translateY', 'scaleX', 'scaleY', 'rotation', 'progress']) {
      near(actual[key], expected[key], `vector ${vector.frame}.instance[${index}].${key}`);
      checked += 1;
    }
  });

  if (sample.relations.length !== vector.relations.length) fail(`vector ${vector.frame}: relation count`);
  vector.relations.forEach((expected, index) => {
    const actual = sample.relations[index];
    same(actual.id, expected.id, `vector ${vector.frame}.relation[${index}].id`);
    same(actual.fromAnchor, expected.fromAnchor, `vector ${vector.frame}.relation[${index}].fromAnchor`);
    same(actual.toAnchor, expected.toAnchor, `vector ${vector.frame}.relation[${index}].toAnchor`);
    near(actual.progress, expected.progress, `vector ${vector.frame}.relation[${index}].progress`);
    checked += 1;
  });
}

const visible = consumer.visible({ start: 4, endExclusive: 9 }, 4)
  && consumer.visible({ start: 4, endExclusive: 9 }, 8)
  && !consumer.visible({ start: 4, endExclusive: 9 }, 9)
  && !consumer.visible({ start: 4, endExclusive: 9 }, 3);
if (!visible) throw new Error('half-open window visibility is wrong');

console.log(`PASS ${vectors.vectors.length} vectors, ${checked} numeric assertions, vectorSetHash ${vectors.vectorSetHash}`);

// ---------------------------------------------------------------------------
// Shared per-track sampling vectors (2026-11-25).
//
// The block above covers ONE bundle through `sampleArtifact`. This block covers
// the track-level maths itself against the SAME vector file the TypeScript
// side asserts on (node-compiler/agent-surface/vectors/motion-sampling-vectors.json,
// copied to app/testvectors/). hold semantics, exact-key frames, midpoints,
// multi-key loops and crossing tracks are each pinned independently, so a
// change to the interpolation on either side fails on both sides.
// ---------------------------------------------------------------------------
const sharedVectorsPath = path.join(__dirname, '..', 'app', 'testvectors', 'motion-sampling-vectors.json');
const shared = JSON.parse(fs.readFileSync(sharedVectorsPath, 'utf8'));
let sharedChecked = 0;
for (const vector of shared.vectors) {
  for (const sample of vector.samples) {
    if (!(sample.frame >= 0 && sample.frame < vector.frameCount)) {
      fail(`shared ${vector.name}: frame ${sample.frame} outside [0, ${vector.frameCount})`);
    }
    near(consumer.sampleTrack(vector.track, sample.frame), sample.value, `shared ${vector.name} @${sample.frame}`);
    sharedChecked += 1;
  }
}
console.log(`PASS shared track vectors: ${shared.vectors.length} tracks, ${sharedChecked} assertions`);

// Static-subtree cache harness for node-consumer.js (P0-03, 2026-12-04).
//
// The cache decision used to look ONLY at the root artifact's motion.tracks,
// so a static root composing DYNAMIC children was cached whole — every later
// frame replayed frame one's child picture. This harness pins, in Node/V8
// with a DOM stub (same shape as node_consumer_background_runner.mjs):
//
//   1. recursion        — root static + child dynamic must NOT be cached
//                         (dynamic child keeps sampling per frame); root
//                         dynamic + child static must NOT be cached either;
//                         fully static tree IS cached (builds=1, hits>0);
//   2. stats contract   — window.NodeConsumer.stats() counts builds/hits
//                         exactly at the root-level cache gate;
//   3. asset bindings   — same bundle + different asset bindings must be
//                         different cache keys (second node builds its own
//                         SVG, never clones the first node's image href);
//   4. the off flag     — window.__nodeStaticCache = false restores the full
//                         rebuild path (builds grow with frames, hits stay 0).
//
// The real-render (Chrome/capx) counterparts live in
// node_static_cache_recursion_capx_test.go; this file is the fast lane that
// makes the stats assertions without a browser.
'use strict';

import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const consumerPath = path.join(__dirname, '..', 'app', 'node-consumer.js');

function assert(condition, message) {
  if (!condition) throw new Error(message);
}

// ---- minimal DOM stub ------------------------------------------------------

function makeNode(tagName) {
  return {
    tagName: String(tagName).toUpperCase(),
    nodeType: 1,
    style: {},
    children: [],
    attributes: {},
    textContent: ''
  };
}

function makeElement(tagName) {
  const node = makeNode(tagName);
  node.setAttribute = function (name, value) { this.attributes[name] = String(value); };
  node.appendChild = function (child) { this.children.push(child); return child; };
  Object.defineProperty(node, 'firstChild', { get() { return this.children[0] || null; } });
  // Real cloneNode(true): deep-copy children + attributes (the cache-hit
  // path clones the stored SVG — a stub without it would throw NODE_
  // CONSUMER_ERROR on every hit instead of exercising the clone).
  node.cloneNode = function (deep) {
    const copy = makeElement(node.tagName);
    for (const [k, v] of Object.entries(node.attributes)) copy.setAttribute(k, v);
    if (deep) {
      for (const c of node.children) copy.appendChild(c.cloneNode(true));
    }
    copy.style = { ...node.style };
    return copy;
  };
  return node;
}

function makeContainer() {
  const container = makeElement('div');
  let html = '';
  Object.defineProperty(container, 'innerHTML', {
    get() { return html; },
    set(value) {
      html = String(value);
      if (html === '') container.children.length = 0;
    }
  });
  return container;
}

const documentStub = {
  createElement: (tagName) => makeElement(tagName),
  createElementNS: (_ns, tagName) => makeElement(tagName),
  getElementById: () => null,
  head: { appendChild() {} }
};

function makeSandbox(staticCache) {
  const windowStub = {
    __player: { ready: true, error: null },
    __nodeStaticCache: staticCache,
    console: { error() {}, warn() {} }
  };
  const sandbox = { window: windowStub, document: documentStub, console: windowStub.console };
  vm.runInNewContext(fs.readFileSync(consumerPath, 'utf8'), sandbox, { filename: consumerPath });
  return windowStub;
}

// ---- payload factories -----------------------------------------------------

const VIEWPORT = { width: 960, height: 540 };

/** One artifact with optional opacity tracks on `rectA`. */
function artifact(nodeId, { tracks = 0, frameCount = 30 } = {}) {
  const motionTracks = [];
  for (let i = 0; i < tracks; i += 1) {
    motionTracks.push({
      target: 'rectA.opacity',
      before: 'hold', after: 'hold', easing: 'linear',
      keys: [
        { frame: 0, value: 0.2 },
        { frame: Math.max(1, frameCount - 1), value: 1 }
      ]
    });
  }
  return {
    nodeId,
    temporal: { frameCount, frameRate: { numerator: 30, denominator: 1 } },
    motion: { frameCount, tracks: motionTracks },
    assets: [],
    scene: {
      viewport: VIEWPORT,
      style: { background: '#111111' },
      elements: [{
        id: 'rectA',
        kind: 'rect',
        frame: { x: 100, y: 100, width: 200, height: 120 },
        style: { fill: tracks > 0 ? '#ff8800' : '#4a90e2' }
      }],
      instances: [],
      relations: []
    },
    boundary: { anchors: {}, events: {} }
  };
}

function bundle(rootSpec, childSpecs = []) {
  return {
    artifact: artifact('root', rootSpec),
    children: childSpecs.map((spec) => ({ artifact: artifact(spec.id || spec.id_ || 'child', spec), children: [] }))
  };
}

function payload(b, assets = {}) {
  return {
    window: { start: 0, endExclusive: b.artifact.temporal.frameCount },
    bundle: b,
    manifest: { bundleHash: 'h' + Math.abs(hashOf(JSON.stringify(b))).toString(36) },
    assets,
    fonts: [],
    background: 'transparent'
  };
}

function hashOf(s) {
  let h = 0;
  for (let i = 0; i < s.length; i += 1) h = (h * 31 + s.charCodeAt(i)) | 0;
  return h;
}

/** Fill colour of the first RECT found anywhere under the container. */
function firstRectFill(container) {
  let found = null;
  (function walk(node) {
    if (found) return;
    for (const c of node.children || []) {
      if (c.tagName === 'RECT' && c.attributes.fill) { found = c.attributes.fill; return; }
      walk(c);
    }
  })(container);
  return found;
}

/** href of the first IMAGE under the container (asset-binding assertion). */
function firstImageHref(container) {
  let found = null;
  (function walk(current) {
    if (found) return;
    for (const c of current.children || []) {
      if (c.tagName === 'IMAGE' && c.attributes.href) { found = c.attributes.href; return; }
      walk(c);
    }
  })(container);
  return found;
}

function statsOf(windowStub) {
  return windowStub.NodeConsumer.stats();
}

// ---- 1. root static + child dynamic: NOT cached (the P0-03 bug) ------------

{
  const windowStub = makeSandbox(true);
  const p = payload(bundle({ tracks: 0, frameCount: 30 }, [{ id: 'dyn', tracks: 2, frameCount: 30 }]));
  const c1 = makeContainer();
  windowStub.NodeConsumer.mount(c1, JSON.parse(JSON.stringify(p))).render(0);
  const c2 = makeContainer();
  windowStub.NodeConsumer.mount(c2, JSON.parse(JSON.stringify(p))).render(1);
  const c3 = makeContainer();
  windowStub.NodeConsumer.mount(c3, JSON.parse(JSON.stringify(p))).render(29);

  const s = statsOf(windowStub);
  assert(s.builds === 0 && s.hits === 0,
    'a static root with a DYNAMIC child must bypass the cache entirely (got builds=' + s.builds + ' hits=' + s.hits + ')');
  // And the child's picture must actually animate: the orange child rect's
  // sampled opacity differs between frame 0 and frame 29 (the opacity rides
  // the <g> wrapper, so compare via the rect fill presence in both and let
  // the capx lane pin pixels; here we assert the render path ran per frame —
  // three mounts, three fresh builds, no clone).
  assert(firstRectFill(c1) !== null && firstRectFill(c3) !== null,
    'both frames must have painted the composed scene');
}

// ---- 2. root dynamic + child static: NOT cached either ----------------------

{
  const windowStub = makeSandbox(true);
  const p = payload(bundle({ tracks: 3, frameCount: 30 }, [{ id: 'still', tracks: 0, frameCount: 30 }]));
  windowStub.NodeConsumer.mount(makeContainer(), JSON.parse(JSON.stringify(p))).render(0);
  windowStub.NodeConsumer.mount(makeContainer(), JSON.parse(JSON.stringify(p))).render(1);
  const s = statsOf(windowStub);
  assert(s.builds === 0 && s.hits === 0,
    'a DYNAMIC root must never enter the cache, even with a static child (got builds=' + s.builds + ')');
}

// ---- 3. fully static tree: cached — builds once, clones per frame ----------

{
  const windowStub = makeSandbox(true);
  const p = payload(bundle({ tracks: 0, frameCount: 30 }, [{ id: 'still', tracks: 0, frameCount: 30 }]));
  const mounts = [];
  for (const frame of [0, 1, 5, 29]) {
    const c = makeContainer();
    windowStub.NodeConsumer.mount(c, JSON.parse(JSON.stringify(p))).render(frame);
    mounts.push(c);
  }
  const s = statsOf(windowStub);
  assert(s.builds === 1, 'a fully static tree must build exactly once (got builds=' + s.builds + ')');
  assert(s.hits === 3, 'frames 1/5/29 must hit the cache (got hits=' + s.hits + ')');
  // The clone carries the same picture.
  assert(firstRectFill(mounts[0]) === firstRectFill(mounts[3]),
    'cloned frames must carry the identical rect fill');
}

// ---- 4. cache OFF: full rebuild path, zero hits ------------------------------

{
  const windowStub = makeSandbox(false);
  const p = payload(bundle({ tracks: 0, frameCount: 30 }));
  for (const frame of [0, 1, 5, 29]) {
    windowStub.NodeConsumer.mount(makeContainer(), JSON.parse(JSON.stringify(p))).render(frame);
  }
  const s = statsOf(windowStub);
  assert(s.hits === 0, 'flag off must never hit (got hits=' + s.hits + ')');
  assert(s.builds === 0, 'flag off must not consult the cache at all (got builds=' + s.builds + ')');
}

// ---- 5. asset bindings change the cache key ---------------------------------

{
  const windowStub = makeSandbox(true);
  // Fully static bundle WITH an image element bound to an asset id.
  const b = bundle({ tracks: 0, frameCount: 30 });
  b.artifact.scene.elements.push({
    id: 'picA', kind: 'rect', content: { type: 'image', assetId: 'img1' },
    frame: { x: 0, y: 0, width: 50, height: 50 }, style: {}
  });
  // NOTE: drawElement's image branch reads content.type === 'image'.
  const nodeA = makeContainer();
  windowStub.NodeConsumer.mount(nodeA, payload(JSON.parse(JSON.stringify(b)), { img1: 'data:image/png;base64,AAAA' })).render(0);
  const nodeB = makeContainer();
  windowStub.NodeConsumer.mount(nodeB, payload(JSON.parse(JSON.stringify(b)), { img1: 'data:image/png;base64,BBBB' })).render(0);
  const s = statsOf(windowStub);
  assert(s.builds === 2, 'different asset bindings must be DIFFERENT cache keys (got builds=' + s.builds + ')');
  assert(s.hits === 0, 'no clone across different bindings (got hits=' + s.hits + ')');
  const hrefA = firstImageHref(nodeA);
  const hrefB = firstImageHref(nodeB);
  assert(hrefA !== null && hrefB !== null && hrefA !== hrefB,
    'each node must carry its own binding\'s data URI (A=' + hrefA + ' B=' + hrefB + ')');
}

console.log('PASS consumer static cache recursion + stats + binding key (P0-03)');

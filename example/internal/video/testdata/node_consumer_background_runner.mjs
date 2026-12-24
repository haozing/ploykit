// Background-ownership harness for node-consumer.js (gap F, stage 3.5).
//
// The consumer used to decide whether a node owns the page background by
// measuring browser layout (element at 0,0 and box ~= canvas). That is gone:
// it obeys the exporter's declaration in payload.background. This harness
// pins, without a browser:
//
//   1. background "page"            -> an opaque full-viewport rect is painted
//                                     first (behind every element);
//   2. background "transparent"     -> no background rect at all, even though
//                                     scene.style.background has a colour and
//                                     even when the container sits at 0,0 and
//                                     fills its parent (the old heuristic would
//                                     have said "full bleed");
//   3. background absent / unknown   -> no background rect (a payload that does
//                                     not state it never gets a guessed one);
//   4. layout is irrelevant         -> the container's left/top/width/height and
//                                     its parent's size are never read;
//   5. nested children never own the page, whatever the root declares.
//
// Runs in Node/V8 with a minimal DOM stub (the same shape as
// node_consumer_error_runner.mjs).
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

// appendChild / firstChild are installed per node so the root container can
// specialise innerHTML (clearing children) without affecting SVG children.
function makeElement(tagName) {
  const node = makeNode(tagName);
  node.setAttribute = function (name, value) { this.attributes[name] = String(value); };
  node.appendChild = function (child) { this.children.push(child); return child; };
  Object.defineProperty(node, 'firstChild', { get() { return this.children[0] || null; } });
  return node;
}

function makeContainer(layout) {
  const container = makeElement('div');
  // Lay the container out like the OLD heuristic's "full bleed" case: at 0,0
  // and exactly the size of its parent. Layout objects are present on purpose,
  // with accessors that record whether the consumer ever reads them.
  const reads = { left: 0, top: 0, offsetWidth: 0, offsetHeight: 0, parentWidth: 0, parentHeight: 0, parentElement: 0 };
  Object.defineProperty(container.style, 'left', { get() { reads.left += 1; return '0px'; }, set() {} });
  Object.defineProperty(container.style, 'top', { get() { reads.top += 1; return '0px'; }, set() {} });
  Object.defineProperty(container, 'offsetWidth', { get() { reads.offsetWidth += 1; return 960; } });
  Object.defineProperty(container, 'offsetHeight', { get() { reads.offsetHeight += 1; return 540; } });
  const parent = { clientWidth: 0, clientHeight: 0 };
  Object.defineProperty(parent, 'clientWidth', { get() { reads.parentWidth += 1; return 960; } });
  Object.defineProperty(parent, 'clientHeight', { get() { reads.parentHeight += 1; return 540; } });
  Object.defineProperty(container, 'parentElement', { get() { reads.parentElement += 1; return parent; } });
  let html = '';
  Object.defineProperty(container, 'innerHTML', {
    get() { return html; },
    set(value) {
      html = String(value);
      if (html === '') container.children.length = 0;
    }
  });
  void layout;
  return { container, reads };
}

const documentStub = {
  createElement: (tagName) => makeElement(tagName),
  createElementNS: (_ns, tagName) => makeElement(tagName),
  getElementById: () => null,
  head: { appendChild() {} }
};

const windowStub = {
  __player: { ready: true, error: null },
  console: { error() {}, warn() {} }
};

const sandbox = { window: windowStub, document: documentStub, console: windowStub.console };
vm.runInNewContext(fs.readFileSync(consumerPath, 'utf8'), sandbox, { filename: consumerPath });
const consumer = windowStub.NodeConsumer;
assert(consumer && typeof consumer.mount === 'function', 'node-consumer.js did not expose window.NodeConsumer.mount');

// ---- the consumer source must not carry the old heuristic at all ----------

const source = fs.readFileSync(consumerPath, 'utf8');
assert(source.indexOf('fullBleed') === -1, 'node-consumer.js still mentions fullBleed');
for (const layoutRead of ['offsetWidth', 'offsetHeight', 'clientWidth', 'clientHeight', 'parentElement']) {
  assert(source.indexOf(layoutRead) === -1,
    'node-consumer.js still measures layout: found ' + layoutRead);
}
// container.style.left / .top are WRITTEN for nested layers ('0px'), never read.
assert(!/parseFloat\(\s*container\.style\.(left|top)/.test(source),
  'node-consumer.js still reads the container position');

// ---- payload factory -------------------------------------------------------

const VIEWPORT = { width: 960, height: 540 };
const PAGE_COLOR = '#fffdf5';

function artifact(nodeId, extra = {}) {
  return {
    nodeId,
    temporal: { frameCount: 30, frameRate: { numerator: 30, denominator: 1 } },
    motion: { frameCount: 30, tracks: [] },
    assets: [],
    scene: {
      viewport: VIEWPORT,
      style: Object.prototype.hasOwnProperty.call(extra, 'background')
        ? { background: extra.background }
        : { background: PAGE_COLOR },
      elements: [{
        id: 'card',
        kind: 'rect',
        frame: { x: 100, y: 100, width: 200, height: 120 },
        style: { fill: '#4a90e2' }
      }],
      instances: extra.instances || [],
      relations: []
    },
    boundary: { anchors: {}, events: {} }
  };
}

function payload(overrides = {}) {
  const bundle = { artifact: artifact('root', overrides.artifact || {}), children: overrides.children || [] };
  return {
    window: { start: 0, endExclusive: 30 },
    bundle,
    assets: {},
    fonts: [],
    ...overrides.payload
  };
}

/** The <svg> the consumer appended for the last rendered frame. */
function renderedSvg(container) {
  const root = container.children[container.children.length - 1];
  assert(root && root.tagName === 'SVG', 'consumer must append an <svg> root');
  return root;
}

/**
 * The page-background rect if the consumer painted one.
 *
 * The consumer appends the page rect DIRECTLY under the <svg> root (first
 * child, behind everything), while every element is wrapped in its own <g>.
 * So "a direct RECT child of the root that covers the viewport" identifies the
 * page background unambiguously — an element rect can never look like one.
 */
function backgroundRect(container) {
  const svg = renderedSvg(container);
  const first = svg.children[0];
  if (!first || first.tagName !== 'RECT') return null;
  const full = String(first.attributes.width) === String(VIEWPORT.width)
    && String(first.attributes.height) === String(VIEWPORT.height)
    && String(first.attributes.x) === '0' && String(first.attributes.y) === '0';
  if (!full) return null; // not the page background
  return first;
}

/** RECTs anywhere below a node, EXCLUDING direct children of the node itself. */
function nestedRects(node) {
  const found = [];
  (function walk(current) {
    for (const child of current.children || []) {
      if (child.tagName === 'RECT') found.push(child);
      walk(child);
    }
  })(node);
  return found;
}

/** RECTs the elements drew: nested in <g> wrappers, i.e. not the page rect. */
function elementRects(container) {
  return nestedRects(renderedSvg(container));
}

function countRects(container) {
  return elementRects(container).length;
}

function render(overrides) {
  const { container, reads } = makeContainer();
  consumer.mount(container, payload(overrides)).render(0);
  assert(windowStub.__player.error === null, 'consumer must not report an error: ' + windowStub.__player.error);
  return { container, reads };
}

// ---- 1. "page" paints the page background first ------------------------------

{
  const { container } = render({ payload: { background: 'page' } });
  const rect = backgroundRect(container);
  assert(rect, 'background "page" must paint a full-viewport rect as the first child');
  assert(String(rect.attributes.fill) === PAGE_COLOR,
    'the page rect must use artifact.scene.style.background, got fill=' + rect.attributes.fill);
  assert(String(rect.attributes.opacity) !== '0', 'the page rect must be opaque');
}

// ---- 2. "transparent" never paints it — even in the old "full bleed" pose ----

{
  const { container } = render({ payload: { background: 'transparent' } });
  assert(backgroundRect(container) === null,
    'background "transparent" must not paint a page rect although scene.style.background has a colour '
    + 'and the container sits at 0,0 filling its parent (the pose the old heuristic called full bleed)');
  // The element rect is still drawn: transparency is about the PAGE only.
  assert(countRects(container) === 1, 'transparent must still draw the element rect');
}

// ---- 3. absent / unknown declaration -> no background ----------------------

for (const [label, overrides] of [
  ['absent', {}],
  ['undefined', { payload: { background: undefined } }],
  ['null', { payload: { background: null } }],
  ['"Page" (case)', { payload: { background: 'Page' } }],
  ['"none"', { payload: { background: 'none' } }],
  ['true', { payload: { background: true } }],
]) {
  const { container } = render(overrides);
  assert(backgroundRect(container) === null,
    'background ' + label + ' must not paint a page rect (never guess an owner)');
  assert(countRects(container) === 1, 'background ' + label + ' must still draw the element rect');
}

// ---- 4. "page" with no colour has nothing to paint --------------------------

{
  const { container } = render({
    payload: { background: 'page' },
    artifact: { background: undefined }
  });
  assert(backgroundRect(container) === null,
    'background "page" with no scene.style.background must paint nothing (and must not throw)');

  const empty = render({ payload: { background: 'page' }, artifact: { background: '' } });
  assert(backgroundRect(empty.container) === null, 'background "page" with an empty colour must paint nothing');
}

// ---- 5. layout is never consulted -------------------------------------------

{
  for (const declared of ['page', 'transparent', undefined]) {
    const { reads } = render({ payload: declared === undefined ? {} : { background: declared } });
    for (const [name, count] of Object.entries(reads)) {
      assert(count === 0,
        'the consumer read container layout (' + name + ' x' + count + ') for background=' + declared
        + ': the decision must come from the declaration, not from measurement');
    }
  }
}

// ---- 6. nested children never own the page -----------------------------------

{
  const child = {
    artifact: artifact('child'),
    children: []
  };
  const parent = artifact('root', {
    instances: [{
      id: 'child-instance',
      definition: { name: 'card', version: '1' },
      frame: { x: 240, y: 160, width: 480, height: 270 },
      frameOffset: 0,
      boundaryHash: '0'.repeat(64)
    }]
  });
  for (const declared of ['page', 'transparent']) {
    const { container } = render({
      payload: { background: declared },
      // Only the ROOT payload carries the declaration; the child payload is
      // built inside the consumer and carries none.
      children: [child],
      artifact: { instances: parent.scene.instances }
    });
    const svg = renderedSvg(container);
    const rootPaintedPage = backgroundRect(container) !== null;
    assert(rootPaintedPage === (declared === 'page'), 'root must follow its own declaration (' + declared + ')');

    // Find the nested <svg> and count its full-viewport rects. The child has
    // no background declaration, so it must paint none.
    const nested = [];
    (function walk(node) {
      for (const c of node.children || []) {
        if (c.tagName === 'SVG') nested.push(c);
        walk(c);
      }
    })(svg);
    assert(nested.length === 1, 'expected exactly one nested <svg>, got ' + nested.length);

    // Look at EVERY rect the child drew (its element sits inside a <g>).
    const childRects = nestedRects(nested[0]);
    assert(childRects.length === 1, 'the nested child must draw exactly its one element rect, got ' + childRects.length);
    // The child's element is 200x120 at (100,100). A page background would be
    // a full-viewport rect at the origin — which is exactly what must not exist.
    const childPageRects = childRects.filter((c) => String(c.attributes.width) === String(VIEWPORT.width)
      && String(c.attributes.height) === String(VIEWPORT.height));
    assert(childPageRects.length === 0,
      'a nested child must never paint a page rect (it is a layer in its parent), declared=' + declared);
    // And the nested <svg> root itself has no direct rect child behind the <g>.
    assert(!nested[0].children.some((c) => c.tagName === 'RECT'),
      'the nested <svg> must not start with a page rect, declared=' + declared);
  }
}

console.log('PASS consumer background ownership (page / transparent / undeclared / nested)');

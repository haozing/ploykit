// Runtime-failure harness for node-consumer.js (stage 0, gap 2/4).
//
// Proves, without a browser and without a broken node package:
//   1. a consumer runtime exception records window.__player.error
//      (NODE_CONSUMER_ERROR: <message>), leaves the container EMPTY (the old
//      behaviour painted red error text into the captured frame and the render
//      job still reported success), and latches — later frames do not paint
//      over the failure;
//   2. ensureFonts registers fonts for EVERY mounted node, deduped by the font
//      storage key, appending rules to one shared <style> element.
//
// Runs in Node/V8 with a minimal DOM stub (mount only needs createElement,
// createElementNS, getElementById, head.appendChild, container.innerHTML).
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
  const node = {
    tagName: String(tagName).toUpperCase(),
    style: {},
    children: [],
    attributes: {},
    textContent: '',
    setAttribute(name, value) { this.attributes[name] = String(value); },
    appendChild(child) { this.children.push(child); return child; },
    get firstChild() { return this.children[0] || null; }
  };
  return node;
}

function makeContainer() {
  const container = makeNode('div');
  container.nodeType = 1;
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

const styleRegistry = new Map();
const documentStub = {
  createElement: (tagName) => makeNode(tagName),
  createElementNS: (_ns, tagName) => makeNode(tagName),
  getElementById: (id) => styleRegistry.get(id) || null,
  head: {
    children: [],
    appendChild(element) {
      this.children.push(element);
      if (element.id) styleRegistry.set(element.id, element);
      return element;
    }
  },
  fonts: { ready: Promise.resolve() }
};

const consoleErrors = [];
const windowStub = {
  __player: { ready: true, error: null },
  console: {
    error: (...args) => consoleErrors.push(args.map((a) => String(a)).join(' ')),
    warn: (...args) => consoleErrors.push(args.map((a) => String(a)).join(' '))
  }
};

const sandbox = { window: windowStub, document: documentStub, console: windowStub.console };
vm.runInNewContext(fs.readFileSync(consumerPath, 'utf8'), sandbox, { filename: consumerPath });
const consumer = windowStub.NodeConsumer;
assert(consumer && typeof consumer.mount === 'function', 'node-consumer.js did not expose window.NodeConsumer.mount');

// ---- fixtures --------------------------------------------------------------

// A minimal but structurally valid artifact: one rect element, no motion.
const goodPayload = {
  window: { start: 0, endExclusive: 10 },
  bundle: {
    artifact: {
      nodeId: 'mini',
      temporal: { frameCount: 10, frameRate: { numerator: 30, denominator: 1 } },
      motion: { frameCount: 10, tracks: [] },
      assets: [],
      scene: {
        viewport: { width: 100, height: 100 },
        elements: [{
          id: 'e1',
          kind: 'rect',
          frame: { x: 0, y: 0, width: 100, height: 100 },
          style: { fill: '#ff0000' }
        }],
        instances: [],
        relations: []
      }
    },
    children: []
  },
  assets: {},
  fonts: []
};

// null bundle → renderArtifact throws while reading payload.bundle.artifact.
const badPayload = {
  window: { start: 0, endExclusive: 10 },
  bundle: null,
  assets: {},
  fonts: []
};

// ---- 1. control: a healthy payload mounts an SVG root ----------------------

const controlContainer = makeContainer();
const control = consumer.mount(controlContainer, goodPayload);
control.render(0);
assert(controlContainer.children.length === 1, 'control: one root appended');
assert(controlContainer.children[0].tagName === 'SVG', 'control: root is an <svg>');
assert(windowStub.__player.error === null, 'control: no player error recorded');

// ---- 2. runtime exception → __player.error, empty container ----------------

const badContainer = makeContainer();
const bad = consumer.mount(badContainer, badPayload);
bad.render(0);

assert(badContainer.children.length === 0, 'failed render must not append any frame content');
assert(badContainer.innerHTML === '', 'failed render must leave the container empty');
const playerError = windowStub.__player.error;
assert(typeof playerError === 'string', 'window.__player.error must be set');
assert(playerError.indexOf('NODE_CONSUMER_ERROR') === 0,
  'player error must carry NODE_CONSUMER_ERROR, got: ' + playerError);
assert(playerError.length > 'NODE_CONSUMER_ERROR: '.length, 'player error must carry the underlying message');
assert(consoleErrors.some((line) => line.indexOf('NODE_CONSUMER_ERROR') === 0),
  'console.error must report the failure');

// Latched: a later frame must not paint over the failure.
bad.render(1);
assert(badContainer.children.length === 0, 'a failed mount stays empty on later frames');

// ---- 3. ensureFonts: multi-node registration, deduped by key --------------

function font(entry) { return entry; }
function countOccurrences(haystack, needle) {
  return haystack.split(needle).length - 1;
}

const fontA = font({ key: 'video/ws/fonts/a.woff2', family: 'Fam A', artifactFamily: 'A Stack', url: 'data:font/woff2;base64,AA' });
const fontB = font({ key: 'video/ws/fonts/b.woff2', family: 'Fam B', artifactFamily: 'B Stack', url: 'data:font/woff2;base64,BB' });
// A quoted CJK stack like the real music-visual bundles ship; only used when
// the host family is absent (quotations must be neutralized, CJK must survive).
const fontStack = font({
  key: 'video/ws/fonts/stack.woff2',
  family: '',
  artifactFamily: '"KaiTi", "楷体", "Segoe Print", cursive',
  url: 'data:font/woff2;base64,CC'
});

consumer.mount(makeContainer(), { fonts: [fontA] });
consumer.mount(makeContainer(), { fonts: [fontB, fontA] }); // node 2: B + duplicate A
consumer.mount(makeContainer(), { fonts: [fontA, fontStack] }); // node 3: duplicate A + stack

const style = documentStub.getElementById('node-consumer-fonts');
assert(style, 'a node-consumer-fonts <style> element must exist');
const css = style.textContent;
assert(countOccurrences(css, 'font-family:"Fam A"') === 1, 'font A registered exactly once across mounts');
assert(countOccurrences(css, 'font-family:"Fam B"') === 1, 'font B registered by the second node');
assert(countOccurrences(css, 'font-family:"KaiTi, 楷体, Segoe Print, cursive"') === 1,
  'quoted/CJK artifact stack survives with quotes neutralized, got: ' + css);
assert(css.indexOf('video/ws/fonts') === -1, 'storage keys are never spliced into CSS');
assert(countOccurrences(css, '@font-face') === 3, 'one rule per distinct font key, got: ' + css);

console.log('PASS consumer runtime error + multi-node font registration');

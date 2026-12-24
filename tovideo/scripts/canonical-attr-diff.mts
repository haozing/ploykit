// What did canonicalization change, attribute by attribute?
//
//   node node-compiler/node_modules/tsx/dist/cli.mjs scripts/canonical-attr-diff.mts <svg>
//
// When verify-canonical-raster.mts reports DIFFERENT, do not compare SVG text
// by eye: this lists every DROPPED / CHANGED / ADDED attribute between the
// author's file and the canonical form, in document order. A difference that
// matters hides among a dozen harmless ones (dropped x="0", commas turned to
// spaces), and the way to find it is to read this list and ask of each line
// "is 0 the default here?".
//
// It compares ATTRIBUTES ONLY: element names, order and nesting are not
// reported, and neither is text content (a difference inside <text> is
// invisible here — see the text-layout bug in free-scene-sanitize/serialize.ts).
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { sanitizeSvg } from '../free-scene-sanitize/dist/index.js';
import type { XmlElement } from '../free-scene-sanitize/dist/xml.js';

interface Node {
  name: string;
  attrs: Record<string, string>;
  path: string;
  kids: Node[];
}
interface Parsed {
  ok: true;
  root: XmlElement;
}

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const require = createRequire(join(ROOT, 'measurement-resvg', 'package.json'));
// The sanitizer's own strict parser, so the diff sees what the sanitizer saw.
const { parseXml } = require('../free-scene-sanitize/dist/xml.js') as { parseXml(source: string): Parsed | { ok: false } };

function shape(node: XmlElement, path: string): Node {
  const attrs: Record<string, string> = {};
  for (const attribute of node.attributes) attrs[attribute.name] = attribute.value;
  const kids: Node[] = [];
  let index = 0;
  for (const child of node.children) {
    if (child.kind === 'element') {
      kids.push(shape(child, `${path}/${child.name}[${index}]`));
      index += 1;
    }
  }
  return { name: node.name, attrs, path, kids };
}
const flatten = (node: Node, out: Node[] = []): Node[] => {
  out.push(node);
  for (const kid of node.kids) flatten(kid, out);
  return out;
};

const file = process.argv[2];
if (file === undefined) {
  console.log('usage: canonical-attr-diff.mts <svg>');
  process.exit(2);
}
const source = readFileSync(file, 'utf8');
const result = sanitizeSvg(source);
if (!result.ok) {
  console.log('REJECTED', JSON.stringify(result.errors, null, 1));
  process.exit(1);
}
const before = parseXml(source);
const after = parseXml(result.svg);
if (!before.ok || !after.ok) {
  console.log('could not parse');
  process.exit(1);
}
const a = flatten(shape(before.root, 'svg'));
const b = flatten(shape(after.root, 'svg'));
console.log(`elements: original=${a.length} canonical=${b.length}`);
let differences = 0;
for (let i = 0; i < Math.min(a.length, b.length); i += 1) {
  const x = a[i];
  const y = b[i];
  if (x === undefined || y === undefined) break;
  if (x.name !== y.name) {
    differences += 1;
    console.log(`  NAME DIFF at ${i}: ${x.name} vs ${y.name}`);
    continue;
  }
  const keys = new Set([...Object.keys(x.attrs), ...Object.keys(y.attrs)]);
  for (const key of keys) {
    const p = x.attrs[key];
    const q = y.attrs[key];
    if (p === q) continue;
    differences += 1;
    if (q === undefined) console.log(`  DROPPED ${x.path} ${key}="${p}"`);
    else if (p === undefined) console.log(`  ADDED   ${x.path} ${key}="${q}"`);
    else console.log(`  CHANGED ${x.path} ${key}: "${p}" -> "${q}"`);
  }
}
console.log(`total differences: ${differences}`);

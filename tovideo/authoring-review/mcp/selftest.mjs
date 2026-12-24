#!/usr/bin/env node
/**
 * End-to-end MCP self test for the authoring-review server.
 * Run: node mcp/selftest.mjs
 */

import { readFile } from 'node:fs/promises';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StdioClientTransport } from '@modelcontextprotocol/sdk/client/stdio.js';

const here = dirname(fileURLToPath(import.meta.url));
const serverPath = resolve(here, 'server.mjs');
const examplePath = resolve(here, '..', 'examples', 'demo-intent.json');

const example = JSON.parse(await readFile(examplePath, 'utf8'));
const intent = example.intent ?? example;
const context = example.context;

const failures = [];
function expect(name, condition, detail = '') {
  if (condition) {
    console.log(`PASS  ${name}`);
  } else {
    failures.push(`${name}${detail ? `: ${detail}` : ''}`);
    console.log(`FAIL  ${name}${detail ? `: ${detail}` : ''}`);
  }
}

const transport = new StdioClientTransport({
  command: process.execPath,
  args: [serverPath],
  cwd: resolve(here, '..'),
  stderr: 'inherit',
});
const client = new Client({ name: 'authoring-review-selftest', version: '0.1.0' });
await client.connect(transport);

try {
  const tools = await client.listTools();
  expect('tools/list exposes review_intent', tools.tools.some((tool) => tool.name === 'review_intent'));

  const reviewed = await client.callTool({
    name: 'review_intent',
    arguments: { intent, ...(context !== undefined ? { context } : {}) },
  });
  const text = reviewed.content?.find((item) => item.type === 'text');
  if (!text) throw new Error('review_intent returned no text content');
  const review = JSON.parse(text.text);
  const images = (reviewed.content ?? []).filter((item) => item.type === 'image');

  expect('review_intent returns a coarse verdict',
    review.summary === 'PASS' || review.summary === 'WARN' || review.summary === 'FAIL', review.summary);
  expect('review_intent returns five coarse checks',
    Array.isArray(review.checks) && review.checks.length === 5);
  expect('review_intent returns two inline PNG images',
    images.length === 2
    && images.every((item) => item.mimeType === 'image/png' && item.data.length > 1000));
  expect('review_intent keeps the information budget',
    !JSON.stringify(review).includes('"anchors"')
    && !JSON.stringify(review).includes('pixelDiff')
    && !JSON.stringify(review).includes('diffPixels'));
} finally {
  await client.close();
}

console.log('');
if (failures.length > 0) {
  console.log(`Authoring MCP self test failed (${failures.length}):`);
  for (const failure of failures) console.log(`- ${failure}`);
  process.exitCode = 1;
} else {
  console.log('Authoring MCP self test passed.');
}

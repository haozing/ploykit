#!/usr/bin/env node
/**
 * MCP stdio server for Mode A authoring observation.
 *
 * Tool:
 *   review_intent   intent + context -> coarse checks + contact sheet + motion strip
 *
 * This server lives outside `node-compiler`: the compiler package stays
 * self-contained, and the authoring agent configures both MCP servers.
 * It imports only the built `authoring-review` entry (`../dist/index.js`).
 */

import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import { Server } from '@modelcontextprotocol/sdk/server/index.js';
import { StdioServerTransport } from '@modelcontextprotocol/sdk/server/stdio.js';
import { CallToolRequestSchema, ListToolsRequestSchema } from '@modelcontextprotocol/sdk/types.js';

import { reviewIntent } from '../dist/index.js';

const SERVER_INFO = { name: 'authoring-review', version: '0.1.0' };

const reviewIntentTool = {
  name: 'review_intent',
  description:
    'Compile a v5 Node Intent and return a COARSE authoring review: PASS/WARN/FAIL checks, '
    + 'a contact sheet image and a motion strip image. It deliberately omits pixel diffs, '
    + 'anchor coordinates and tuning advice: use it to judge whether the whole composition '
    + 'works, not to tune micro details. Micro details belong to the extension author.',
  inputSchema: {
    type: 'object',
    additionalProperties: false,
    required: ['intent'],
    properties: {
      intent: {
        type: 'object',
        description: 'The v5 NodeIntent (see intent.schema.json).',
      },
      context: {
        type: 'object',
        description: 'Optional partial Node Context; defaults match compile_intent.',
        additionalProperties: true,
      },
      safeZone: {
        type: 'string',
        enum: ['none', 'tiktok'],
        description: 'Optional safe-zone band. Default none.',
      },
    },
  },
};

async function handleReviewIntent(args) {
  if (args === null || typeof args !== 'object') throw new Error('arguments must be an object');
  if (args.intent === undefined) throw new Error('missing required argument: intent');
  if (args.safeZone !== undefined && args.safeZone !== 'none' && args.safeZone !== 'tiktok') {
    throw new Error('safeZone must be "none" or "tiktok".');
  }
  if (args.context !== undefined && args.context !== null && typeof args.context === 'object'
    && args.context.viewport !== undefined) {
    const viewport = args.context.viewport;
    if (viewport === null || typeof viewport !== 'object'
      || !Number.isFinite(viewport.width) || !Number.isFinite(viewport.height)
      || viewport.width <= 0 || viewport.height <= 0
      || viewport.width > 4096 || viewport.height > 4096) {
      throw new Error('context.viewport width and height must be positive numbers <= 4096.');
    }
  }

  const outDir = await mkdtemp(join(tmpdir(), 'authoring-review-'));
  try {
    const result = await reviewIntent({
      intent: args.intent,
      ...(args.context !== undefined ? { context: args.context } : {}),
      ...(args.safeZone !== undefined ? { safeZone: args.safeZone } : {}),
      outDir,
    });
    const content = [{
      type: 'text',
      // Image paths point into a temp directory that is removed below; expose
      // the image names only, the actual pixels travel as image blocks.
      text: JSON.stringify({ ...result, images: Object.keys(result.images ?? {}) }, null, 2),
    }];
    for (const key of ['contactSheet', 'motionStrip']) {
      const path = result.images?.[key];
      if (typeof path !== 'string') continue;
      const data = await readFile(path);
      content.push({
        type: 'image',
        data: data.toString('base64'),
        mimeType: 'image/png',
      });
    }
    return { content };
  } finally {
    await rm(outDir, { recursive: true, force: true });
  }
}

const server = new Server(SERVER_INFO, { capabilities: { tools: {} } });

server.setRequestHandler(ListToolsRequestSchema, async () => ({
  tools: [reviewIntentTool],
}));

server.setRequestHandler(CallToolRequestSchema, async (request) => {
  const { name, arguments: args } = request.params;
  try {
    if (name === 'review_intent') return await handleReviewIntent(args);
    return {
      content: [{ type: 'text', text: `Unknown tool "${name}". Available: review_intent.` }],
      isError: true,
    };
  } catch (error) {
    console.error('[authoring-review] tool failed:', error instanceof Error ? error.stack ?? error.message : String(error));
    const message = error instanceof Error ? error.message : String(error);
    const sanitized = message.split('\n')[0].replace(/[A-Za-z]:[\\/][^\s'"]*/gu, '<path>').replace(/\/[^\s'"]+\/[^\s'"]*/gu, '<path>');
    return {
      content: [{ type: 'text', text: JSON.stringify({ ok: false, error: { message: sanitized } }) }],
      isError: true,
    };
  }
});

const transport = new StdioServerTransport();
await server.connect(transport);

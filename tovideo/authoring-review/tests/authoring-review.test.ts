import { mkdtemp, readFile, rm, stat } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { afterEach, describe, expect, it } from 'vitest';

import type { NodeIntent } from 'semantic-node-compiler';

import { reviewIntent, runCoarseChecks, selectKeyframes, selectMotionStripFrames } from '../src/index.js';
import { compileNodeIntent } from '../src/compiler.js';
import { resolveContext } from '../src/context.js';
import { resolveContactColumns } from '../src/review.js';
import { renderFrameSvg } from '../src/svg.js';

const DEMO_PATH = fileURLToPath(new URL('../examples/demo-intent.json', import.meta.url));
const cleanupDirs: string[] = [];

afterEach(async () => {
  await Promise.all(cleanupDirs.splice(0).map((directory) => rm(directory, { recursive: true, force: true })));
});

async function temporaryOutDir(): Promise<string> {
  const directory = await mkdtemp(join(tmpdir(), 'authoring-review-'));
  cleanupDirs.push(directory);
  return directory;
}

async function loadDemo(): Promise<{ intent: NodeIntent; context: Record<string, unknown> }> {
  const document = JSON.parse(await readFile(DEMO_PATH, 'utf8')) as {
    intent: NodeIntent;
    context: Record<string, unknown>;
  };
  return document;
}

function asIntent(value: unknown): NodeIntent {
  return value as unknown as NodeIntent;
}

/** Tests use the fast fake metric backend unless a case overrides it. */
function review(input: Parameters<typeof reviewIntent>[0]) {
  return reviewIntent({ measurement: 'fake', ...input });
}

describe('keyframe plan', () => {
  it('derives event frames and de-duplicates them', () => {
    const frames = selectKeyframes({
      boundary: {
        events: {
          enter: { start: 0, end: 10 },
          emphasis: { start: 10, end: 20 },
          // `complete` ends on the last frame, so "complete" and "last" collapse.
          complete: { start: 20, end: 100 },
        },
      },
      temporal: { frameCount: 100 },
    });

    expect(frames.map((frame) => frame.frame)).toEqual([0, 9, 14, 99]);
    expect(frames.map((frame) => frame.label)).toEqual(['enter.start', 'enter.end', 'emphasis', 'complete']);
    expect(new Set(frames.map((frame) => frame.frame)).size).toBe(frames.length);
  });

  it('falls back to 0 / 1/4 / 1/2 / 3/4 / last when event windows are missing', () => {
    const frames = selectKeyframes({ boundary: { events: {} }, temporal: { frameCount: 100 } });
    expect(frames.map((frame) => frame.frame)).toEqual([0, 25, 50, 74, 99]);
    expect(frames.map((frame) => frame.label)).toEqual(['start', 'quarter', 'half', 'three-quarter', 'last']);

    const enterOnly = selectKeyframes({
      boundary: { events: { enter: { start: 0, end: 10 } } },
      temporal: { frameCount: 100 },
    });
    expect(enterOnly.map((frame) => frame.frame)).toEqual([0, 9, 25, 50, 74, 99]);
    expect(enterOnly.map((frame) => frame.label)).toEqual([
      'enter.start',
      'enter.end',
      'quarter',
      'half',
      'three-quarter',
      'last',
    ]);

    const short = selectKeyframes({ boundary: { events: {} }, temporal: { frameCount: 2 } });
    expect(short.map((frame) => frame.frame)).toEqual([0, 1]);
    expect(short.map((frame) => frame.label)).toEqual(['start', 'last']);
  });
});

describe('motion strip plan', () => {
  it('samples 10 frames inside a long enter window and degrades to the whole timeline', () => {
    const inside = selectMotionStripFrames({
      boundary: { events: { enter: { start: 10, end: 30 } } },
      temporal: { frameCount: 100 },
    });
    expect(inside).toHaveLength(10);
    expect(inside[0]?.frame).toBe(10);
    expect(inside.at(-1)?.frame).toBe(29);
    expect(inside.every((frame) => frame.frame >= 10 && frame.frame <= 29)).toBe(true);

    const shortWindow = selectMotionStripFrames({
      boundary: { events: { enter: { start: 10, end: 14 } } },
      temporal: { frameCount: 100 },
    });
    expect(shortWindow).toHaveLength(10);
    expect(shortWindow[0]?.frame).toBe(0);
    expect(shortWindow.at(-1)?.frame).toBe(99);
  });
});

describe('contact sheet columns', () => {
  it('defaults to at most 3 columns and honours an explicit column count', () => {
    expect(resolveContactColumns(undefined, 6)).toBe(3);
    expect(resolveContactColumns(undefined, 2)).toBe(2);
    expect(resolveContactColumns(2, 6)).toBe(2);
    expect(resolveContactColumns(9, 6)).toBe(6);
  });
});

describe('relation rendering', () => {
  it('draws dashed connectors, arrow heads and labels once the reveal threshold passes', async () => {
    const compiled = await compileNodeIntent(asIntent({
      specVersion: '5',
      nodeId: 'relation-demo',
      style: 'default',
      children: [
        { id: 'left', type: 'rect', fill: '#eef1f5', size: { width: 300, height: 160 }, role: 'data' },
        { id: 'right', type: 'rect', fill: '#dcfce7', size: { width: 300, height: 160 }, role: 'data' },
      ],
      layout: { mode: 'flow', direction: 'row', gap: 90 },
      relations: [{
        id: 'bridge',
        type: 'connect',
        from: { ref: 'left', anchor: 'auto' },
        to: { ref: 'right', anchor: 'auto' },
        render: { strokePattern: 'dashed', markerEnd: 'arrow' },
        label: { text: '衔接', align: 'center', side: 'auto' },
      }],
      motions: [{
        id: 'draw-bridge',
        preset: 'draw',
        target: 'bridge',
        after: ['left.enter.end', 'right.enter.end'],
      }],
      timeline: { end: 90 },
    }), resolveContext(undefined));

    expect(compiled.ok).toBe(true);
    if (!compiled.ok) return;

    const bundle = { artifact: compiled.artifact, children: compiled.children };
    const last = compiled.artifact.temporal.frameCount - 1;
    const finished = renderFrameSvg(bundle, last);
    expect(finished).toContain('stroke-dasharray="6 4"');
    expect(finished).toContain('衔接');
    expect(finished).toContain('<polygon');

    const start = renderFrameSvg(bundle, 0);
    expect(start).not.toContain('衔接');
    expect(start).not.toContain('<polygon');
  });
});

describe('coarse checks recursion', () => {
  function text(id: string, frame: { x: number; y: number; width: number; height: number }) {
    return {
      id,
      kind: 'text',
      role: 'title',
      frame,
      style: { fill: '#111111' },
      content: {
        type: 'text',
        text: id,
        lines: [{ text: id, width: 20 }],
        fontSize: 16,
        fontFamily: 'sans-serif',
        lineHeight: 1.2,
        align: 'left',
      },
    };
  }

  function artifact(nodeId: string, elements: unknown[]) {
    return {
      nodeId,
      scene: {
        viewport: { width: 400, height: 300 },
        elements,
        relations: [],
        instances: [],
        style: { background: '#ffffff' },
      },
      temporal: { frameCount: 30, frameRate: { numerator: 30, denominator: 1 }, windows: {}, instants: {} },
      motion: { frameCount: 30, tracks: [] },
      boundary: { events: { enter: { start: 0, end: 10 } }, anchors: {}, bounds: {}, capabilities: {} },
      diagnostics: [],
      assets: [],
      requirements: [],
    };
  }

  it('catches text overlap inside a child bundle, not only in the root', () => {
    const child = artifact('child', [
      text('left', { x: 0, y: 0, width: 200, height: 40 }),
      text('right', { x: 10, y: 0, width: 200, height: 40 }),
    ]);
    const root = artifact('root', [text('heading', { x: 0, y: 100, width: 200, height: 40 })]);

    const checks = runCoarseChecks({
      intent: asIntent({ specVersion: '5', nodeId: 'root', children: [] }),
      artifact: root as never,
      children: [{ artifact: child, children: [] }] as never,
      safeZone: 'none',
    });

    const overlap = checks.find((check) => check.id === 'text-overlap');
    expect(overlap?.status).toBe('FAIL');
    expect(overlap?.message).toContain('child/left');
    expect(overlap?.message).toContain('child/right');
  });

  it('passes when child text does not overlap', () => {
    const child = artifact('child', [
      text('left', { x: 0, y: 0, width: 180, height: 40 }),
      text('right', { x: 200, y: 0, width: 180, height: 40 }),
    ]);
    const root = artifact('root', []);

    const checks = runCoarseChecks({
      intent: asIntent({ specVersion: '5', nodeId: 'root', children: [] }),
      artifact: root as never,
      children: [{ artifact: child, children: [] }] as never,
      safeZone: 'none',
    });

    expect(checks.find((check) => check.id === 'text-overlap')?.status).toBe('PASS');
  });
});

describe('reviewIntent', () => {
  it('uses the real resvg measurement when requested', async () => {
    const demo = await loadDemo();
    const result = await reviewIntent({
      intent: demo.intent,
      context: demo.context,
      measurement: 'resvg',
    });
    expect(result.artifactSummary.measurement?.id).toBe('resvg-measurement');
    expect(result.artifactSummary.measurement?.version).toBe('1');
  }, 30_000);

  it('returns structured diagnostics instead of throwing when compilation fails', async () => {
    const result = await review({ intent: asIntent({ nodeId: 'broken' }) });

    expect(result.summary).toBe('FAIL');
    expect(result.diagnostics.length).toBeGreaterThan(0);
    expect(result.checks).toHaveLength(1);
    expect(result.checks[0]?.id).toBe('compile');
    expect(result.checks[0]?.status).toBe('FAIL');
    expect(result.frames).toEqual([]);
    expect(result.artifactSummary.frameCount).toBe(0);
  });

  it('flags text that cannot fit its frame (recorded overflow)', async () => {
    const result = await review({
      intent: asIntent({
        specVersion: '5',
        nodeId: 'overflow-case',
        style: 'default',
        layout: { mode: 'free' },
        children: [{
          // One glyph wider than the frame: the character cannot fold, so the
          // compiler records the spill (TEXT_OVERFLOW_RECORDED) and publishes;
          // the coarse overflow check still flags the frame overrun.
          id: 'tiny',
          type: 'text',
          text: 'M',
          textStyle: 'body',
          role: 'title',
          frame: { x: 0, y: 0, width: 6, height: 60 },
        }],
        timeline: { end: 30 },
      }),
    });

    const overflow = result.checks.find((check) => check.id === 'overflow');
    expect(overflow?.status).toBe('FAIL');
    expect(overflow?.message).toContain('Preview text metrics exceed the frame');
    expect(result.summary).toBe('FAIL');
    expect(JSON.stringify(result.diagnostics)).not.toMatch(/px/u);
  });

  it('fails compilation when text truncation is fatal', async () => {
    const result = await review({
      intent: asIntent({
        specVersion: '5',
        nodeId: 'truncated-case',
        style: 'default',
        layout: { mode: 'free' },
        children: [{
          // A foldable sentence in a 100x10 box wraps far past the frame, so
          // the compiler grades it TEXT_TRUNCATED (fatal) and publishes none.
          id: 'tiny',
          type: 'text',
          text: 'This sentence needs far more room than the tiny box provides.',
          textStyle: 'body',
          role: 'title',
          frame: { x: 0, y: 0, width: 100, height: 10 },
        }],
        timeline: { end: 30 },
      }),
    });

    expect(result.summary).toBe('FAIL');
    expect(result.checks).toHaveLength(1);
    expect(result.checks[0]?.id).toBe('compile');
    expect(result.diagnostics.map((item) => item.code)).toContain('TEXT_TRUNCATED');
    expect(result.diagnostics.every((item) => item.severity === 'error')).toBe(true);
    // Mode A still never echoes exact pixel shortfalls.
    expect(JSON.stringify(result.diagnostics)).not.toMatch(/px/u);
    expect(result.artifactSummary.frameCount).toBe(0);
  });

  it('flags overlapping title/label/data text blocks', async () => {
    const result = await review({
      intent: asIntent({
        specVersion: '5',
        nodeId: 'overlap-case',
        style: 'default',
        layout: { mode: 'free' },
        children: [
          {
            id: 'first',
            type: 'text',
            text: 'First block',
            textStyle: 'title',
            role: 'title',
            frame: { x: 100, y: 100, width: 420, height: 140 },
          },
          {
            id: 'second',
            type: 'text',
            text: 'Second block',
            textStyle: 'label',
            role: 'label',
            frame: { x: 110, y: 105, width: 420, height: 140 },
          },
        ],
        timeline: { end: 30 },
      }),
    });

    const overlap = result.checks.find((check) => check.id === 'text-overlap');
    expect(overlap?.status).toBe('FAIL');
    expect(result.summary).toBe('FAIL');
  });

  it('flags text contrast below WCAG AA against the scene background', async () => {
    const result = await review({
      intent: asIntent({
        specVersion: '5',
        nodeId: 'contrast-case',
        style: 'default',
        children: [{
          id: 'white-on-white',
          type: 'text',
          text: 'Invisible text',
          textStyle: 'body',
          role: 'title',
          fill: '#ffffff',
        }],
        timeline: { end: 30 },
      }),
    });

    const contrast = result.checks.find((check) => check.id === 'contrast');
    expect(contrast?.status).toBe('FAIL');
    expect(contrast?.message).toMatch(/WCAG AA/u);
    expect(result.summary).toBe('FAIL');
  });

  it('warns when text enters the bottom 12% TikTok UI band', async () => {
    const result = await review({
      intent: asIntent({
        specVersion: '5',
        nodeId: 'safe-zone-case',
        style: 'default',
        layout: { mode: 'free' },
        children: [{
          id: 'bottom-caption',
          type: 'text',
          text: '底部提示',
          textStyle: 'body',
          role: 'label',
          frame: { x: 40, y: 1700, width: 700, height: 120 },
        }],
        timeline: { end: 30 },
      }),
      context: { viewport: { width: 1080, height: 1920 } },
      safeZone: 'tiktok',
    });

    const safeZone = result.checks.find((check) => check.id === 'safe-zone');
    expect(safeZone?.status).toBe('WARN');
    expect(result.summary).toBe('WARN');
  });

  it('writes review.json without anchor coordinates or pixel-diff fields', async () => {
    const demo = await loadDemo();
    const outDir = await temporaryOutDir();
    const result = await review({
      intent: demo.intent,
      context: demo.context,
      outDir,
    });

    expect(result.summary).toBe('PASS');
    const document = JSON.parse(await readFile(join(outDir, 'review.json'), 'utf8')) as Record<string, unknown>;
    expect(Object.keys(document).sort()).toEqual([
      'artifactSummary',
      'checks',
      'diagnostics',
      'frames',
      'images',
      'summary',
    ]);

    const forbidden = new Set([
      'anchor',
      'anchors',
      'bbox',
      'bounds',
      'x',
      'y',
      'width',
      'height',
      'diff',
      'pixel',
      'pixels',
      'coordinate',
      'coordinates',
    ]);
    const visit = (value: unknown): void => {
      if (Array.isArray(value)) {
        for (const item of value) visit(item);
        return;
      }
      if (typeof value !== 'object' || value === null) return;
      for (const [key, child] of Object.entries(value)) {
        expect(forbidden.has(key.toLowerCase())).toBe(false);
        visit(child);
      }
    };
    visit(document);

    const images = document.images as Record<string, string>;
    expect(images.contactSheet?.endsWith('contact-sheet.png')).toBe(true);
    expect(images.motionStrip?.endsWith('motion-strip.png')).toBe(true);
    const pngSignature = (await readFile(join(outDir, 'contact-sheet.png'))).subarray(0, 8).toString('hex');
    expect(pngSignature).toBe('89504e470d0a1a0a');
    await stat(join(outDir, 'motion-strip.png'));
  });

  it('is deterministic: the same intent yields the same checks and summary', async () => {
    const demo = await loadDemo();
    const first = await review({ intent: demo.intent, context: demo.context });
    const second = await review({ intent: demo.intent, context: demo.context });

    expect(second.summary).toBe(first.summary);
    expect(second.checks).toEqual(first.checks);
    expect(second.frames).toEqual(first.frames);
    expect(second.artifactSummary).toEqual(first.artifactSummary);
  });
});

import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { spawnSync } from 'node:child_process';

import { afterEach, describe, expect, it } from 'vitest';

const HERE = fileURLToPath(new URL('.', import.meta.url));
const ROOT = resolve(HERE, '..');
const CLI = join(ROOT, 'src', 'cli.ts');
const DEMO = join(ROOT, 'examples', 'demo-intent.json');
const tempDirs: string[] = [];

afterEach(async () => {
  await Promise.all(tempDirs.splice(0).map((dir) => rm(dir, { recursive: true, force: true })));
});

async function tempDir(): Promise<string> {
  const dir = await mkdtemp(join(tmpdir(), 'authoring-review-cli-'));
  tempDirs.push(dir);
  return dir;
}

function runCli(args: readonly string[]) {
  return spawnSync(process.execPath, ['--import', 'tsx', CLI, ...args], {
    cwd: ROOT,
    encoding: 'utf8',
    timeout: 60_000,
  });
}

describe('review CLI exit status', () => {
  it('exits 0 for a PASS review', async () => {
    const outDir = await tempDir();
    const run = runCli(['--intent', DEMO, '--out', outDir, '--measurement', 'fake']);
    expect(run.status).toBe(0);
    expect(run.stdout).toContain('summary: PASS');
  }, 60_000);

  it('exits 1 when the review summary is FAIL', async () => {
    const dir = await tempDir();
    const intentPath = join(dir, 'broken.json');
    await writeFile(intentPath, JSON.stringify({ nodeId: 'broken' }), 'utf8');
    const run = runCli(['--intent', intentPath, '--out', join(dir, 'out'), '--measurement', 'fake']);
    expect(run.status).toBe(1);
    expect(run.stdout).toContain('summary: FAIL');
  }, 60_000);

  it('accepts a pack intent with --packs open', async () => {
    const dir = await tempDir();
    const intentPath = join(dir, 'pack-intent.json');
    await writeFile(intentPath, JSON.stringify({
      intent: {
        specVersion: '5',
        nodeId: 'cli-pack-probe',
        style: 'editorial-mustard',
        layout: { mode: 'free' },
        children: [{
          id: 'flow',
          type: 'node-instance',
          definition: 'flow-diagram',
          inputs: { steps: ['甲', '乙', '丙'] },
          frame: { x: 80, y: 80, width: 800, height: 380 },
        }],
        timeline: { end: 90 },
      },
      context: {
        viewport: { width: 960, height: 540 },
        frameRate: { numerator: 30, denominator: 1 },
        styleRef: { name: 'editorial-mustard', version: '1' },
        seed: 42,
      },
    }), 'utf8');
    const run = runCli(['--intent', intentPath, '--out', join(dir, 'out'), '--measurement', 'fake', '--packs', 'open']);
    expect(run.status).toBe(0);
    expect(run.stdout).toContain('summary: PASS');
  }, 60_000);
});

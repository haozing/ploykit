#!/usr/bin/env node
/**
 * Host isolation proof: copy only the core compiler and the pack SDK into a
 * clean temporary directory (no video-composer, Hypit, HyperFrames or
 * integrations), install, build and test. If the core really is host-agnostic,
 * this must pass.
 *
 *   node scripts/verify-host-isolation.mjs
 *   node scripts/verify-host-isolation.mjs --offline
 *
 * Exits non-zero on the first failure.
 */

import { spawnSync } from 'node:child_process';
import { cp, mkdtemp, rm } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const IS_WINDOWS = process.platform === 'win32';
const NPM = IS_WINDOWS ? 'npm.cmd' : 'npm';
const OFFLINE = process.argv.includes('--offline');

/** Directories that must never be copied into the isolated workspace. */
const EXCLUDED = new Set([
  'node_modules', '.git', 'dist', 'out', 'artifacts',
  // hosts are never copied: the proof is that the core builds and tests
  // without any of them. (NOT 'examples': node-compiler carries its own
  // examples/ that its tests load — the filter matches path parts anywhere
  // in the copied tree, so broad names here bite inside packages.)
  'video-composer', 'hyperframes-adapter',
]);

function run(command, args, cwd) {
  const result = spawnSync(command, args, {
    cwd,
    stdio: 'inherit',
    shell: IS_WINDOWS,
    env: process.env,
  });
  if (result.status !== 0) {
    throw new Error(`${command} ${args.join(' ')} failed in ${cwd} (exit ${result.status ?? 'null'})`);
  }
}

async function copyPackage(name, targetRoot) {
  const source = join(ROOT, name);
  if (!existsSync(source)) throw new Error(`missing package: ${source}`);
  await cp(source, join(targetRoot, name), {
    recursive: true,
    filter: (path) => {
      const relative = path.slice(source.length + 1).replaceAll('\\', '/');
      if (relative.length === 0) return true;
      return !relative.split('/').some((part) => EXCLUDED.has(part));
    },
  });
}

async function main() {
  const workspace = await mkdtemp(join(tmpdir(), 'node-compiler-isolation-'));
  console.log(`[isolation] workspace: ${workspace}`);
  try {
    await copyPackage('node-compiler', workspace);
    await copyPackage('node-pack-sdk', workspace);

    const core = join(workspace, 'node-compiler');
    const sdk = join(workspace, 'node-pack-sdk');
    const installArgs = ['install', '--no-audit', '--no-fund'];
    if (OFFLINE) installArgs.push('--offline');

    console.log('[isolation] core: install');
    run(NPM, installArgs, core);
    console.log('[isolation] core: build');
    run(NPM, ['run', 'build'], core);
    console.log('[isolation] core: test');
    run(NPM, ['test'], core);

    console.log('[isolation] sdk: install');
    run(NPM, installArgs, sdk);
    console.log('[isolation] sdk: build');
    run(NPM, ['run', 'build'], sdk);
    console.log('[isolation] sdk: test');
    run(NPM, ['test'], sdk);

    console.log('[isolation] PASS: core and pack SDK build and test without any host package.');
  } finally {
    await rm(workspace, { recursive: true, force: true });
  }
}

await main();

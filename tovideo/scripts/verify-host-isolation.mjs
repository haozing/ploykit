#!/usr/bin/env node
/**
 * Host isolation proof: copy the core compiler, the pack SDK and the
 * DECLARED author-time tooling dependencies into a clean temporary
 * directory (no video-composer, Hypit, HyperFrames or integrations),
 * install, build and test. If the core really is host-agnostic, this must
 * pass.
 *
 *   node scripts/verify-host-isolation.mjs
 *   node scripts/verify-host-isolation.mjs --offline
 *
 * The proof splits the compiler package into two layers:
 *
 *   - src/ + the core tests: the host-agnostic compiler. Its only bare
 *     imports are node: builtins and semantic-node-compiler itself
 *     (tests/host-boundary.test.ts enforces this at every test run).
 *   - scripts/lib/component-source.ts + its tests: the author-time compile
 *     lane, DECLARED in devDependencies (explainer-pack, node-pack-sdk,
 *     measurement-resvg, assets-local-svg, free-scene). This layer is
 *     host-wired tooling by design — it composes packs and providers into
 *     compiled variants — so its dependencies travel with the copy and the
 *     tests still pass in isolation.
 *
 * Exits non-zero on the first failure.
 */

import { spawnSync } from 'node:child_process';
import { cp, mkdtemp, rm, writeFile } from 'node:fs/promises';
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
  'node_modules', '.git', 'artifacts', 'out',
  // hosts are never copied: the proof is that the core builds and tests
  // without any of them. (NOT 'examples': node-compiler carries its own
  // examples/ that its tests load — the filter matches path parts anywhere
  // in the copied tree, so broad names here bite inside packages.)
  'video-composer', 'hyperframes-adapter',
]);

/**
 * Declared devDependencies of the author-time tooling layer
 * (node-compiler/package.json), plus free-scene-sanitize — free-scene's
 * own file: dependency. They are copied WITH their built dist/ (the
 * install step below does not build them): they are dependencies under
 * test, not subjects of the proof.
 */
const TOOL_DEPS = [
  'node-pack-sdk',
  'explainer-pack',
  'measurement-resvg',
  'assets-local-svg',
  'free-scene',
  'free-scene-sanitize',
];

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

async function copyPackage(name, targetRoot, { keepDist = false } = {}) {
  const source = join(ROOT, name);
  if (!existsSync(source)) throw new Error(`missing package: ${source}`);
  const excluded = keepDist ? new Set([...EXCLUDED].filter((part) => part !== 'dist')) : EXCLUDED;
  await cp(source, join(targetRoot, name), {
    recursive: true,
    filter: (path) => {
      const relative = path.slice(source.length + 1).replaceAll('\\', '/');
      if (relative.length === 0) return true;
      return !relative.split('/').some((part) => excluded.has(part));
    },
  });
}

async function main() {
  const workspace = await mkdtemp(join(tmpdir(), 'node-compiler-isolation-'));
  console.log(`[isolation] workspace: ${workspace}`);
  try {
    await copyPackage('node-compiler', workspace);
    await copyPackage('node-pack-sdk', workspace);
    for (const dep of TOOL_DEPS.slice(1)) {
      await copyPackage(dep, workspace, { keepDist: true });
    }

    // A minimal workspace root so one `npm install` links every copied
    // package (and hoists tsx/typescript) exactly like the real repository
    // layout the author-time lane expects.
    await writeFile(join(workspace, 'package.json'), JSON.stringify({
      name: 'node-compiler-isolation',
      private: true,
      workspaces: ['node-compiler', ...TOOL_DEPS],
    }, null, 2) + '\n');

    const core = join(workspace, 'node-compiler');
    const sdk = join(workspace, 'node-pack-sdk');
    const installArgs = ['install', '--no-audit', '--no-fund'];
    if (OFFLINE) installArgs.push('--offline');

    console.log('[isolation] workspace: install');
    run(NPM, installArgs, workspace);
    console.log('[isolation] core: build');
    run(NPM, ['run', 'build'], core);
    console.log('[isolation] core: test');
    run(NPM, ['test'], core);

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

// Repository gate: every package built, type-checked and tested, in one run.
//
//   node node-compiler/node_modules/tsx/dist/cli.mjs scripts/repo-gate.mts
//
// A package is a directory with a package.json that has a `test` script and
// is not a workspace of another kind (docs, reports, spikes, the vendored
// hosts). The three steps run in order and a package stops at its first
// failure: a package that does not build is not type-checked, one that does
// not type-check is not tested.
//
// Exit status is non-zero when any step of any package failed. The summary
// lists counts, so "21 packages green" is a measured statement.

import { existsSync, readFileSync, readdirSync } from 'node:fs';
import { spawnSync } from 'node:child_process';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');
/**
 * Not packages of this repository: documentation, this gate's own scripts,
 * generated output, and the facade directory (its one package is gated through
 * the workspace `test` anyway).
 */
const NOT_PACKAGES: ReadonlySet<string> = new Set([
  'artifacts', 'docs', 'examples', 'node_modules', 'packages', 'scripts',
]);

interface Step {
  name: string;
  script: string | undefined;
}

const STEPS: readonly Step[] = [
  { name: 'build', script: 'build' },
  { name: 'typecheck', script: 'typecheck' },
  { name: 'test', script: 'test' },
];

interface PackageResult {
  name: string;
  steps: { name: string; script: string | undefined; status: 'pass' | 'fail' | 'skip' | 'nostep'; tests?: number; note?: string }[];
}

function npm(packageDir: string, script: string): { status: number; output: string } {
  // `npm run` through a shell: Windows has no .bin shim that execFileSync can
  // spawn reliably, so the script runs under npm itself.
  const result = spawnSync(process.platform === 'win32' ? 'npm.cmd' : 'npm', ['run', script, '--silent'], {
    cwd: packageDir, encoding: 'utf8', shell: true, maxBuffer: 64 * 1024 * 1024,
  });
  return { status: result.status ?? 1, output: `${result.stdout ?? ''}${result.stderr ?? ''}` };
}

/** The vitest summary line, when there is one. */
function testCount(output: string): number | undefined {
  const match = output.replace(/\u001b\[[0-9;]*m/gu, '').match(/Tests\s+(?:(\d+) skipped\s*\|\s*)?(\d+) passed/u);
  return match === null ? undefined : Number(match[2]);
}

const packages = readdirSync(ROOT, { withFileTypes: true })
  .filter((entry) => entry.isDirectory() && !NOT_PACKAGES.has(entry.name))
  .map((entry) => entry.name)
  .filter((name) => {
    const manifest = join(ROOT, name, 'package.json');
    if (!existsSync(manifest)) return false;
    const parsed = JSON.parse(readFileSync(manifest, 'utf8')) as { scripts?: Record<string, string> };
    return parsed.scripts?.test !== undefined;
  })
  .sort();

const only = process.argv[2];
const results: PackageResult[] = [];
for (const name of packages) {
  if (only !== undefined && only !== 'all' && name !== only) continue;
  const dir = join(ROOT, name);
  const manifest = JSON.parse(readFileSync(join(dir, 'package.json'), 'utf8')) as { scripts?: Record<string, string> };
  const entry: PackageResult = { name, steps: [] };
  let failed = false;
  for (const step of STEPS) {
    const script = manifest.scripts?.[step.script ?? ''];
    if (script === undefined) {
      entry.steps.push({ name: step.name, script: undefined, status: 'nostep' });
      continue;
    }
    if (failed) {
      entry.steps.push({ name: step.name, script, status: 'skip' });
      continue;
    }
    const run = npm(dir, step.script ?? '');
    const pass = run.status === 0;
    if (!pass) failed = true;
    entry.steps.push({
      name: step.name, script, status: pass ? 'pass' : 'fail',
      ...(step.name === 'test' ? { tests: testCount(run.output) } : {}),
      ...(pass ? {} : { note: run.output.trim().split('\n').slice(-12).join('\n') }),
    });
  }
  results.push(entry);
}

let failedPackages = 0;
let totalTests = 0;
let sawTests = 0;
for (const entry of results) {
  const failed = entry.steps.some((step) => step.status === 'fail');
  if (failed) failedPackages += 1;
  const tests = entry.steps.find((step) => step.name === 'test')?.tests;
  if (tests !== undefined) {
    totalTests += tests;
    sawTests += 1;
  }
  const marks = entry.steps.map((step) => `${step.name}=${step.status}`).join('  ');
  console.log(`${failed ? 'FAIL' : 'ok  '}  ${entry.name.padEnd(26)} ${marks}${tests !== undefined ? `  tests=${tests}` : ''}`);
  for (const step of entry.steps) {
    if (step.note !== undefined) console.log(`        --- ${step.name} (npm run ${step.script}) ---\n${step.note.split('\n').map((line) => `        ${line}`).join('\n')}`);
  }
}

const failedSteps = results.flatMap((entry) => entry.steps.filter((step) => step.status === 'fail')).length;
console.log('');
console.log(`${results.length} packages, ${results.length - failedPackages} green, ${failedPackages} failed; ${failedSteps} failed step(s); ${totalTests} tests passed across ${sawTests} packages with a test count`);
process.exitCode = failedPackages === 0 ? 0 : 1;

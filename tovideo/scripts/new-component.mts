#!/usr/bin/env -S npx tsx
/**
 * Scaffold a new node component (definition + test skeleton) inside a pack.
 *
 * Usage:
 *   npx tsx scripts/new-component.mts --pack explainer-pack --slug my-widget [--version 1]
 *   npx tsx scripts/new-component.mts --self-check --pack explainer-pack
 *
 * The script never overwrites an existing file: if either the definition or
 * the test already exists it writes nothing and exits non-zero. Registration in
 * the pack registry/manifest stays manual on purpose, because definition order
 * and manifest summaries are pack policy, not scaffolding policy.
 */
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';

const SLUG_PATTERN = /^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$/u;
const VERSION_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._-]*$/u;

interface ScaffoldOptions {
  packDir: string;
  slug: string;
  version: string;
}

interface ScaffoldResult {
  definitionPath: string;
  testPath: string;
  definitionName: string;
  factoryName: string;
}

class ScaffoldError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'ScaffoldError';
  }
}

function fail(message: string): never {
  throw new ScaffoldError(message);
}

function usage(): string {
  return [
    'Usage:',
    '  tsx scripts/new-component.mts --pack <pack-dir> --slug <kebab-slug> [--version <v>]',
    '  tsx scripts/new-component.mts --self-check --pack <pack-dir>',
    '',
    'Options:',
    '  --pack <dir>     Existing pack directory (must contain src/index.ts).',
    '  --slug <slug>    Kebab-case definition name, e.g. metric-strip.',
    '  --version <v>    Definition version, default 1.',
    '  --self-check     Generate into a temp directory under --pack, typecheck it, then delete it.',
    '  --help           Show this help.',
  ].join('\n');
}

function parseArgs(argv: readonly string[]): { selfCheck: boolean; pack?: string; slug?: string; version?: string; help: boolean } {
  const parsed: { selfCheck: boolean; pack?: string; slug?: string; version?: string; help: boolean } = {
    selfCheck: false,
    help: false,
  };
  for (let index = 0; index < argv.length; index += 1) {
    const arg = argv[index];
    const next = (): string => {
      const value = argv[index + 1];
      if (value === undefined || value.startsWith('--')) fail(`missing value for ${String(arg)}`);
      index += 1;
      return value;
    };
    switch (arg) {
      case '--pack':
        parsed.pack = next();
        break;
      case '--slug':
        parsed.slug = next();
        break;
      case '--version':
        parsed.version = next();
        break;
      case '--self-check':
        parsed.selfCheck = true;
        break;
      case '--help':
      case '-h':
        parsed.help = true;
        break;
      default:
        fail(`unknown argument "${String(arg)}"\n${usage()}`);
    }
  }
  return parsed;
}

export function assertSlug(slug: string): void {
  if (!SLUG_PATTERN.test(slug)) {
    fail(`invalid slug "${slug}"; use lowercase kebab-case (e.g. metric-strip).`);
  }
}

export function assertVersion(version: string): void {
  if (!VERSION_PATTERN.test(version) || version.includes('@')) {
    fail(`invalid version "${version}"; use letters, digits, ".", "_" or "-", without "@".`);
  }
}

export function factoryName(slug: string): string {
  const parts = slug.split('-');
  return `${parts[0] ?? ''}${parts.slice(1).map((part) => `${part.charAt(0).toUpperCase()}${part.slice(1)}`).join('')}Definition`;
}

function definitionSource(definitionName: string, version: string, factory: string): string {
  return `import type { NodeIntent } from 'semantic-node-compiler';
import type { NodeDefinition } from 'semantic-node-compiler/algorithms';

const BOUNDARY = {
  anchors: ['left', 'right', 'top', 'bottom', 'center'],
  events: ['enter', 'complete'],
};

function n(intent: unknown): NodeIntent {
  return intent as NodeIntent;
}

/**
 * TODO: describe the visual and semantic contract of ${definitionName}.
 * Keep the template a pure function of inputs + viewport; never read assets,
 * files or clocks here.
 */
export function ${factory}(): NodeDefinition {
  return {
    name: '${definitionName}',
    version: '${version}',
    description: 'TODO: one sentence describing ${definitionName}.',
    accepts: { elements: ['text'], relations: [], motions: ['fade-in'], instances: false },
    inputs: {
      properties: {
        title: { type: 'string', required: true },
        detail: { type: 'string' },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const pad = Math.round(Math.min(width, height) * 0.08);
      return n({
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          {
            id: 'title',
            type: 'text',
            text: String(inputs.title),
            textStyle: 'title',
            role: 'title',
            frame: {
              x: pad,
              y: Math.round(height * 0.32),
              width: Math.max(1, width - pad * 2),
              height: Math.round(height * 0.2),
            },
            align: 'left',
          },
          ...(typeof inputs.detail === 'string'
            ? [{
              id: 'detail',
              type: 'text' as const,
              text: inputs.detail,
              textStyle: 'body' as const,
              role: 'data' as const,
              frame: {
                x: pad,
                y: Math.round(height * 0.56),
                width: Math.max(1, width - pad * 2),
                height: Math.round(height * 0.18),
              },
              align: 'left' as const,
            }]
            : []),
        ],
        motions: [{ id: 'title-in', preset: 'fade-in', target: 'title' }],
        timeline: { windows: [{ id: 'complete', from: 0, until: 60 }], end: 60 },
      });
    },
  };
}
`;
}

function testSource(definitionName: string, factory: string, moduleName: string): string {
  return `import { describe, expect, it } from 'vitest';

import { createNodeCompiler, type NodeIntent } from 'semantic-node-compiler';
import { createDefaultDefinitionRegistry } from 'semantic-node-compiler/algorithms';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';

import { ${factory} } from '../src/${moduleName}.js';

const CONTEXT = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'studio-default@4',
  seed: 42,
} as const;

function compiler() {
  const definitions = createDefaultDefinitionRegistry();
  definitions.register(${factory}());
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
      definitions,
    },
  });
}

function component(inputs: Record<string, unknown>): NodeIntent {
  return {
    specVersion: '5',
    nodeId: '${definitionName}',
    definition: '${definitionName}',
    inputs,
  } as unknown as NodeIntent;
}

describe('${definitionName}', () => {
  it('compiles the required inputs', async () => {
    const result = await compiler().compile(component({ title: 'Hello component', detail: 'One supporting line.' }), CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.scene.elements.map((element) => element.id)).toEqual(
      expect.arrayContaining(['title', 'detail']),
    );
    expect(result.diagnostics).toEqual([]);
  });

  it('rejects a missing required input', async () => {
    const result = await compiler().compile(component({}), CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((error) => error.code)).toContain('DEFINITION_MISSING_INPUT');
  });
});
`;
}

function assertDefinitionNameAvailable(packDir: string, slug: string): void {
  const srcDir = join(packDir, 'src');
  const escaped = slug.replace(/[.*+?^${}()|[\]\\]/gu, '\\$&');
  const pattern = new RegExp(`name:\\s*['"]${escaped}['"]`, 'u');
  for (const entry of readdirSync(srcDir)) {
    if (!entry.endsWith('.ts')) continue;
    if (pattern.test(readFileSync(join(srcDir, entry), 'utf8'))) {
      fail(`definition "${slug}" already exists in src/${entry}; edit that definition or choose another slug.`);
    }
  }
}

export function scaffold(options: ScaffoldOptions): ScaffoldResult {
  const packDir = resolve(options.packDir);
  if (!existsSync(packDir)) fail(`pack directory does not exist: ${packDir}`);
  if (!existsSync(join(packDir, 'src', 'index.ts'))) {
    fail(`pack directory has no src/index.ts: ${packDir} (is this a pack?)`);
  }
  assertSlug(options.slug);
  assertVersion(options.version);
  assertDefinitionNameAvailable(packDir, options.slug);

  const definitionName = options.slug;
  const factory = factoryName(options.slug);
  const definitionPath = join(packDir, 'src', `${options.slug}.ts`);
  const testPath = join(packDir, 'tests', `${options.slug}.test.ts`);

  const existing = [definitionPath, testPath].filter((path) => existsSync(path));
  if (existing.length > 0) {
    fail(`refusing to overwrite existing file(s):\n${existing.map((path) => `  ${path}`).join('\n')}`);
  }

  mkdirSync(join(packDir, 'tests'), { recursive: true });
  // `wx` makes the no-overwrite guarantee atomic against a concurrent process.
  writeFileSync(definitionPath, definitionSource(definitionName, options.version, factory), { encoding: 'utf8', flag: 'wx' });
  try {
    writeFileSync(testPath, testSource(definitionName, factory, options.slug), { encoding: 'utf8', flag: 'wx' });
  } catch (error) {
    // Do not leave a half-generated component behind.
    rmSync(definitionPath, { force: true });
    throw error;
  }

  return { definitionPath, testPath, definitionName, factoryName: factory };
}

function registrationSteps(packDir: string, result: ScaffoldResult): string {
  const packName = packDir.replace(/\\/gu, '/');
  return [
    `Created ${result.definitionName}:`,
    `  ${result.definitionPath}`,
    `  ${result.testPath}`,
    '',
    'Manual registration (intentional, pack policy):',
    `  1. ${packName}/src/index.ts`,
    `       export * from './${result.definitionName}.js';`,
    `  2. ${packName}/src/registry.ts (or the pack's definitions factory)`,
    `       import { ${result.factoryName} } from './${result.definitionName}.js';`,
    `       add \`${result.factoryName}(),\` to the definitions array.`,
    `  3. ${packName}/src/pack.ts manifest`,
    '       If `provides` is hard-coded, add',
    `       { family: 'definition', name: '${result.definitionName}', summary: '<description>' }.`,
    '       In explainer-pack `provides` derives from createExplainerDefinitions(), so step 2 is enough.',
    `  4. ${packName}/tests/pack.test.ts`,
    `       Add '${result.definitionName}' to the expected definition-name list, if the pack keeps one.`,
    `  5. npx vitest run tests/${result.definitionName}.test.ts && npm run typecheck`,
    '  6. Build the pack; refresh gallery/docs/capx after the typecheck passes.',
  ].join('\n');
}

function selfCheck(packDir: string): void {
  const resolvedPack = resolve(packDir);
  if (!existsSync(resolvedPack)) fail(`pack directory does not exist: ${resolvedPack}`);
  const tempRoot = mkdtempSync(join(resolvedPack, '.new-component-selfcheck-'));
  try {
    mkdirSync(join(tempRoot, 'src'), { recursive: true });
    mkdirSync(join(tempRoot, 'tests'), { recursive: true });
    writeFileSync(join(tempRoot, 'src', 'index.ts'), '// self-check pack stub\nexport {};\n', 'utf8');
    writeFileSync(join(tempRoot, 'tests', 'helpers.ts'), 'export const BASE_CONTEXT = {};\n', 'utf8');

    // A different file may already own this definition name.
    const legacyPath = join(tempRoot, 'src', 'legacy.ts');
    writeFileSync(legacyPath, "export const legacy = { name: 'example-widget' };\n", 'utf8');
    let collisionRefused = false;
    try {
      scaffold({ packDir: tempRoot, slug: 'example-widget', version: '1' });
    } catch (error) {
      if (!(error instanceof ScaffoldError)) throw error;
      collisionRefused = true;
    }
    rmSync(legacyPath, { force: true });
    if (!collisionRefused) fail('self-check: scaffold ignored an existing definition name');

    const first = scaffold({ packDir: tempRoot, slug: 'example-widget', version: '1' });
    const definitionText = readFileSync(first.definitionPath, 'utf8');
    const testText = readFileSync(first.testPath, 'utf8');
    if (!definitionText.includes("name: 'example-widget'")) fail('self-check: definition name missing');
    if (!definitionText.includes('export function exampleWidgetDefinition')) fail('self-check: factory export missing');
    if (!testText.includes("definition: 'example-widget'")) fail('self-check: test definition name missing');

    let refused = false;
    try {
      scaffold({ packDir: tempRoot, slug: 'example-widget', version: '2' });
    } catch (error) {
      if (!(error instanceof ScaffoldError)) throw error;
      refused = true;
    }
    if (!refused) fail('self-check: scaffold overwrote an existing component');
    if (readFileSync(first.definitionPath, 'utf8') !== definitionText) {
      fail('self-check: definition changed after refused overwrite');
    }

    const tsc = join(resolvedPack, 'node_modules', 'typescript', 'bin', 'tsc');
    if (existsSync(tsc)) {
      const check = spawnSync(process.execPath, [
        tsc,
        '--noEmit',
        '--target', 'ES2022',
        '--module', 'NodeNext',
        '--moduleResolution', 'NodeNext',
        '--strict',
        '--skipLibCheck',
        first.definitionPath,
        first.testPath,
      ], { cwd: resolvedPack, encoding: 'utf8' });
      if (check.status !== 0) {
        process.stderr.write(check.stdout ?? '');
        process.stderr.write(check.stderr ?? '');
        fail('self-check: generated files do not typecheck');
      }
      process.stdout.write('self-check: generated files typecheck\n');
    } else {
      process.stdout.write('self-check: typescript not installed in the pack; skipped typecheck\n');
    }
    process.stdout.write('self-check: PASS (created, refused overwrite, cleaned up)\n');
  } finally {
    rmSync(tempRoot, { recursive: true, force: true });
  }
}

function main(): void {
  const args = parseArgs(process.argv.slice(2));
  if (args.help) {
    process.stdout.write(`${usage()}\n`);
    return;
  }
  if (args.pack === undefined) {
    fail(`missing --pack\n${usage()}`);
  }
  if (args.selfCheck) {
    if (args.slug !== undefined || args.version !== undefined) {
      fail('--self-check does not accept --slug/--version');
    }
    selfCheck(args.pack);
    return;
  }
  if (args.slug === undefined) {
    fail(`missing --slug\n${usage()}`);
  }
  const result = scaffold({
    packDir: args.pack,
    slug: args.slug,
    version: args.version ?? '1',
  });
  process.stdout.write(`${registrationSteps(resolve(args.pack), result)}\n`);
}

try {
  main();
} catch (error) {
  if (error instanceof ScaffoldError) {
    process.stderr.write(`new-component: ${error.message}\n`);
    process.exitCode = 1;
  } else {
    throw error;
  }
}

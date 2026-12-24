/**
 * Build the pack manifest the MCP server uses for optional pack discovery.
 *
 *   npx tsx scripts/build-pack-manifest.mts [--out <file>] [--check]
 *
 * Writes artifacts/pack-manifest.json: every pack's package name, its dist entry
 * (relative to the repository root), the name of the exported pack object, the
 * extra definitions factory the catalog/gallery scripts call for that pack, and
 * the definitions the pack actually registers.
 *
 * The manifest is derived by loading each pack, not by hand: the pack names,
 * versions, export names and definition lists below are read from the real
 * objects, so a renamed export or a changed definition list fails here first
 * instead of silently shrinking the Agent's vocabulary.
 *
 * `--check` re-derives the manifest and exits non-zero when the file on disk
 * differs, without writing.
 *
 * The order of PACKS is the registration order the gallery uses. Registration
 * order is explicit and owned by the composition root, so it lives in exactly
 * one place.
 */

import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join, relative, resolve, sep } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

import type { NodeExtensionPack } from 'node-pack-sdk';
import type { NodeDefinition } from 'semantic-node-compiler/algorithms';

const HERE = dirname(fileURLToPath(import.meta.url));
const ROOT = resolve(HERE, '..');
const DEFAULT_OUT = join(ROOT, 'artifacts', 'pack-manifest.json');

interface PackSpec {
  /** Directory name under the repository root. */
  readonly dir: string;
  /**
   * Either a bare pack object exported under `exportName`, or a factory
   * (`createMusicVisualPilot`) that builds one pack per set of options.
   */
  readonly pack:
    | { readonly kind: 'export'; readonly exportName: string }
    | { readonly kind: 'factory'; readonly name: string; readonly options: Record<string, unknown> };
  /**
   * How the catalog and gallery scripts obtain this pack's definitions.
   * `register` = the pack's own register() (the pack is the single source);
   * `factory:<name>` = the scripts also call a named factory for the catalog.
   * Recorded for consumers that list definitions; never used to register twice.
   */
  readonly definitions: { readonly source: 'register'; readonly factory?: string } | { readonly source: 'factory'; readonly factory: string };
}

/**
 * Registration order of the open pack vocabulary. (This repository ships the
 * vocabulary packs only; vertical content packs are not part of it.)
 */
const PACKS: readonly PackSpec[] = [
  {
    dir: 'explainer-pack',
    pack: { kind: 'export', exportName: 'explainerPack' },
    definitions: { source: 'register', factory: 'createExplainerDefinitions' },
  },
  {
    dir: 'editorial-diagram-pack',
    pack: { kind: 'export', exportName: 'editorialDiagramPack' },
    definitions: { source: 'register', factory: 'editorialDefinitions' },
  },
];

/** Path segments from the repository root to a pack's dist entry. */
function distEntry(dir: string): string {
  return `${dir}/dist/index.js`;
}

/** Loads one pack's module from its dist entry, as a file URL. */
async function loadPackModule(dir: string): Promise<Record<string, unknown>> {
  const entry = resolve(ROOT, distEntry(dir));
  return (await import(pathToFileURL(entry).href)) as Record<string, unknown>;
}

function fail(message: string): never {
  console.error(`build-pack-manifest: ${message}`);
  process.exit(1);
}

function isPackObject(value: unknown): value is NodeExtensionPack {
  return (
    typeof value === 'object'
    && value !== null
    && typeof (value as { register?: unknown }).register === 'function'
    && typeof (value as { manifest?: unknown }).manifest === 'object'
  );
}

interface BuiltPack {
  readonly package: string;
  readonly entry: string;
  readonly exportName: string | null;
  readonly manifestName: string;
  readonly manifestVersion: string;
  readonly description: string;
  readonly requiredProtocol: { intent: string; artifact: string };
  readonly definitions: string[];
  readonly definitionsSource: string;
  readonly factory: { name: string; options: Record<string, unknown> } | null;
  readonly contributesAlgorithms: boolean;
}

async function buildPack(spec: PackSpec): Promise<BuiltPack> {
  const pkgPath = resolve(ROOT, spec.dir, 'package.json');
  let pkg: { name?: unknown };
  try {
    pkg = JSON.parse(readFileSync(pkgPath, 'utf8')) as { name?: unknown };
  } catch (error) {
    fail(`cannot read ${relative(ROOT, pkgPath)}: ${error instanceof Error ? error.message : String(error)}`);
  }
  if (typeof pkg.name !== 'string') fail(`${relative(ROOT, pkgPath)} has no "name"`);

  let module: Record<string, unknown>;
  try {
    module = await loadPackModule(spec.dir);
  } catch (error) {
    fail(
      `cannot import ${distEntry(spec.dir)}. Build the pack first `
      + `(npm run build --workspace semantic-node-compiler && npm run build --workspace ${spec.dir}): ${error instanceof Error ? error.message : String(error)}`,
    );
  }

  let pack: NodeExtensionPack;
  let exportName: string | null = null;
  let factory: BuiltPack['factory'] = null;

  if (spec.pack.kind === 'factory') {
    const create = module[spec.pack.name];
    if (typeof create !== 'function') {
      fail(`${distEntry(spec.dir)} does not export ${spec.pack.name}()`);
    }
    const pilot = (create as (options: Record<string, unknown>) => { pack?: unknown })(
      spec.pack.options,
    ) as { pack?: unknown };
    if (!isPackObject(pilot.pack)) fail(`${spec.pack.name}() returned no pack object`);
    pack = pilot.pack;
    factory = { name: spec.pack.name, options: spec.pack.options };
  } else {
    const candidate = module[spec.pack.exportName];
    if (!isPackObject(candidate)) {
      fail(`${distEntry(spec.dir)} does not export a pack object named "${spec.pack.exportName}"`);
    }
    pack = candidate;
    exportName = spec.pack.exportName;
  }

  // The definitions a pack registers are the ones it declares it provides.
  // Reading them from the manifest (rather than by registering) keeps this
  // script from registering anything: registration belongs to composition.
  const declared = pack.manifest.provides
    .filter((declaration) => declaration.family === 'definition')
    .map((declaration) => declaration.name);

  // Cross-check the manifest against what the catalog scripts list, so the
  // manifest cannot drift from the catalog:
  //   - a factory pack (music-visual) exposes its definitions on the pilot;
  //   - an export pack has a separate no-argument definitions factory.
  let listed: string[];
  if (spec.definitions.source === 'factory') {
    const create = module[spec.definitions.factory] as
      | ((options: Record<string, unknown>) => { definitions: NodeDefinition[] })
      | undefined;
    if (typeof create !== 'function') {
      fail(`${distEntry(spec.dir)} does not export ${spec.definitions.factory}()`);
    }
    listed = create(spec.pack.kind === 'factory' ? spec.pack.options : {}).definitions
      .map((definition) => definition.name)
      .sort();
  } else {
    const factoryName = spec.definitions.factory;
    if (factoryName === undefined) {
      listed = [...declared].sort();
    } else {
      const create = module[factoryName] as (() => NodeDefinition[]) | undefined;
      if (typeof create !== 'function') {
        fail(`${distEntry(spec.dir)} does not export ${factoryName}()`);
      }
      listed = create().map((definition) => definition.name).sort();
    }
  }
  const provided = [...declared].sort();
  if (listed.join(',') !== provided.join(',')) {
    fail(
      `${spec.dir}: the definitions factory lists ${listed.length} definitions but the pack manifest `
      + `provides ${provided.length}; the catalog and the pack disagree.`,
    );
  }

  return {
    package: pkg.name,
    entry: distEntry(spec.dir),
    exportName,
    manifestName: pack.manifest.name,
    manifestVersion: pack.manifest.version,
    description: pack.manifest.description,
    requiredProtocol: { ...pack.manifest.requiredProtocol },
    definitions: declared,
    definitionsSource: spec.definitions.source,
    factory,
    contributesAlgorithms: pack.algorithms !== undefined,
  };
}

function relativeOut(file: string): string {
  return relative(ROOT, file).split(sep).join('/');
}

async function main(): Promise<void> {
  const args = process.argv.slice(2);
  const outIndex = args.indexOf('--out');
  const outFile = outIndex >= 0 && typeof args[outIndex + 1] === 'string'
    ? resolve(args[outIndex + 1] as string)
    : DEFAULT_OUT;
  const checkOnly = args.includes('--check');

  const packs: BuiltPack[] = [];
  for (const spec of PACKS) {
    // Loaded sequentially: registration order is the manifest order.
    packs.push(await buildPack(spec));
  }

  const definitionTotal = packs.reduce((sum, pack) => sum + pack.definitions.length, 0);
  const duplicates = packs.flatMap((pack, index) =>
    pack.definitions
      .filter((name) => packs.slice(index + 1).some((later) => later.definitions.includes(name)))
      .map((name) => `${name} (${pack.package})`),
  );
  if (duplicates.length > 0) {
    fail(`the same definition name is provided by more than one pack: ${duplicates.join(', ')}`);
  }

  // Read the built-ins from core instead of listing them here, so the manifest
  // cannot claim a built-in that core no longer registers (or omit a new one).
  const { createDefaultDefinitionRegistry } = await import(
    pathToFileURL(resolve(ROOT, 'node-compiler', 'dist', 'algorithms.js')).href
  );
  const builtInDefinitions: string[] = (createDefaultDefinitionRegistry() as {
    entries(): NodeDefinition[];
  })
    .entries()
    .map((definition) => definition.name)
    .sort();
  const shadowed = builtInDefinitions.filter((name) =>
    packs.some((pack) => pack.definitions.includes(name)),
  );
  if (shadowed.length > 0) {
    fail(`a pack re-provides a core built-in definition: ${shadowed.join(', ')} (composition would reject it)`);
  }

  const manifest = {
    manifestVersion: '1',
    /** How the consumer should combine these packs. */
    composition: {
      /** The composed Algorithm Set version the pack SDK assigns by default. */
      algorithmSetVersion: 'node-packs@1',
      /** Baseline set the composition extends (core default). */
      baseAlgorithmSetVersion: 'studio-default@4',
      /** Packs must be registered in this order; registration order is explicit. */
      order: packs.map((pack) => pack.manifestName),
    },
    /** Built-in definitions every world already has (core default registry). */
    builtInDefinitions,
    packs,
    totals: {
      packs: packs.length,
      /** Pack-provided definitions, excluding the core built-ins. */
      definitions: definitionTotal,
      /** Every definition a world with these packs exposes. */
      allDefinitions: definitionTotal + builtInDefinitions.length,
    },
  };

  const text = `${JSON.stringify(manifest, null, 2)}\n`;

  if (checkOnly) {
    let current = '';
    try {
      current = readFileSync(outFile, 'utf8');
    } catch {
      current = '';
    }
    if (current !== text) {
      console.error(`build-pack-manifest: ${relativeOut(outFile)} is out of date; re-run without --check.`);
      process.exit(1);
    }
    console.log(`pack manifest is up to date: ${relativeOut(outFile)} (${packs.length} packs / ${definitionTotal} definitions)`);
    return;
  }

  mkdirSync(dirname(outFile), { recursive: true });
  writeFileSync(outFile, text, 'utf8');
  console.log(`pack manifest: ${packs.length} packs / ${definitionTotal} definitions -> ${relativeOut(outFile)}`);
  for (const pack of packs) {
    console.log(`  ${pack.manifestName.padEnd(18)} ${String(pack.definitions.length).padStart(3)} definitions  ${pack.entry}`);
  }
}

await main();

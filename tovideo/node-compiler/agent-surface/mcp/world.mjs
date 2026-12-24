/**
 * World assembly for the MCP agent surface.
 *
 * A "world" is one sealed compiler: the registries, the Algorithm Sets and the
 * capability catalogs a compile resolves against. `createNodeCompiler` seals
 * the registries it is given, so a world is immutable once built; anything that
 * changes the vocabulary (loading packs, registering a declarative component)
 * builds a new one from scratch.
 *
 * Why this module imports nothing from a sibling package statically:
 *   `semantic-node-compiler` must stay self-contained. Every cross-package edge
 *   here is a dynamic `import()` of a built `dist/index.js`, located through
 *   the pack manifest. Without `TOVIDEO_PACK_MANIFEST` nothing outside this
 *   package is loaded at all.
 *
 * Why every world goes through `composeNodePacksWithReport`:
 *   it is the only pack assembly protocol. It registers packs in one explicit
 *   order, rejects a semantic name provided twice (`PACK_SEMANTIC_DUPLICATE`),
 *   checks each pack's declarations against what it registered, and defines ONE
 *   composed Algorithm Set. No code path here calls `pack.register()` on its own.
 *
 * `node-pack-sdk` is not a dependency of this package on purpose; it is loaded
 * by file path. It imports core through its own `node_modules` link, which in
 * this repository is the same physical directory as `../../dist`, so the
 * registry classes are shared.
 */

import { isAbsolute, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

import { createNodeCompiler } from '../../dist/index.js';
import {
  createDefaultAlgorithmRegistrySet,
  createDefaultDefinitionRegistry,
  createDefaultShapeRegistry,
} from '../../dist/algorithms.js';

/** Core's baseline set; a world with no packs publishes this. */
export const BASELINE_ALGORITHM_SET_VERSION = 'studio-default@4';

/** Relative location of the pack SDK entry, from the repository root. */
const PACK_SDK_ENTRY = ['node-pack-sdk', 'dist', 'index.js'];

/**
 * A pack load problem. Carries a stable code and the pack it concerns so a
 * tool response can name the culprit.
 */
export class PackLoadError extends Error {
  // Plain JS: this file runs under `node` with no TypeScript transform.
  name = 'PackLoadError';
  code;
  pack;

  constructor(code, message, pack = null) {
    super(message);
    this.code = code;
    this.pack = pack;
  }
}

function isRecord(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function isPackObject(value) {
  return isRecord(value) && typeof value.register === 'function' && isRecord(value.manifest);
}

function messageOf(error) {
  return error instanceof Error ? error.message : String(error);
}

/**
 * Resolves the manifest location from the `TOVIDEO_PACK_MANIFEST` value.
 * Accepts an absolute path to the manifest or to a repository root.
 */
export function resolveManifestPath(configured) {
  if (typeof configured !== 'string' || configured.trim().length === 0) return undefined;
  const value = configured.trim();
  const base = isAbsolute(value) ? value : resolve(process.cwd(), value);
  return /\.json$/u.test(base) ? base : resolve(base, 'artifacts', 'pack-manifest.json');
}

function validateManifest(manifest, manifestPath) {
  if (!isRecord(manifest) || manifest.manifestVersion !== '1') {
    throw new PackLoadError(
      'PACK_MANIFEST_INVALID',
      `${manifestPath} is not a pack manifest (expected manifestVersion "1").`,
    );
  }
  if (!isRecord(manifest.composition) || typeof manifest.composition.algorithmSetVersion !== 'string') {
    throw new PackLoadError('PACK_MANIFEST_INVALID', `${manifestPath} has no composition.algorithmSetVersion.`);
  }
  if (!Array.isArray(manifest.packs) || manifest.packs.length === 0) {
    throw new PackLoadError('PACK_MANIFEST_INVALID', `${manifestPath} lists no packs.`);
  }
  for (const pack of manifest.packs) {
    if (!isRecord(pack)
      || typeof pack.entry !== 'string'
      || typeof pack.manifestName !== 'string'
      || typeof pack.manifestVersion !== 'string'
      || !Array.isArray(pack.definitions)) {
      throw new PackLoadError(
        'PACK_MANIFEST_INVALID',
        `${manifestPath} has a pack entry without entry / manifestName / manifestVersion / definitions.`,
      );
    }
  }
  return manifest;
}

/** Reads and validates the manifest; every failure is a `PackLoadError`. */
export async function readPackManifest(manifestPath) {
  const { readFile } = await import('node:fs/promises');
  let text;
  try {
    text = await readFile(manifestPath, 'utf8');
  } catch (error) {
    throw new PackLoadError(
      'PACK_MANIFEST_UNREADABLE',
      `Cannot read pack manifest ${manifestPath}: ${messageOf(error)}. `
      + 'Build it with: npx tsx scripts/build-pack-manifest.mts',
    );
  }
  let manifest;
  try {
    manifest = JSON.parse(text);
  } catch (error) {
    throw new PackLoadError(
      'PACK_MANIFEST_INVALID',
      `${manifestPath} is not valid JSON: ${messageOf(error)}`,
    );
  }
  return validateManifest(manifest, manifestPath);
}

/**
 * Imports one pack from its manifest entry and returns the `NodeExtensionPack`.
 * A factory pack (music-visual) is built with the options the manifest records.
 */
async function importPack(pack, rootDir) {
  const entryPath = resolve(rootDir, pack.entry);
  let module;
  try {
    module = await import(pathToFileURL(entryPath).href);
  } catch (error) {
    throw new PackLoadError(
      'PACK_IMPORT_FAILED',
      `Cannot import ${pack.entry}: ${messageOf(error)}`,
      pack.manifestName,
    );
  }
  if (pack.factory === null || pack.factory === undefined) {
    const name = pack.exportName;
    const candidate = typeof name === 'string' ? module[name] : undefined;
    if (!isPackObject(candidate)) {
      throw new PackLoadError(
        'PACK_IMPORT_FAILED',
        `${pack.entry} does not export a pack object named "${String(name)}".`,
        pack.manifestName,
      );
    }
    return candidate;
  }
  const create = module[pack.factory.name];
  if (typeof create !== 'function') {
    throw new PackLoadError(
      'PACK_IMPORT_FAILED',
      `${pack.entry} does not export ${pack.factory.name}().`,
      pack.manifestName,
    );
  }
  let pilot;
  try {
    pilot = create(pack.factory.options ?? {});
  } catch (error) {
    throw new PackLoadError(
      'PACK_IMPORT_FAILED',
      `${pack.factory.name}() threw: ${messageOf(error)}`,
      pack.manifestName,
    );
  }
  if (!isPackObject(pilot?.pack)) {
    throw new PackLoadError(
      'PACK_IMPORT_FAILED',
      `${pack.factory.name}() returned no pack object.`,
      pack.manifestName,
    );
  }
  return pilot.pack;
}

async function importPackSdk(rootDir) {
  const sdkPath = resolve(rootDir, ...PACK_SDK_ENTRY);
  let sdk;
  try {
    sdk = await import(pathToFileURL(sdkPath).href);
  } catch (error) {
    throw new PackLoadError(
      'PACK_SDK_UNAVAILABLE',
      `Cannot import node-pack-sdk (${sdkPath}): ${messageOf(error)}. `
      + 'Build it with: cd node-pack-sdk && npm run build',
    );
  }
  if (typeof sdk.composeNodePacksWithReport !== 'function') {
    throw new PackLoadError(
      'PACK_SDK_UNAVAILABLE',
      'node-pack-sdk does not export composeNodePacksWithReport.',
    );
  }
  return sdk.composeNodePacksWithReport;
}

/** Three fresh, unsealed registries with core's defaults. */
export function createRegistries() {
  return {
    algorithms: createDefaultAlgorithmRegistrySet(),
    definitions: createDefaultDefinitionRegistry(),
    shapes: createDefaultShapeRegistry(),
  };
}

function composeError(error) {
  const code = isRecord(error) && typeof error.code === 'string' ? error.code : 'PACK_COMPOSE_FAILED';
  return new PackLoadError(code, `Packs could not be composed: ${messageOf(error)}`);
}

/**
 * The imported packs plus the compose function, ready to be composed into any
 * fresh set of registries. Importing happens once per process; composing
 * happens once per world.
 */
export class PackSet {
  #packs;
  #compose;
  #algorithmSetVersion;
  #rows;

  constructor(packs, compose, algorithmSetVersion, rows) {
    this.#packs = packs;
    this.#compose = compose;
    this.#algorithmSetVersion = algorithmSetVersion;
    this.#rows = rows;
  }

  get algorithmSetVersion() {
    return this.#algorithmSetVersion;
  }

  get packNames() {
    return this.#packs.map((pack) => pack.manifest.name);
  }

  /** Manifest rows in manifest order. */
  get rows() {
    return this.#rows;
  }

  /**
   * Composes every pack into `registries` through the pack protocol and
   * returns the composition report. `registries` must be unsealed.
   */
  composeInto(registries) {
    try {
      return this.#compose(this.#packs, {
        ...registries,
        algorithmSetVersion: this.#algorithmSetVersion,
      });
    } catch (error) {
      throw composeError(error);
    }
  }
}

/**
 * Reads the manifest, imports the pack SDK and every pack, and proves the
 * packs compose by composing them once. Later worlds reuse the imported
 * objects and recompose; nothing is imported twice.
 */
export async function loadPackSet(manifestPath, rootDir) {
  const manifest = await readPackManifest(manifestPath);
  const compose = await importPackSdk(rootDir);

  const packs = [];
  for (const pack of manifest.packs) {
    packs.push(await importPack(pack, rootDir));
  }

  const packSet = new PackSet(
    packs,
    compose,
    manifest.composition.algorithmSetVersion,
    manifest.packs,
  );
  // Prove the set is composable now, so a bad manifest fails at load with a
  // precise PackLoadError instead of at the first tool call.
  packSet.composeInto(createRegistries());
  return packSet;
}

/**
 * Builds one sealed compiler for the current vocabulary.
 *
 * @param packSet  The imported packs, or `null` for the built-in-only world.
 * @param session  Declarative components registered in this session, as the
 *                 `NodeDefinition` objects to register after the packs.
 * @param services `{assets, measurements}` providers.
 */
export function buildCompiler(packSet, session, services, defaults) {
  const registries = createRegistries();
  if (packSet !== null) {
    // The one registration path for packs. Every world recomposes from fresh
    // registries, so a session component registered later is added to the same
    // composed Algorithm Set rather than to a registry packs never saw.
    packSet.composeInto(registries);
  }
  for (const definition of session) {
    registries.definitions.register(definition);
  }
  return createNodeCompiler({
    services: { ...services, ...registries },
    ...(defaults !== undefined ? { defaults } : {}),
  });
}

/**
 * An algorithm registry holding every Algorithm Set this server can name: the
 * core sets plus the composed set when packs are loaded. Used only to read a
 * set's selections (`getSet(version)`); it is never sealed and never handed to
 * a compiler, because a compiler exposes no registries.
 */
export function createAlgorithmSets(packSet) {
  const registries = createRegistries();
  if (packSet !== null) packSet.composeInto(registries);
  return registries.algorithms;
}

/** The set versions this server can name, most capable first. */
export function algorithmSetVersions(packSet) {
  return createAlgorithmSets(packSet).setVersions().sort();
}

/** The Algorithm Set a context should name: the composed set, or core's baseline. */
export function defaultAlgorithmSetVersion(packSet) {
  return packSet === null ? BASELINE_ALGORITHM_SET_VERSION : packSet.algorithmSetVersion;
}

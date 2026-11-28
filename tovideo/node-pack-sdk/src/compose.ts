import {
  ARTIFACT_PROTOCOL_VERSION,
  DEFAULT_ALGORITHM_SET_VERSION,
  INTENT_SPEC_VERSION,
  assertJsonSafe,
  stableStringify,
} from 'semantic-node-compiler';
import {
  SEMANTIC_FAMILIES,
  type AlgorithmSelections,
  type SemanticDeclaration,
} from 'semantic-node-compiler/algorithms';

import {
  ALGORITHM_FAMILIES,
  PackError,
  type PackRegistrationContext,
  type NodeExtensionPack,
  type NodePackManifest,
} from './pack.js';

/** Composed Algorithm Set version used when the caller does not override it. */
export const DEFAULT_COMPOSED_ALGORITHM_SET_VERSION = 'node-packs@1';

export interface NodePackCompositionReport {
  readonly manifests: ReadonlyArray<NodePackManifest>;
  readonly packOrder: readonly string[];
  readonly algorithmSetVersion: string;
}

interface NormalizedPack {
  pack: NodeExtensionPack;
  manifest: NodePackManifest;
}

interface SelectionOwner {
  packName: string;
  version: string;
}

const SEMANTIC_FAMILY_SET: ReadonlySet<string> = new Set(SEMANTIC_FAMILIES);
const DUPLICATE_REGISTRATION_CODES: ReadonlySet<string> = new Set([
  'DUPLICATE_DEFINITION',
  'DUPLICATE_ALGORITHM',
  'DUPLICATE_SHAPE_DEFINITION',
]);

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function nonEmptyString(value: unknown): value is string {
  return typeof value === 'string' && value.trim().length > 0;
}

function manifestError(packName: string, detail: string): PackError {
  return new PackError('PACK_MANIFEST_INVALID', `pack "${packName}" has an invalid manifest: ${detail}`);
}

function validateDeclaration(value: unknown, packName: string, index: number): SemanticDeclaration {
  if (!isRecord(value)) throw manifestError(packName, `provides[${index}] must be an object.`);
  const { family, name, summary } = value;
  if (typeof family !== 'string' || !SEMANTIC_FAMILY_SET.has(family)) {
    throw manifestError(packName, `provides[${index}].family "${String(family)}" is not a semantic family.`);
  }
  if (!nonEmptyString(name)) throw manifestError(packName, `provides[${index}].name must be a non-empty string.`);
  if (!nonEmptyString(summary)) throw manifestError(packName, `provides[${index}].summary must be a non-empty string.`);
  return value as unknown as SemanticDeclaration;
}

function protocolMismatch(packName: string, intent: string, artifact: string): PackError {
  return new PackError(
    'PACK_PROTOCOL_MISMATCH',
    `pack "${packName}" requires Intent ${intent} / Artifact ${artifact}, `
    + `but this workspace implements Intent ${INTENT_SPEC_VERSION} / Artifact ${ARTIFACT_PROTOCOL_VERSION}.`,
  );
}

function normalizePack(pack: unknown, index: number): NormalizedPack {
  if (!isRecord(pack) || typeof pack.register !== 'function') {
    throw new PackError('PACK_MANIFEST_INVALID', `packs[${index}] must be an object with a register() function.`);
  }
  const raw = (pack as unknown as NodeExtensionPack).manifest;
  if (!isRecord(raw)) throw new PackError('PACK_MANIFEST_INVALID', `packs[${index}].manifest must be an object.`);

  const name = raw.name;
  if (!nonEmptyString(name)) throw new PackError('PACK_MANIFEST_INVALID', `packs[${index}].manifest.name must be a non-empty string.`);
  if (!nonEmptyString(raw.version)) throw manifestError(name, 'version must be a non-empty string.');
  if (typeof raw.description !== 'string') throw manifestError(name, 'description must be a string.');

  const protocol = raw.requiredProtocol;
  if (!isRecord(protocol) || typeof protocol.intent !== 'string' || typeof protocol.artifact !== 'string') {
    throw manifestError(name, 'requiredProtocol must declare intent and artifact strings.');
  }
  if (protocol.intent !== INTENT_SPEC_VERSION || protocol.artifact !== ARTIFACT_PROTOCOL_VERSION) {
    throw protocolMismatch(name, protocol.intent, protocol.artifact);
  }

  if (!Array.isArray(raw.provides)) throw manifestError(name, 'provides must be an array.');
  raw.provides.forEach((declaration, declarationIndex) => {
    validateDeclaration(declaration, name, declarationIndex);
  });

  // Normalize into an owned, deep-frozen JSON copy: the pack cannot mutate a
  // manifest that composition has already returned to the caller.
  let cloned: NodePackManifest;
  try {
    assertJsonSafe(raw, `packs[${index}].manifest`);
    cloned = JSON.parse(JSON.stringify(raw)) as NodePackManifest;
  } catch (error) {
    throw manifestError(name, error instanceof Error ? error.message : String(error));
  }
  cloned.provides.forEach((declaration, declarationIndex) => {
    validateDeclaration(declaration, name, declarationIndex);
  });
  deepFreeze(cloned);

  return { pack: pack as unknown as NodeExtensionPack, manifest: cloned };
}

function deepFreeze<T>(value: T): T {
  if (value === null || typeof value !== 'object') return value;
  Object.freeze(value);
  for (const key of Object.getOwnPropertyNames(value)) {
    const descriptor = Object.getOwnPropertyDescriptor(value, key);
    if (descriptor !== undefined && 'value' in descriptor) deepFreeze(descriptor.value);
  }
  return value;
}

function assertRegistriesUnsealed(context: PackRegistrationContext): void {
  const algorithmSealed = ALGORITHM_FAMILIES.some((family) => context.algorithms[family].isSealed());
  if (
    context.definitions.isSealed()
    || context.shapes.isSealed()
    || context.algorithms.isSealed()
    || algorithmSealed
  ) {
    throw new PackError(
      'PACK_REGISTRY_SEALED',
      'pack registration requires unsealed definition, shape and algorithm registries.',
    );
  }
}

/** Key used by every manifest declaration, regardless of algorithm version. */
function declarationKey(declaration: SemanticDeclaration): string {
  return `${declaration.family}|${declaration.name}`;
}

function bump(counts: Map<string, number>, key: string): void {
  counts.set(key, (counts.get(key) ?? 0) + 1);
}

/**
 * Snapshot of every pack-visible registration, keyed by `family|name`.
 * Algorithm registrations use the registry family and registered name. Semantic
 * extras declared inside algorithm metadata (for example size scales) are not
 * separate registrations and are therefore not pack declarations.
 */
function snapshotRegistrations(context: PackRegistrationContext): Map<string, number> {
  const counts = new Map<string, number>();
  for (const definition of context.definitions.entries()) bump(counts, `definition|${definition.name}`);
  for (const shape of context.shapes.entries()) bump(counts, `shape|${shape.name}`);
  for (const family of ALGORITHM_FAMILIES) {
    for (const entry of context.algorithms[family].entries()) bump(counts, `${family}|${entry.name}`);
  }
  return counts;
}

function checkDeclarations(
  before: Map<string, number>,
  after: Map<string, number>,
  provides: readonly SemanticDeclaration[],
  packName: string,
): void {
  const declared = new Set<string>();
  for (const declaration of provides) {
    const key = declarationKey(declaration);
    if (declared.has(key)) {
      throw new PackError('PACK_SEMANTIC_DUPLICATE', `pack "${packName}" declares ${key} more than once.`);
    }
    declared.add(key);
  }

  const added: string[] = [];
  const repeated: string[] = [];
  for (const [key, count] of after) {
    const delta = count - (before.get(key) ?? 0);
    if (delta > 0) added.push(key);
    if (delta > 1) repeated.push(key);
  }
  if (repeated.length > 0) {
    throw new PackError(
      'PACK_SEMANTIC_DUPLICATE',
      `pack "${packName}" registered the same semantic name more than once: ${repeated.sort().join(', ')}.`,
    );
  }

  const addedSet = new Set(added);
  const missing = [...declared].filter((key) => !addedSet.has(key));
  const undeclared = added.filter((key) => !declared.has(key));
  if (missing.length > 0) {
    throw new PackError(
      'PACK_DECLARATION_MISSING',
      `pack "${packName}" declares semantics it did not register: ${missing.sort().join(', ')}`
      + (undeclared.length > 0 ? `; undeclared registrations: ${undeclared.sort().join(', ')}` : '.'),
    );
  }
  if (undeclared.length > 0) {
    throw new PackError(
      'PACK_UNDECLARED_REGISTRATION',
      `pack "${packName}" registered semantics it did not declare: ${undeclared.sort().join(', ')}.`,
    );
  }
}

function cloneSelections(selections: AlgorithmSelections): AlgorithmSelections {
  return {
    layout: { ...selections.layout },
    relation: { ...selections.relation },
    temporal: { ...selections.temporal },
    motion: { ...selections.motion },
    style: { ...selections.style },
  };
}

function mergePackSelections(
  pack: NodeExtensionPack,
  merged: AlgorithmSelections,
  owners: Map<string, SelectionOwner>,
): void {
  const increments = pack.algorithms;
  if (increments === undefined) return;
  for (const family of ALGORITHM_FAMILIES) {
    const selections = increments[family];
    if (selections === undefined) continue;
    for (const [name, version] of Object.entries(selections)) {
      if (!nonEmptyString(version)) {
        throw new PackError(
          'PACK_ALGORITHM_SELECTION_INVALID',
          `pack "${pack.manifest.name}" selects ${family}.${name} with an empty version.`,
        );
      }
      const key = `${family}|${name}`;
      const previous = owners.get(key);
      if (previous !== undefined && previous.version !== version) {
        throw new PackError(
          'PACK_ALGORITHM_SELECTION_CONFLICT',
          `packs "${previous.packName}" and "${pack.manifest.name}" select different versions of ${family}.${name} `
          + `(${previous.version} vs ${version}).`,
        );
      }
      owners.set(key, { packName: pack.manifest.name, version });
      merged[family][name] = version;
    }
  }
}

function defineOrReuseComposedSet(
  context: PackRegistrationContext,
  version: string,
  selections: AlgorithmSelections,
): string {
  if (context.algorithms.hasSet(version)) {
    const existing = context.algorithms.getSet(version);
    if (stableStringify(existing.selections) !== stableStringify(selections)) {
      throw new PackError(
        'PACK_ALGORITHM_SET_CONFLICT',
        `Algorithm Set ${version} already exists with different selections.`,
      );
    }
    return version;
  }
  try {
    context.algorithms.defineSet({ version, selections });
  } catch (error) {
    throw new PackError(
      'PACK_ALGORITHM_SET_INVALID',
      `could not define Algorithm Set ${version}: ${error instanceof Error ? error.message : String(error)}`,
    );
  }
  return version;
}

function assertUniqueDeclarations(packs: readonly NormalizedPack[]): void {
  const claimed = new Map<string, string>();
  for (const { manifest } of packs) {
    const local = new Set<string>();
    for (const declaration of manifest.provides) {
      const key = declarationKey(declaration);
      if (local.has(key)) {
        throw new PackError('PACK_SEMANTIC_DUPLICATE', `pack "${manifest.name}" declares ${key} more than once.`);
      }
      const owner = claimed.get(key);
      if (owner !== undefined) {
        throw new PackError(
          'PACK_SEMANTIC_DUPLICATE',
          `semantic ${key} is provided by both "${owner}" and "${manifest.name}".`,
        );
      }
      local.add(key);
      claimed.set(key, manifest.name);
    }
  }
}

/**
 * Register packs in caller order, validate protocol/declaration consistency and
 * define (or reuse) the composed Algorithm Set. No registry is sealed here: the
 * caller seals the world when it creates the compiler.
 */
export function composeNodePacksWithReport(
  packs: readonly NodeExtensionPack[],
  context: PackRegistrationContext,
): Readonly<NodePackCompositionReport> {
  if (!Array.isArray(packs)) throw new PackError('PACK_INVALID_INPUT', 'packs must be an array.');
  if (!isRecord(context)) throw new PackError('PACK_INVALID_INPUT', 'context must be a pack registration context.');

  assertRegistriesUnsealed(context);

  const normalized = packs.map((pack, index) => normalizePack(pack, index));
  const names = new Set<string>();
  for (const { manifest } of normalized) {
    if (names.has(manifest.name)) {
      throw new PackError('PACK_DUPLICATE', `pack "${manifest.name}" appears more than once.`);
    }
    names.add(manifest.name);
  }
  assertUniqueDeclarations(normalized);

  const baseVersion = context.baseAlgorithmSetVersion ?? DEFAULT_ALGORITHM_SET_VERSION;
  if (!context.algorithms.hasSet(baseVersion)) {
    throw new PackError(
      'PACK_BASE_SET_NOT_FOUND',
      `baseline Algorithm Set ${baseVersion} is not defined in the supplied algorithm registry.`,
    );
  }
  const merged = cloneSelections(context.algorithms.getSet(baseVersion).selections);
  const owners = new Map<string, SelectionOwner>();

  const packOrder: string[] = [];
  for (const { pack, manifest } of normalized) {
    assertRegistriesUnsealed(context);
    const before = snapshotRegistrations(context);
    try {
      pack.register(context);
    } catch (error) {
      const code = isRecord(error) && typeof error.code === 'string' ? error.code : undefined;
      if (code !== undefined && DUPLICATE_REGISTRATION_CODES.has(code)) {
        throw new PackError('PACK_SEMANTIC_DUPLICATE', `pack "${manifest.name}" attempted a duplicate registration: ${String(error)}`);
      }
      throw error;
    }
    const after = snapshotRegistrations(context);
    checkDeclarations(before, after, manifest.provides, manifest.name);
    mergePackSelections(pack, merged, owners);
    packOrder.push(manifest.name);
  }

  const algorithmSetVersion = defineOrReuseComposedSet(
    context,
    context.algorithmSetVersion ?? DEFAULT_COMPOSED_ALGORITHM_SET_VERSION,
    merged,
  );

  return Object.freeze({
    manifests: Object.freeze(normalized.map(({ manifest }) => manifest)),
    packOrder: Object.freeze(packOrder),
    algorithmSetVersion,
  });
}

/** The common entry point: only the manifests, in caller order. */
export function composeNodePacks(
  packs: readonly NodeExtensionPack[],
  context: PackRegistrationContext,
): ReadonlyArray<NodeExtensionPack['manifest']> {
  return composeNodePacksWithReport(packs, context).manifests;
}

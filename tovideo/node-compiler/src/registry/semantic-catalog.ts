/**
 * Semantic capability catalog aggregation.
 *
 * A catalog is built from the five algorithm registries plus the Node
 * Definition registry for one explicitly selected Algorithm Set. Only
 * implementations selected by that set are published; definitions are shared
 * (they are not Algorithm Set selections). Catalogs are cloned and frozen at
 * construction and are JSON-safe, so an Agent surface can publish them verbatim.
 *
 * Task 5 extends this aggregator through `extraEntries` (the Shape Registry).
 */

import { cloneAndFreeze } from '../contract/freeze.js';
import { defineOwn, isPlainObject } from '../contract/json.js';
import type {
  SemanticCapability,
  SemanticCapabilityCatalog,
  SemanticDeclaration,
} from '../contract/semantics.js';
import type { AlgorithmRegistrySet, AlgorithmSet } from './algorithm-set.js';
import { RegistryError } from './contracts.js';
import type { NodeDefinition, NodeDefinitionRegistry } from '../scene/definitions.js';

/** Families that are selected by an Algorithm Set. */
const ALGORITHM_FAMILIES = ['layout', 'relation', 'temporal', 'motion', 'style'] as const;

export interface SemanticCatalogBuildInput {
  /**
   * The set to publish. When omitted, the registry must define exactly one set;
   * that set is used so tests and single-set compilers stay terse.
   */
  algorithmSet?: AlgorithmSet;
  algorithms: AlgorithmRegistrySet;
  definitions: NodeDefinitionRegistry;
  /** Extension point: pre-built entries such as the Task 5 Shape Registry. */
  extraEntries?: readonly SemanticCapability[];
}

export type SemanticCatalogSourceSet = Omit<SemanticCatalogBuildInput, 'algorithmSet'>;

function compareStrings(left: string, right: string): number {
  if (left < right) return -1;
  if (left > right) return 1;
  return 0;
}

function definitionTargets(definition: NodeDefinition): string[] {
  return [
    ...definition.accepts.elements.map((kind) => `element:${kind}`),
    ...definition.accepts.relations.map((kind) => `relation:${kind}`),
    ...definition.accepts.motions.map((name) => `motion:${name}`),
    ...(definition.accepts.instances ? ['instance'] : []),
    ...(definition.accepts.groups ? ['group'] : []),
  ];
}

function definitionDeclaration(definition: NodeDefinition): SemanticDeclaration {
  return {
    family: 'definition',
    name: definition.name,
    summary: definition.description ?? `Node definition ${definition.name}@${definition.version}.`,
    targets: definitionTargets(definition),
    inputSchema: definition.inputs,
    ...(definition.component !== undefined ? { component: definition.component } : {}),
    boundary: {
      anchors: [...definition.boundary.anchors],
      ...(definition.boundary.anchorPatterns !== undefined ? { anchorPatterns: [...definition.boundary.anchorPatterns] } : {}),
      events: [...definition.boundary.events],
      ...(definition.boundary.eventPatterns !== undefined ? { eventPatterns: [...definition.boundary.eventPatterns] } : {}),
    },
  };
}

function assertExtraEntry(entry: SemanticCapability): void {
  if (
    entry.implementation === undefined
    || typeof entry.implementation.name !== 'string'
    || typeof entry.implementation.version !== 'string'
    || typeof entry.name !== 'string'
    || typeof entry.summary !== 'string'
  ) {
    throw new RegistryError('INVALID_SEMANTIC_DECLARATION', 'INVALID_SEMANTIC_DECLARATION: extra catalog entries need family, name, summary and implementation.');
  }
}

function resolveAlgorithmSet(input: SemanticCatalogBuildInput): AlgorithmSet {
  if (input.algorithmSet !== undefined) {
    input.algorithms.assertCompatible(input.algorithmSet);
    return input.algorithmSet;
  }
  const versions = input.algorithms.setVersions();
  if (versions.length !== 1) {
    throw new RegistryError(
      'ALGORITHM_SET_REQUIRED',
      `ALGORITHM_SET_REQUIRED: buildSemanticCatalog needs an explicit Algorithm Set when ${versions.length} sets are defined.`,
    );
  }
  return input.algorithms.getSet(versions[0] as string);
}

export function buildSemanticCatalog(input: SemanticCatalogBuildInput): SemanticCapabilityCatalog {
  const set = resolveAlgorithmSet(input);
  const entries: SemanticCapability[] = [];
  const claimed = new Map<string, { implementationName: string; version: string }>();

  const add = (declaration: SemanticDeclaration, implementation: { name: string; version: string }): void => {
    const key = `${declaration.family}|${declaration.name}`;
    const previous = claimed.get(key);
    if (previous !== undefined) {
      if (previous.implementationName !== implementation.name) {
        throw new RegistryError(
          'SEMANTIC_CONFLICT',
          `SEMANTIC_CONFLICT: ${declaration.family}.${declaration.name} is published by both `
          + `${previous.implementationName}@${previous.version} and ${implementation.name}@${implementation.version}.`,
        );
      }
      if (previous.version === implementation.version) {
        throw new RegistryError(
          'SEMANTIC_CONFLICT',
          `SEMANTIC_CONFLICT: ${declaration.family}.${declaration.name} is declared twice by `
          + `${implementation.name}@${implementation.version}.`,
        );
      }
    }
    claimed.set(key, { implementationName: implementation.name, version: implementation.version });
    entries.push({ ...declaration, implementation: { name: implementation.name, version: implementation.version } });
  };

  for (const family of ALGORITHM_FAMILIES) {
    const registry = input.algorithms[family];
    const selections = set.selections[family];
    for (const name of Object.keys(selections).sort(compareStrings)) {
      const version = selections[name] as string;
      const entry = registry.entry(name, version);
      const semantics = entry.metadata.semantics;
      if (semantics === undefined || semantics.length === 0) {
        throw new RegistryError(
          'SEMANTIC_DECLARATION_MISSING',
          `SEMANTIC_DECLARATION_MISSING: ${family}.${name}@${version} has no semantic declarations.`,
        );
      }
      for (const declaration of semantics) add(declaration, { name, version });
    }
  }

  const definitions = [...input.definitions.entries()].sort(
    (left, right) => compareStrings(left.name, right.name) || compareStrings(left.version, right.version),
  );
  for (const definition of definitions) {
    add(definitionDeclaration(definition), { name: definition.name, version: definition.version });
  }

  for (const extra of input.extraEntries ?? []) {
    assertExtraEntry(extra);
    add(extra, extra.implementation);
  }

  entries.sort((left, right) => (
    compareStrings(left.family, right.family)
    || compareStrings(left.name, right.name)
    || compareStrings(left.implementation.name, right.implementation.name)
    || compareStrings(left.implementation.version, right.implementation.version)
  ));

  return cloneAndFreeze<SemanticCapabilityCatalog>({
    catalogVersion: '2',
    algorithmSetVersion: set.version,
    entries,
  });
}

/** Build one frozen catalog per defined Algorithm Set. */
export function buildSemanticCatalogs(
  input: SemanticCatalogSourceSet,
): Readonly<Record<string, SemanticCapabilityCatalog>> {
  // Null-prototype storage keeps a caller-defined version such as `__proto__`
  // from mutating the lookup table's prototype, and keeps inherited names out
  // of `describeCapabilities`.
  const catalogs = Object.create(null) as Record<string, SemanticCapabilityCatalog>;
  for (const version of input.algorithms.setVersions()) {
    defineOwn(catalogs, version, buildSemanticCatalog({
      ...input,
      algorithmSet: input.algorithms.getSet(version),
    }));
  }
  return cloneAndFreeze(catalogs);
}

/**
 * The public `describeCapabilities` closure. Stored catalogs are already
 * frozen; each call gets its own frozen copy so callers cannot observe or
 * mutate the compiler's snapshot.
 */
export function describeSealedCapabilities(
  catalogs: Readonly<Record<string, SemanticCapabilityCatalog>>,
): (algorithmSetVersion: string) => SemanticCapabilityCatalog {
  return (algorithmSetVersion: string) => {
    const catalog = Object.hasOwn(catalogs, algorithmSetVersion)
      ? catalogs[algorithmSetVersion]
      : undefined;
    if (catalog === undefined || !isPlainObject(catalog)) {
      throw new RegistryError(
        'ALGORITHM_SET_NOT_FOUND',
        `ALGORITHM_SET_NOT_FOUND: algorithm set ${algorithmSetVersion} is not defined.`,
      );
    }
    return cloneAndFreeze(catalog);
  };
}

import type { LayoutResolver, MotionPreset, RelationResolver, StyleExpander, TemporalResolver } from './contracts.js';
import { defineOwn, isUnsafeKey } from '../contract/json.js';
import { RegistryError } from './contracts.js';
import { LayoutResolverRegistry } from './layout.js';
import { MotionPresetRegistry } from './motion.js';
import { RelationResolverRegistry } from './relation.js';
import { StyleRegistry } from './style.js';
import { TemporalResolverRegistry } from './temporal.js';

export interface AlgorithmSelections {
  /** e.g. { 'flow-overlay': 'v1' } */
  layout: Record<string, string>;
  /** e.g. { connect: 'v1' } */
  relation: Record<string, string>;
  /** e.g. { 'timeline-dag': 'v1' } */
  temporal: Record<string, string>;
  /** e.g. { 'fade-in': 'v1', draw: 'v1' } */
  motion: Record<string, string>;
  /** e.g. { default: '1' } */
  style: Record<string, string>;
}

export interface AlgorithmSetDefinition {
  /** e.g. `studio-default@4` */
  version: string;
  selections: AlgorithmSelections;
}

export interface AlgorithmSet {
  readonly version: string;
  readonly selections: AlgorithmSelections;
}

const SAFE_SET_VERSION = /^[A-Za-z0-9][A-Za-z0-9._@+-]*$/u;

function copySelectionMap(source: Readonly<Record<string, string>>): Record<string, string> {
  // Null-prototype maps keep inherited names (`constructor`, `toString`, ...)
  // from being observed as selected implementations by dictionary lookups.
  const copy = Object.create(null) as Record<string, string>;
  for (const [name, version] of Object.entries(source)) defineOwn(copy, name, version);
  return copy;
}

function freezeSelections(selections: AlgorithmSelections): AlgorithmSelections {
  const cloned: AlgorithmSelections = {
    layout: copySelectionMap(selections.layout),
    relation: copySelectionMap(selections.relation),
    temporal: copySelectionMap(selections.temporal),
    motion: copySelectionMap(selections.motion),
    style: copySelectionMap(selections.style),
  };
  for (const family of Object.values(cloned)) Object.freeze(family);
  return Object.freeze(cloned);
}

/**
 * The five registries plus the versioned Algorithm Sets that reference them.
 * Registries contain implementations only; sets contain names and versions.
 * Nothing here registers itself as an import side effect.
 */
export class AlgorithmRegistrySet {
  readonly layout: LayoutResolverRegistry;
  readonly relation: RelationResolverRegistry;
  readonly temporal: TemporalResolverRegistry;
  readonly motion: MotionPresetRegistry;
  readonly style: StyleRegistry;
  readonly #sets = new Map<string, AlgorithmSet>();
  #sealed = false;

  constructor(parts: {
    layout?: LayoutResolverRegistry;
    relation?: RelationResolverRegistry;
    temporal?: TemporalResolverRegistry;
    motion?: MotionPresetRegistry;
    style?: StyleRegistry;
  } = {}) {
    this.layout = parts.layout ?? new LayoutResolverRegistry();
    this.relation = parts.relation ?? new RelationResolverRegistry();
    this.temporal = parts.temporal ?? new TemporalResolverRegistry();
    this.motion = parts.motion ?? new MotionPresetRegistry();
    this.style = parts.style ?? new StyleRegistry();
  }

  /** Seals all five registries and this set list. Called by the composition root. */
  seal(): void {
    this.layout.seal();
    this.relation.seal();
    this.temporal.seal();
    this.motion.seal();
    this.style.seal();
    this.#sealed = true;
  }

  isSealed(): boolean {
    return this.#sealed;
  }

  defineSet(definition: AlgorithmSetDefinition): AlgorithmSet {
    if (this.#sealed) {
      throw new RegistryError('ALGORITHMS_FROZEN', 'Algorithm sets are sealed; create a new compiler to define more.');
    }
    if (definition.version.trim().length === 0) {
      throw new RegistryError('INVALID_ALGORITHM_SET', 'Algorithm set version cannot be empty.');
    }
    if (!SAFE_SET_VERSION.test(definition.version) || isUnsafeKey(definition.version)) {
      throw new RegistryError(
        'INVALID_ALGORITHM_SET',
        `Algorithm set version "${definition.version}" must be a safe identifier (letters, digits, ".", "_", "@", "+", "-").`,
      );
    }
    if (this.#sets.has(definition.version)) {
      throw new RegistryError('DUPLICATE_ALGORITHM_SET', `Algorithm set ${definition.version} is already defined.`);
    }
    const checks: [keyof AlgorithmSelections, (name: string, version: string) => boolean][] = [
      ['layout', (name, version) => this.layout.has(name, version)],
      ['relation', (name, version) => this.relation.has(name, version)],
      ['temporal', (name, version) => this.temporal.has(name, version)],
      ['motion', (name, version) => this.motion.has(name, version)],
      ['style', (name, version) => this.style.has(name, version)],
    ];
    for (const [family, exists] of checks) {
      for (const [name, version] of Object.entries(definition.selections[family])) {
        if (!exists(name, version)) {
          throw new RegistryError(
            'ALGORITHM_NOT_FOUND',
            `Algorithm set ${definition.version} references missing ${family}.${name}@${version}.`,
          );
        }
      }
    }
    const set: AlgorithmSet = Object.freeze({
      version: definition.version,
      selections: freezeSelections(definition.selections),
    });
    this.#sets.set(set.version, set);
    return set;
  }

  getSet(version: string): AlgorithmSet {
    const set = this.#sets.get(version);
    if (!set) throw new RegistryError('ALGORITHM_SET_NOT_FOUND', `Algorithm set ${version} is not defined.`);
    return set;
  }

  hasSet(version: string): boolean {
    return this.#sets.has(version);
  }

  setVersions(): string[] {
    return [...this.#sets.keys()].sort();
  }

  assertCompatible(set: AlgorithmSet): void {
    if (!this.#sets.has(set.version)) {
      throw new RegistryError('ALGORITHM_SET_NOT_FOUND', `Algorithm set ${set.version} is not defined in this registry.`);
    }
  }

  private selection(set: AlgorithmSet, family: keyof AlgorithmSelections, name: string): string {
    const versions = set.selections[family];
    const version = Object.hasOwn(versions, name) ? versions[name] : undefined;
    if (version === undefined) {
      throw new RegistryError('ALGORITHM_NOT_SELECTED', `Algorithm set ${set.version} has no ${family}.${name} selection.`);
    }
    return version;
  }

  layoutResolver(set: AlgorithmSet, name: string): LayoutResolver {
    return this.layout.resolve(name, this.selection(set, 'layout', name));
  }

  relationResolver(set: AlgorithmSet, name: string): RelationResolver {
    return this.relation.resolve(name, this.selection(set, 'relation', name));
  }

  temporalResolver(set: AlgorithmSet, name: string): TemporalResolver {
    return this.temporal.resolve(name, this.selection(set, 'temporal', name));
  }

  motionPreset(set: AlgorithmSet, name: string): MotionPreset {
    return this.motion.resolve(name, this.selection(set, 'motion', name));
  }

  styleExpander(set: AlgorithmSet, name: string): StyleExpander {
    return this.style.resolve(name, this.selection(set, 'style', name));
  }
}

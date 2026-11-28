import { cloneAndFreeze } from '../contract/freeze.js';
import { assertJsonSafe, JsonSafetyError, isPlainObject } from '../contract/json.js';
import { SEMANTIC_FAMILIES, type SemanticDeclaration, type SemanticFamily } from '../contract/semantics.js';
import { RegistryError } from './contracts.js';

/**
 * Registration metadata. Every implementation must declare at least its
 * primary semantic: a declaration whose `name` is the registered name and
 * whose `family` is the registry family. Layout resolvers may declare extra
 * size/placement words they honor.
 */
export interface RegistrationMetadata {
  semantics?: SemanticDeclaration[];
}

export interface VersionedEntry<T> {
  name: string;
  version: string;
  value: T;
  metadata: RegistrationMetadata;
}

const SEMANTIC_FAMILY_SET: ReadonlySet<string> = new Set(SEMANTIC_FAMILIES);

function isSemanticDeclaration(value: unknown): value is SemanticDeclaration {
  if (!isPlainObject(value)) return false;
  const { family, name, summary } = value as Partial<SemanticDeclaration>;
  return typeof family === 'string'
    && SEMANTIC_FAMILY_SET.has(family)
    && typeof name === 'string'
    && name.length > 0
    && typeof summary === 'string'
    && summary.trim().length > 0;
}

function semanticDeclarationError(family: string, name: string, version: string, detail: string): RegistryError {
  return new RegistryError(
    'INVALID_SEMANTIC_DECLARATION',
    `INVALID_SEMANTIC_DECLARATION: ${family}.${name}@${version} ${detail}`,
  );
}

function assertRegistrationSemantics(
  registryFamily: string,
  name: string,
  version: string,
  metadata: RegistrationMetadata,
): SemanticDeclaration[] {
  const semantics = metadata.semantics;
  const missing = new RegistryError(
    'SEMANTIC_DECLARATION_MISSING',
    `SEMANTIC_DECLARATION_MISSING: ${registryFamily}.${name}@${version} must declare metadata.semantics with a primary declaration named "${name}".`,
  );
  if (!Array.isArray(semantics) || semantics.length === 0) throw missing;
  try {
    assertJsonSafe(semantics, `${registryFamily}.${name}@${version}.metadata.semantics`);
  } catch (error) {
    if (error instanceof JsonSafetyError) {
      throw semanticDeclarationError(registryFamily, name, version, `has non-JSON-safe semantics: ${error.message}`);
    }
    throw error;
  }

  let primaries = 0;
  const claimed = new Set<string>();
  for (const declaration of semantics) {
    if (!isSemanticDeclaration(declaration)) {
      throw semanticDeclarationError(
        registryFamily,
        name,
        version,
        'has a malformed semantic declaration (family, non-empty name and summary are required).',
      );
    }
    const key = `${declaration.family}|${declaration.name}`;
    if (claimed.has(key)) {
      throw new RegistryError(
        'SEMANTIC_CONFLICT',
        `SEMANTIC_CONFLICT: ${registryFamily}.${name}@${version} declares ${declaration.family}.${declaration.name} more than once.`,
      );
    }
    claimed.add(key);
    if (declaration.name === name && declaration.family === registryFamily) primaries += 1;
  }
  if (primaries === 0) throw missing;
  return semantics;
}

/**
 * Small versioned store shared by all five algorithm families. Registration is
 * explicit (no import side effects), duplicates are rejected, values and
 * declarations are cloned and frozen on entry, and a sealed registry rejects
 * later writes.
 */
export class VersionedRegistry<T> {
  readonly family: SemanticFamily & string;
  readonly #entries = new Map<string, VersionedEntry<T>>();
  #sealed = false;

  constructor(family: SemanticFamily) {
    this.family = family;
  }

  /** Seals the registry; the composition root calls this before compiling. */
  seal(): void {
    this.#sealed = true;
  }

  isSealed(): boolean {
    return this.#sealed;
  }

  private key(name: string, version: string): string {
    return `${name}@${version}`;
  }

  register(name: string, version: string, value: T, metadata: RegistrationMetadata = {}): void {
    if (this.#sealed) {
      throw new RegistryError('ALGORITHMS_FROZEN', `${this.family} algorithms are sealed; create a new compiler to register more.`);
    }
    if (name.length === 0) throw new RegistryError('INVALID_ALGORITHM_NAME', `${this.family} algorithm name cannot be empty.`);
    if (version.length === 0) throw new RegistryError('INVALID_ALGORITHM_VERSION', `${this.family} algorithm version cannot be empty.`);
    if (name.includes('@') || version.includes('@')) {
      throw new RegistryError('INVALID_ALGORITHM_NAME', `${this.family} names and versions cannot contain "@".`);
    }
    const key = this.key(name, version);
    if (this.#entries.has(key)) {
      throw new RegistryError('DUPLICATE_ALGORITHM', `${this.family}.${key} is already registered.`);
    }
    const semantics = assertRegistrationSemantics(this.family, name, version, metadata);
    // Registries own their definitions: copy first, then freeze the copy. The
    // caller's object can no longer mutate a compiled artifact's inputs.
    this.#entries.set(key, {
      name,
      version,
      value: cloneAndFreeze(value),
      metadata: cloneAndFreeze({ semantics: [...semantics] }),
    });
  }

  has(name: string, version: string): boolean {
    return this.#entries.has(this.key(name, version));
  }

  entry(name: string, version: string): VersionedEntry<T> {
    const entry = this.#entries.get(this.key(name, version));
    if (entry === undefined) {
      throw new RegistryError('ALGORITHM_NOT_FOUND', `${this.family}.${name}@${version} is not registered.`);
    }
    return entry;
  }

  get(name: string, version: string): T {
    return this.entry(name, version).value;
  }

  entries(): VersionedEntry<T>[] {
    return [...this.#entries.values()];
  }
}

/**
 * Semantic declarations and the capability catalog they are published in.
 *
 * Extension implementations register metadata declaring what semantics they
 * provide. A catalog is built once per Algorithm Set at compiler construction,
 * cloned, frozen and JSON-safe. This module is a `contract/` leaf: it imports
 * only other contract modules and never a registry or scene module.
 */

import type { Capability } from './capabilities.js';
import type { NodeComponentMetadata } from './component.js';
import type { NodeInputSchema } from './inputs.js';

/**
 * Families a declaration may belong to. The plan's list is extended with
 * `temporal`: the compiler has a fifth algorithm registry (Timeline DAG) and
 * Task 1 requires all five algorithm families to be discoverable.
 *
 * The list is closed and node-scoped. Video-level concepts such as transitions,
 * narration and audio are owned by hosts; a host publishes its own catalog
 * rather than extending this core vocabulary.
 */
export const SEMANTIC_FAMILIES = [
  'layout',
  'size',
  'placement',
  'relation',
  'temporal',
  'motion',
  'style',
  'shape',
  'definition',
] as const;

export type SemanticFamily = (typeof SEMANTIC_FAMILIES)[number];

/** What an implementation declares; names are the Agent-facing vocabulary. */
export interface SemanticDeclaration {
  family: SemanticFamily;
  name: string;
  summary: string;
  targets?: string[];
  inputSchema?: NodeInputSchema;
  capabilities?: Capability[];
  /** Catalog v2: public component metadata for definition entries. */
  component?: NodeComponentMetadata;
  /** Catalog v2: declared public boundary (exact names and dynamic patterns). */
  boundary?: {
    anchors?: string[];
    anchorPatterns?: string[];
    events?: string[];
    eventPatterns?: string[];
  };
}

/** A published declaration bound to the implementation that fulfills it. */
export interface SemanticCapability extends SemanticDeclaration {
  implementation: { name: string; version: string };
}

/** The JSON-safe catalog Agent surfaces read for one Algorithm Set. */
export interface SemanticCapabilityCatalog {
  catalogVersion: '2';
  algorithmSetVersion: string;
  entries: SemanticCapability[];
}

/** Names of one family published by a catalog, deduped in catalog order. */
export function semanticNames(catalog: SemanticCapabilityCatalog, family: SemanticFamily): string[] {
  const names: string[] = [];
  const seen = new Set<string>();
  for (const entry of catalog.entries) {
    if (entry.family !== family || seen.has(entry.name)) continue;
    seen.add(entry.name);
    names.push(entry.name);
  }
  return names;
}

/** True when the selected Algorithm Set publishes this semantic value. */
export function catalogHasSemantic(
  catalog: SemanticCapabilityCatalog,
  family: SemanticFamily,
  name: string,
): boolean {
  return catalog.entries.some((entry) => entry.family === family && entry.name === name);
}

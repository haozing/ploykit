#!/usr/bin/env node
/**
 * Generate the Agent-facing Intent Schema from the semantic capability catalog.
 *
 * The structural rules (closed objects, conditional layout rules, paint syntax,
 * duration/timeline constraints) stay hand-authored in intent.schema.json.
 * Semantic ENUMS are not: this script overwrites them with the values the
 * selected Algorithm Set publishes, so the schema cannot drift from the
 * compiler's vocabulary.
 *
 * Run: node agent-surface/generate-schema.mjs   (after `npm run build`)
 */

import { readFile, writeFile } from 'node:fs/promises';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { createNodeCompiler, DEFAULT_ALGORITHM_SET_VERSION } from '../dist/index.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../dist/testing.js';

const here = dirname(fileURLToPath(import.meta.url));
export const schemaPath = resolve(here, 'intent.schema.json');

export async function loadBaseIntentSchema() {
  return JSON.parse(await readFile(schemaPath, 'utf8'));
}

/** Unique semantic names of one family, in catalog order. */
function namesOf(catalog, family) {
  const names = [];
  const seen = new Set();
  for (const entry of catalog.entries) {
    if (entry.family !== family || seen.has(entry.name)) continue;
    seen.add(entry.name);
    names.push(entry.name);
  }
  return names;
}

/** An enum schema, or `false` (matches nothing) when the set publishes none. */
function enumOrNever(names) {
  return names.length === 0 ? false : { enum: names };
}

function stringEnum(names) {
  return names.length === 0 ? false : { type: 'string', enum: names };
}

/**
 * Return a copy of `schema` whose semantic enums come from `catalog`. The
 * structural keywords that are protocol, not extension semantics — `auto`,
 * `fill`, `flow`, `overlay`, `free`, explicit frames — are untouched.
 */
export function applyCatalogToIntentSchema(schema, catalog) {
  if (catalog === null || typeof catalog !== 'object' || !Array.isArray(catalog.entries)) {
    throw new TypeError('applyCatalogToIntentSchema requires a SemanticCapabilityCatalog.');
  }
  const next = JSON.parse(JSON.stringify(schema));
  const sizeNames = ['auto', 'fill', ...namesOf(catalog, 'size').filter((name) => name !== 'auto' && name !== 'fill')];

  next.$comment = `Semantic enums generated from the ${catalog.algorithmSetVersion} capability catalog by generate-schema.mjs; do not edit by hand.`;

  // Motion presets are implementations selected by the Algorithm Set.
  next.$defs.motion.properties.preset = enumOrNever(namesOf(catalog, 'motion'));

  // Relation kinds are the selected relation resolvers (connect@v1 today).
  next.$defs.relation.properties.type = enumOrNever(namesOf(catalog, 'relation'));

  // Size axes keep the structural auto/fill keywords and add catalog scales.
  next.$defs.sizeAxis.oneOf[0] = enumOrNever(sizeNames);
  next.$defs.size.oneOf[0] = enumOrNever(sizeNames);

  // Overlay placement anchors are declared by the layout resolver.
  next.$defs.place.properties.at = enumOrNever(namesOf(catalog, 'placement'));

  // Style and Definition names are semantic extensions too.
  next.properties.style = stringEnum(namesOf(catalog, 'style'));
  next.properties.definition = stringEnum(namesOf(catalog, 'definition'));
  next.$defs.instanceChild.properties.style = stringEnum(namesOf(catalog, 'style'));
  next.$defs.instanceChild.properties.definition = stringEnum(namesOf(catalog, 'definition'));

  return next;
}

/** The matching Intent Schema for one selected catalog (used by MCP). */
export async function intentSchemaForCatalog(catalog) {
  return applyCatalogToIntentSchema(await loadBaseIntentSchema(), catalog);
}

export function defaultCompiler() {
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
    },
  });
}

async function main() {
  const compiler = defaultCompiler();
  const catalog = compiler.describeCapabilities(DEFAULT_ALGORITHM_SET_VERSION);
  const schema = applyCatalogToIntentSchema(await loadBaseIntentSchema(), catalog);
  await writeFile(schemaPath, `${JSON.stringify(schema, null, 2)}\n`, 'utf8');
  console.log(`generated ${schemaPath} from ${catalog.algorithmSetVersion} (${catalog.entries.length} entries)`);
}

const isMain = process.argv[1] !== undefined
  && resolve(process.argv[1]) === fileURLToPath(import.meta.url);

if (isMain) await main();

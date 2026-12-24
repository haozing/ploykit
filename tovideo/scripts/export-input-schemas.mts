/**
 * Export the AUTHORITATIVE input schema of every node component-library entry
 * into component-library/schemas.json (delivery audit r3, T3-10).
 *
 * The catalog mirror the Go host serves is generated from committed files; it
 * cannot reach into the TS definition registry at `go generate` time. This
 * script is the bridge: it resolves each node entry's definitionRef through
 * the SAME registry the compiler uses and writes the JSON-Schema projection
 * (scripts/lib/input-schema.mjs) the Studio form consumes.
 *
 * Run:    npx tsx scripts/export-input-schemas.mts
 * Check:  npx tsx scripts/export-input-schemas.mts --check
 *         (exit 1 when the committed file drifted from the registry — the
 *          matrix verifier runs the same comparison per entry)
 */
import { readFile, writeFile } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  createDefaultShapeRegistry,
} from 'semantic-node-compiler';
import {
  createDefaultAlgorithmRegistrySet,
  createDefaultDefinitionRegistry,
} from 'semantic-node-compiler/algorithms';
import { composeNodePacks } from 'node-pack-sdk';
import { explainerPack } from 'explainer-pack';

import { nodeInputSchemaToJSONSchema } from './lib/input-schema.mjs';

const ROOT = join(dirname(fileURLToPath(import.meta.url)), '..');
const LIB = join(ROOT, 'component-library');
const TARGET = join(LIB, 'schemas.json');

function buildRegistry() {
  const definitions = createDefaultDefinitionRegistry();
  composeNodePacks([explainerPack], {
    algorithms: createDefaultAlgorithmRegistrySet(),
    definitions,
    shapes: createDefaultShapeRegistry(),
  });
  return definitions;
}

const manifest = JSON.parse(await readFile(join(LIB, 'manifest.json'), 'utf8'));
const registry = buildRegistry();
const out = {};
for (const entry of manifest.components ?? []) {
  if (entry.kind !== 'node') continue;
  const [name, version] = String(entry.definitionRef).split('@');
  if (!name || !version) {
    throw new Error(`${entry.definitionRef}: definitionRef is not name@version`);
  }
  const definition = registry.get(name, version);
  if (definition.version !== version) {
    throw new Error(`${entry.definitionRef}: registry carries ${name}@${definition.version}`);
  }
  out[entry.definitionRef] = nodeInputSchemaToJSONSchema(definition.inputs);
}

const rendered = JSON.stringify(out, null, 2) + '\n';
const check = process.argv.includes('--check');
if (check) {
  let current = '';
  try {
    current = await readFile(TARGET, 'utf8');
  } catch {
    console.error('component-library/schemas.json is missing — run npx tsx scripts/export-input-schemas.mts');
    process.exit(1);
  }
  const equal = JSON.stringify(JSON.parse(current)) === JSON.stringify(JSON.parse(rendered));
  if (!equal) {
    console.error('component-library/schemas.json drifted from the definition registry — regenerate it (npx tsx scripts/export-input-schemas.mts)');
    process.exit(1);
  }
  console.log(`schemas.json matches the registry (${Object.keys(out).length} node definitions)`);
} else {
  await writeFile(TARGET, rendered);
  console.log(`wrote ${TARGET} (${Object.keys(out).length} node definitions)`);
}

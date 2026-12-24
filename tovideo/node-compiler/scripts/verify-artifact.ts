import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { isPlainObject } from '../src/index.js';
import {
  artifactHash,
  bundleHash,
  parseArtifact,
  parseBundle,
  serializeArtifact,
  serializeBundle,
  validateArtifact,
  validateBundle,
  type ArtifactBundle,
} from '../src/artifacts.js';

/**
 * Structural check on a generated artifact/bundle file: parse it with the
 * strict ABI schema, validate cross-field invariants, and prove that a
 * serialize → parse → serialize round trip is byte-identical.
 *
 * Security note: structure is not authentication. Without `--expect-hash`, a
 * tampered file that remains structurally valid passes. Pass the trusted hash
 * (e.g. from a manifest) to authenticate:
 *
 *   npm run verify:artifact -- examples/out/artifact.json --expect-hash <sha256>
 *
 * The hash is `artifactHash` for a leaf and `bundleHash` for a bundle, so a
 * swapped child artifact changes the authenticated value.
 *
 * Two input shapes are accepted:
 * - a leaf `NodeArtifact` (validateArtifact + parseArtifact)
 * - an `ArtifactBundle` whose top level has an `artifact` field
 *   (validateBundle + parseBundle, recursive)
 */
const here = dirname(fileURLToPath(import.meta.url));
const args = process.argv.slice(2);
const expectIndex = args.indexOf('--expect-hash');
const expectHash = expectIndex >= 0 ? args[expectIndex + 1] : undefined;
let fileArg: string | undefined;
for (let index = 0; index < args.length; index += 1) {
  if (index === expectIndex) {
    index += 1; // skip the hash value
    continue;
  }
  fileArg = args[index];
  break;
}
const artifactPath = fileArg === undefined
  ? resolve(here, '..', 'examples', 'out', 'artifact.json')
  : resolve(process.cwd(), fileArg);

if (expectIndex >= 0 && expectHash === undefined) {
  console.error('--expect-hash requires a 64-character sha256 hash.');
  process.exit(2);
}

const text = readFileSync(artifactPath, 'utf8');

let raw: unknown;
try {
  raw = JSON.parse(text);
} catch {
  raw = undefined;
}
const isBundle = isPlainObject(raw) && 'artifact' in raw;

const bundle: ArtifactBundle | undefined = isBundle ? parseBundle(text) : undefined;
const artifact = bundle !== undefined ? bundle.artifact : parseArtifact(text);
const roundTrip = JSON.stringify(JSON.parse(text))
  === JSON.stringify(JSON.parse(bundle !== undefined ? serializeBundle(bundle) : serializeArtifact(artifact)));
const errors = (bundle !== undefined ? validateBundle(raw) : validateArtifact(artifact))
  .filter((item) => item.severity === 'error');

const hash = bundle !== undefined ? bundleHash(bundle) : artifactHash(artifact);
const hashLabel = bundle !== undefined ? 'bundle hash' : 'artifact hash';
const authenticated = expectHash === undefined ? undefined : hash === expectHash;

console.log(`file: ${artifactPath}`);
console.log(`format: ${bundle !== undefined ? 'bundle' : 'artifact'}`);
console.log(`protocol: ${artifact.protocolVersion}, node: ${artifact.nodeId}`);
console.log(`scene: elements=${artifact.scene.elements.length} relations=${artifact.scene.relations.length} instances=${artifact.scene.instances.length}`);
console.log(`round trip: ${roundTrip ? 'identical' : 'MISMATCH'}`);
console.log(`validation errors: ${errors.length}`);
console.log(`bundle children: ${bundle !== undefined ? bundle.children.length : 0}`);
console.log(`${hashLabel}: ${hash}`);
console.log(`authentication: ${authenticated === undefined ? 'structural validation only (pass --expect-hash to authenticate)' : authenticated ? 'hash matched' : 'HASH MISMATCH'}`);
console.log(`windows: ${Object.keys(artifact.temporal.windows).length}, boundary events: ${Object.keys(artifact.boundary.events).join(', ')}`);

if (!roundTrip || errors.length > 0 || authenticated === false) process.exitCode = 1;

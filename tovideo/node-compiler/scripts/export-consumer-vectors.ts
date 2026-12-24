/**
 * Export semantic golden vectors for one ArtifactBundle.
 *
 *   npx tsx scripts/export-consumer-vectors.ts --artifact out/bundle.json --out out/vectors
 *
 * Writes `<bundleHash>.bundle.json` and `index.json`
 * (`{consumerProfile, artifactProtocol, bundleHash, vectorSetHash, frames, vectors}`).
 */
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';

import { parseBundle } from '../src/artifact/snapshot.js';
import { serializeBundle } from '../src/artifact/snapshot.js';
import { buildConsumerVectorSet } from './lib/consumer-vectors.js';

function parseArgs(argv: readonly string[]): { artifact: string; out: string } {
  let artifact: string | undefined;
  let out: string | undefined;
  for (let index = 0; index < argv.length; index += 1) {
    const argument = argv[index];
    if (argument === '--artifact' || argument === '--out') {
      const value = argv[index + 1];
      if (value === undefined || value.startsWith('--')) throw new Error(`missing value for ${argument}`);
      if (argument === '--artifact') artifact = value;
      else out = value;
      index += 1;
      continue;
    }
    throw new Error(`unknown argument "${argument ?? ''}"`);
  }
  if (artifact === undefined || out === undefined) {
    throw new Error('usage: export-consumer-vectors.ts --artifact <bundle.json> --out <dir>');
  }
  return { artifact, out };
}

function main(): void {
  const options = parseArgs(process.argv.slice(2));
  const bundle = parseBundle(readFileSync(resolve(options.artifact), 'utf8'));
  const set = buildConsumerVectorSet(bundle);
  const outDir = resolve(options.out);
  mkdirSync(outDir, { recursive: true });
  const bundlePath = join(outDir, `${set.bundleHash}.bundle.json`);
  writeFileSync(bundlePath, serializeBundle(bundle), 'utf8');
  const indexPath = join(outDir, 'index.json');
  writeFileSync(indexPath, `${JSON.stringify(set, null, 2)}\n`, 'utf8');
  console.log(JSON.stringify({
    indexPath,
    bundlePath,
    bundleHash: set.bundleHash,
    vectorSetHash: set.vectorSetHash,
    frames: set.frames,
    vectors: set.vectors.length,
  }, null, 2));
}

main();

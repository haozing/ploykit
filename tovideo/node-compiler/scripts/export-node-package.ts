/**
 * Export one compiled ArtifactBundle as a content-addressed NodePackage.
 *
 *   npx tsx scripts/export-node-package.ts --artifact out/bundle.json --out out/pkg
 *        [--workspace ws-demo] [--background page|transparent]
 *
 * Writes `<bundleHash>.bundle.json` (canonical bytes) and
 * `<bundleHash>.manifest.json`. Never imports ploykit.
 *
 * --background declares who paints the node's page background (it is written
 * into the manifest; the bundle bytes are untouched): `page` for a whole-page
 * scene, `transparent` for a layer placed on the host canvas. Omitted = the
 * builder default (`transparent`, the safe side).
 */
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';

import { parseBundle } from '../src/artifact/snapshot.js';
import { buildNodePackage, type NodeBackground } from './lib/node-package.js';

const BACKGROUNDS: readonly NodeBackground[] = ['page', 'transparent'];

function parseArgs(argv: readonly string[]): { artifact: string; out: string; workspace?: string; background?: NodeBackground } {
  let artifact: string | undefined;
  let out: string | undefined;
  let workspace: string | undefined;
  let background: NodeBackground | undefined;
  for (let index = 0; index < argv.length; index += 1) {
    const argument = argv[index];
    if (argument === '--artifact' || argument === '--out' || argument === '--workspace' || argument === '--background') {
      const value = argv[index + 1];
      if (value === undefined || value.startsWith('--')) throw new Error(`missing value for ${argument}`);
      if (argument === '--artifact') artifact = value;
      else if (argument === '--out') out = value;
      else if (argument === '--workspace') workspace = value;
      else {
        if (!(BACKGROUNDS as readonly string[]).includes(value)) {
          throw new Error(`invalid --background "${value}"; use page or transparent`);
        }
        background = value as NodeBackground;
      }
      index += 1;
      continue;
    }
    throw new Error(`unknown argument "${argument ?? ''}"`);
  }
  if (artifact === undefined || out === undefined) {
    throw new Error('usage: export-node-package.ts --artifact <bundle.json> --out <dir> [--workspace <id>] [--background page|transparent]');
  }
  return {
    artifact, out,
    ...(workspace !== undefined ? { workspace } : {}),
    ...(background !== undefined ? { background } : {}),
  };
}

function main(): void {
  const options = parseArgs(process.argv.slice(2));
  const source = readFileSync(resolve(options.artifact), 'utf8');
  const bundle = parseBundle(source);
  const pkg = buildNodePackage({
    bundle,
    ...(options.workspace !== undefined ? { workspace: options.workspace } : {}),
    ...(options.background !== undefined ? { background: options.background } : {}),
  });
  mkdirSync(resolve(options.out), { recursive: true });
  const bundlePath = join(resolve(options.out), `${pkg.bundleHash}.bundle.json`);
  const manifestPath = join(resolve(options.out), `${pkg.bundleHash}.manifest.json`);
  writeFileSync(bundlePath, pkg.bundleText, 'utf8');
  writeFileSync(manifestPath, pkg.manifestText, 'utf8');
  console.log(JSON.stringify({
    bundlePath,
    manifestPath,
    bundleHash: pkg.bundleHash,
    bundleBytesSha256: pkg.bundleBytesSha256,
    nodeId: pkg.manifest.nodeId,
    background: pkg.manifest.background,
    frameCount: pkg.manifest.frameCount,
    assets: pkg.manifest.assets.length,
    fontFamilies: pkg.manifest.fontFamilies.length,
  }, null, 2));
}

main();

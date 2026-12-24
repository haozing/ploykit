import { mkdir } from 'node:fs/promises';
import { isAbsolute, relative, resolve, sep } from 'node:path';

import type { AssetRef } from 'semantic-node-compiler';

export interface ProjectAssetResolver {
  materialize(asset: AssetRef, outDir: string): Promise<{ relativePath: string }>;
}

/** Rejects absolute paths, `..` and paths escaping `outDir`. */
export function assertInsideOutDir(outDir: string, relativePath: string): void {
  if (relativePath.trim().length === 0) throw new Error('Asset relativePath cannot be empty.');
  if (isAbsolute(relativePath)) throw new Error(`Asset path "${relativePath}" must be relative.`);
  const root = resolve(outDir);
  const target = resolve(root, relativePath);
  const rel = relative(root, target);
  if (rel.startsWith(`..${sep}`) || rel === '..' || isAbsolute(rel)) {
    throw new Error(`Asset path "${relativePath}" escapes the project output directory.`);
  }
}

export async function materializeAssets(
  assets: readonly AssetRef[],
  outDir: string,
  resolver: ProjectAssetResolver,
): Promise<Record<string, string>> {
  const paths: Record<string, string> = {};
  for (const asset of assets) {
    const materialized = await resolver.materialize(asset, outDir);
    assertInsideOutDir(outDir, materialized.relativePath);
    paths[asset.assetId] = materialized.relativePath.replaceAll('\\', '/');
  }
  return paths;
}

export async function ensureProjectDirs(outDir: string): Promise<void> {
  await mkdir(resolve(outDir, 'compositions'), { recursive: true });
  await mkdir(resolve(outDir, 'assets'), { recursive: true });
}

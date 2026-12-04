import { readdir, readFile } from 'node:fs/promises';
import { dirname, extname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import * as ts from 'typescript';
import { describe, expect, it } from 'vitest';

import {
  createDefaultAlgorithmRegistrySet,
  SEMANTIC_FAMILIES,
  type MotionPreset,
} from '../src/algorithms.js';

/**
 * Host-boundary guard: the core compiler must stay consumable without any
 * video host installed. This test fails the moment a host import, a host
 * dependency or a host-only semantic family leaks into `src/`.
 */

const SRC = resolve(dirname(fileURLToPath(import.meta.url)), '../src');
const PACKAGE_JSON = resolve(SRC, '../package.json');
const HOST_NAMES = ['video-composer', 'hypit', 'hyperframes', 'hyperframes-adapter', 'node-pack-sdk'];

async function sourceFiles(dir: string = SRC): Promise<string[]> {
  const files: string[] = [];
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) files.push(...await sourceFiles(path));
    else if (entry.isFile() && extname(entry.name) === '.ts') files.push(path);
  }
  return files;
}

/** Import/export/dynamic-import/require specifiers, parsed with the TS AST. */
function specifiers(fileName: string, source: string): string[] {
  const file = ts.createSourceFile(fileName, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TS);
  const found: string[] = [];
  const add = (node: ts.Node | undefined): void => {
    if (node !== undefined && ts.isStringLiteral(node)) found.push(node.text);
  };

  const visit = (node: ts.Node): void => {
    if (ts.isImportDeclaration(node) || ts.isExportDeclaration(node)) {
      add(node.moduleSpecifier);
    } else if (
      ts.isImportEqualsDeclaration(node)
      && ts.isExternalModuleReference(node.moduleReference)
    ) {
      add(node.moduleReference.expression);
    } else if (
      ts.isCallExpression(node)
      && (node.expression.kind === ts.SyntaxKind.ImportKeyword
        || (ts.isIdentifier(node.expression) && node.expression.text === 'require'))
    ) {
      add(node.arguments[0]);
    }
    ts.forEachChild(node, visit);
  };

  visit(file);
  return found;
}

function isAllowed(specifier: string): boolean {
  return specifier.startsWith('./') || specifier.startsWith('../') || specifier.startsWith('node:');
}

describe('core host boundary', () => {
  it('imports only relative modules and node: builtins', async () => {
    const violations: string[] = [];
    for (const file of await sourceFiles()) {
      const source = await readFile(file, 'utf8');
      for (const specifier of specifiers(file, source)) {
        if (!isAllowed(specifier)) violations.push(`${file.slice(SRC.length + 1)} -> ${specifier}`);
      }
    }
    expect(violations).toEqual([]);
  });

  it('has no runtime, peer or optional dependencies', async () => {
    const pkg = JSON.parse(await readFile(PACKAGE_JSON, 'utf8')) as Record<string, unknown>;
    for (const field of ['dependencies', 'peerDependencies', 'optionalDependencies']) {
      expect(Object.keys((pkg[field] as Record<string, unknown> | undefined) ?? {}), field).toEqual([]);
    }
    // The host ban scopes to the RUNTIME dependency fields: the core module
    // graph (src/) must install and run without any host. devDependencies
    // may carry the author-time tooling layer (scripts/lib/component-source.ts
    // composes packs + providers into compiled variants — explicitly a
    // host-wired tool, never a core import; test 1 above keeps src/ clean).
    const runtimeFields = JSON.stringify({
      dependencies: pkg.dependencies ?? {},
      peerDependencies: pkg.peerDependencies ?? {},
      optionalDependencies: pkg.optionalDependencies ?? {},
    });
    for (const name of HOST_NAMES) {
      expect(runtimeFields, name).not.toContain(`"${name}"`);
    }
  });

  it('publishes a closed, node-scoped semantic vocabulary', () => {
    expect(SEMANTIC_FAMILIES).not.toContain('transition');
    expect(SEMANTIC_FAMILIES).not.toContain('narration');
    expect(SEMANTIC_FAMILIES).not.toContain('audio');
  });

  it('rejects a host-only family at registration time', () => {
    const algorithms = createDefaultAlgorithmRegistrySet();
    const preset: MotionPreset = {
      name: 'fade-in',
      version: 'v9',
      estimate: () => ({ minFrames: 1, desiredFrames: 6, maxFrames: 10 }),
      compile: () => ({ ok: true, value: { tracks: [], diagnostics: [] }, diagnostics: [] }),
      capabilities: () => [],
    };

    expect(() => algorithms.motion.register('fade-in', 'v9', preset, {
      semantics: [
        { family: 'motion', name: 'fade-in', summary: 'primary declaration' },
        { family: 'transition' as never, name: 'dissolve', summary: 'a host concept' },
      ],
    })).toThrow('INVALID_SEMANTIC_DECLARATION');
  });
});

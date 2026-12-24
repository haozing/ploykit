import { readdir, readFile } from 'node:fs/promises';
import { dirname, extname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import * as ts from 'typescript';
import { describe, expect, it } from 'vitest';

import { createTestPackContext } from '../src/testing.js';

/**
 * Host-boundary guard for the pack protocol. A pack SDK that imports a video
 * host is no longer a node protocol; this test makes that failure mechanical.
 */

const SRC = resolve(dirname(fileURLToPath(import.meta.url)), '../src');
const PACKAGE_JSON = resolve(SRC, '../package.json');

async function sourceFiles(dir: string = SRC): Promise<string[]> {
  const files: string[] = [];
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) files.push(...await sourceFiles(path));
    else if (entry.isFile() && extname(entry.name) === '.ts') files.push(path);
  }
  return files;
}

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
  return specifier.startsWith('./')
    || specifier.startsWith('../')
    || specifier.startsWith('node:')
    || specifier === 'semantic-node-compiler'
    || specifier.startsWith('semantic-node-compiler/');
}

describe('pack SDK host boundary', () => {
  it('imports only core and relative modules', async () => {
    const violations: string[] = [];
    for (const file of await sourceFiles()) {
      const source = await readFile(file, 'utf8');
      for (const specifier of specifiers(file, source)) {
        if (!isAllowed(specifier)) violations.push(`${file.slice(SRC.length + 1)} -> ${specifier}`);
      }
    }
    expect(violations).toEqual([]);
  });

  it('depends on core only', async () => {
    const pkg = JSON.parse(await readFile(PACKAGE_JSON, 'utf8')) as {
      dependencies?: Record<string, string>;
    };
    expect(Object.keys(pkg.dependencies ?? {})).toEqual(['semantic-node-compiler']);
  });

  it('does not expose a transition registry in the pack context', () => {
    const context = createTestPackContext();
    expect(Object.keys(context).sort()).toEqual(['algorithms', 'definitions', 'shapes']);
  });
});

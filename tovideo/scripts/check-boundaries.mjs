#!/usr/bin/env node
/**
 * Boundary gate: the package graph this repository claims, checked instead of assumed.
 *
 *   node scripts/check-boundaries.mjs
 *
 * What it enforces, for every workspace package:
 *
 *   1. A relative import may not leave its own package (no `../../other/src/x`).
 *   2. A bare import may only name a package that the importer DECLARES
 *      (dependencies / peerDependencies; devDependencies count for test files only).
 *      This is what makes `node-compiler`'s "zero dependencies" a fact rather
 *      than a promise: it declares none, so importing any sibling is a violation.
 *   3. A subpath import must exist in the target's `exports` map (no reaching
 *      into a sibling's `dist/` or `src/` by path).
 *   4. No package may depend on an application (only `hyperframes-adapter` is an
 *      application today): packs and hosts are consumed by apps, never the reverse.
 *
 * Exit status 1 on the first violation list, 0 when the graph holds.
 *
 * Why a script and not 20 package.jsons: the package boundary only enforces
 * "you may import what you declare". It does not stop a sibling from being
 * declared, and it says nothing about relative escapes. This checks the shape
 * the architecture is supposed to have; the packages are the distribution unit.
 */
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { dirname, join, relative, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const rootManifest = JSON.parse(readFileSync(join(ROOT, 'package.json'), 'utf8'));

/** Directories that are applications, not libraries: nothing may depend on them. */
const APPLICATIONS = new Set(['hyperframes-adapter']);

const IMPORT_PATTERNS = [
  // Only real module declarations: keyword-anchored, so strings or error
  // messages mentioning the word "from" are never read as imports.
  /^\s*import\s+(?:type\s+)?[^'";]*?\bfrom\s*['"]([^'"]+)['"]/gm,
  /^\s*import\s+['"]([^'"]+)['"]/gm,
  /^\s*export\s+(?:type\s+)?[^'";]*?\bfrom\s*['"]([^'"]+)['"]/gm,
  /\bimport\s*\(\s*['"]([^'"]+)['"]\s*\)/g,
  /\brequire\s*\(\s*['"]([^'"]+)['"]\s*\)/g,
];

function isTestFile(file) {
  return /(^|[/\\])(tests?|__tests__)[/\\]/.test(file) || /\.(test|spec)\.[cm]?[jt]sx?$/.test(file);
}

function packageNameOf(spec) {
  if (spec.startsWith('@')) return spec.split('/').slice(0, 2).join('/');
  return spec.split('/')[0];
}

function subpathOf(spec) {
  const name = packageNameOf(spec);
  const rest = spec.slice(name.length);
  return rest === '' ? '.' : `.${rest}`;
}

/** Every file under `dir`, skipping build output and installs. */
function sourceFiles(dir) {
  const out = [];
  const walk = (current) => {
    for (const entry of readdirSync(current, { withFileTypes: true })) {
      const full = join(current, entry.name);
      if (entry.isDirectory()) {
        if (entry.name === 'node_modules' || entry.name === 'dist' || entry.name === 'out') continue;
        walk(full);
      } else if (/\.[cm]?[jt]sx?$/.test(entry.name)) {
        out.push(full);
      }
    }
  };
  if (!statSync(dir, { throwIfNoEntry: false })?.isDirectory()) return out;
  walk(dir);
  return out;
}

// ---- the graph as declared -------------------------------------------------
const packages = new Map(); // name -> { dir, manifest }
for (const workspace of rootManifest.workspaces ?? []) {
  const dir = join(ROOT, workspace);
  const manifest = JSON.parse(readFileSync(join(dir, 'package.json'), 'utf8'));
  packages.set(manifest.name, { dir, manifest, workspace });
}

// ---- the graph as written --------------------------------------------------
const violations = [];

for (const [name, pkg] of packages) {
  const declared = { ...(pkg.manifest.peerDependencies ?? {}), ...(pkg.manifest.dependencies ?? {}) };
  const devDeclared = pkg.manifest.devDependencies ?? {};
  const files = [...sourceFiles(join(pkg.dir, 'src')), ...sourceFiles(join(pkg.dir, 'tests'))];

  for (const file of files) {
    const text = readFileSync(file, 'utf8');
    const shown = relative(ROOT, file).split(sep).join('/');
    const test = isTestFile(file);

    for (const pattern of IMPORT_PATTERNS) {
      pattern.lastIndex = 0;
      let match;
      while ((match = pattern.exec(text)) !== null) {
        const spec = match[1];
        if (!spec) continue;

        if (spec.startsWith('.')) {
          const target = resolve(dirname(file), spec);
          if (target !== pkg.dir && !target.startsWith(pkg.dir + sep)) {
            violations.push(`${shown}: relative import leaves its package: ${spec}`);
          }
          continue;
        }

        const depName = packageNameOf(spec);
        if (depName.startsWith('node:')) continue;

        if (packages.has(depName)) {
          if (APPLICATIONS.has(depName)) {
            violations.push(`${shown}: imports the application "${depName}" (applications are not libraries)`);
            continue;
          }
          const allowed = Object.hasOwn(declared, depName) || (test && Object.hasOwn(devDeclared, depName));
          if (!allowed) {
            const where = test ? 'dependencies/peerDependencies/devDependencies' : 'dependencies/peerDependencies';
            violations.push(`${shown}: imports "${spec}" but does not declare "${depName}" in ${where}`);
            continue;
          }
          const target = packages.get(depName).manifest;
          const exportsField = target.exports;
          if (exportsField && typeof exportsField === 'object') {
            const wanted = subpathOf(spec);
            const keys = Object.keys(exportsField);
            const covered = keys.includes(wanted) || keys.includes('*') || keys.some((key) => key.endsWith('/*') && wanted.startsWith(key.slice(0, -1)));
            if (!covered) {
              violations.push(`${shown}: imports "${spec}" but "${depName}" exports only [${keys.join(', ')}]`);
            }
          }
        } else {
          // External npm package: rule 2 applies equally — a bare import must
          // be declared by the importing package.
          const allowed = Object.hasOwn(declared, depName) || (test && Object.hasOwn(devDeclared, depName));
          if (!allowed) {
            const where = test ? 'dependencies/peerDependencies/devDependencies' : 'dependencies/peerDependencies';
            violations.push(`${shown}: imports external package "${spec}" but does not declare "${depName}" in ${where}`);
          }
        }
      }
    }
  }
}

if (violations.length > 0) {
  console.error(`boundaries: ${violations.length} violation(s)\n`);
  for (const line of violations) console.error(`  ${line}`);
  process.exit(1);
}

const edges = [];
for (const [name, pkg] of packages) {
  const deps = Object.keys({ ...(pkg.manifest.peerDependencies ?? {}), ...(pkg.manifest.dependencies ?? {}) }).filter((dep) => packages.has(dep));
  if (deps.length > 0) edges.push(`${name} -> ${deps.join(', ')}`);
}
console.log(`boundaries: ${packages.size} packages, ${edges.length} internal edges, 0 violations`);
for (const edge of edges) console.log(`  ${edge}`);

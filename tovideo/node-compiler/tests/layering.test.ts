import { readdirSync, readFileSync } from 'node:fs';
import { dirname, join, relative, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

const here = dirname(fileURLToPath(import.meta.url));
const srcRoot = resolve(here, '..', 'src');

/** Allowed dependency edges from the architecture doc, section 7. */
const ALLOWED: Record<string, readonly string[]> = {
  contract: [],
  spi: ['contract'],
  scene: ['contract'],
  registry: ['contract', 'scene'],
  semantic: ['contract', 'scene'],
  context: ['contract', 'spi'],
  solver: ['contract', 'scene', 'context', 'registry'],
  artifact: ['contract'],
  compiler: ['contract', 'spi', 'semantic', 'scene', 'context', 'registry', 'solver', 'artifact'],
  // The SDK barrel re-exports default algorithm factories and definition
  // utilities, but never the composition root itself.
  algorithms: ['contract', 'scene', 'registry', 'solver'],
  artifacts: ['contract', 'artifact'],
  testing: ['contract', 'spi'],
  index: ['contract', 'compiler', 'semantic', 'scene', 'context', 'registry', 'solver', 'artifact', 'spi'],
};

function listTypeScript(dir: string): string[] {
  const entries = readdirSync(dir, { withFileTypes: true });
  const files: string[] = [];
  for (const entry of entries) {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) files.push(...listTypeScript(path));
    else if (entry.name.endsWith('.ts')) files.push(path);
  }
  return files;
}

function moduleOf(file: string): string {
  const parts = relative(srcRoot, file).split(sep);
  const head = parts[0] as string;
  if (parts.length > 1) return head;
  // Root-level barrels: src/index.ts, src/algorithms.ts, src/artifacts.ts, ...
  return head.replace(/\.(?:[cm]?js|tsx?)$/u, '');
}

describe('layering: module dependency rules', () => {
  it('src 内所有相对 import 都符合 §7 的允许方向', () => {
    const violations: string[] = [];
    for (const file of listTypeScript(srcRoot)) {
      const source = moduleOf(file);
      const content = readFileSync(file, 'utf8');
      for (const match of content.matchAll(/(?:from|import)\s*['"]([^'"]+)['"]/g)) {
        const specifier = match[1];
        if (!specifier || !specifier.startsWith('.')) continue;
        const targetPath = resolve(dirname(file), specifier);
        const target = moduleOf(targetPath);
        if (target === source) continue;
        if (!ALLOWED[source]?.includes(target)) {
          violations.push(`${relative(srcRoot, file)} -> ${target} (${specifier})`);
        }
      }
    }
    expect(violations).toEqual([]);
  });

  it('contract 是叶子模块且不导入任何核心模块', () => {
    for (const file of listTypeScript(join(srcRoot, 'contract'))) {
      const content = readFileSync(file, 'utf8');
      for (const match of content.matchAll(/(?:from|import)\s*['"]([^'"]+)['"]/g)) {
        const specifier = match[1];
        if (specifier?.startsWith('.')) {
          const target = moduleOf(resolve(dirname(file), specifier));
          expect(target, `${file} imports ${specifier}`).toBe('contract');
        }
      }
    }
  });

  it('contract 永不导入 registry/** 或 scene/**（contract → scene 方向不反转）', () => {
    const violations: string[] = [];
    for (const file of listTypeScript(join(srcRoot, 'contract'))) {
      const content = readFileSync(file, 'utf8');
      for (const match of content.matchAll(/(?:from|import)\s*['"]([^'"]+)['"]/g)) {
        const specifier = match[1];
        if (!specifier?.startsWith('.')) continue;
        const target = moduleOf(resolve(dirname(file), specifier));
        if (target === 'registry' || target === 'scene') {
          violations.push(`${relative(srcRoot, file)} -> ${specifier}`);
        }
      }
    }
    expect(violations).toEqual([]);
  });

  it('solver 不导入动画/渲染后端，registry 不导入默认算法实现', () => {
    const solverFiles = listTypeScript(join(srcRoot, 'solver'));
    for (const file of solverFiles) {
      const content = readFileSync(file, 'utf8');
      expect(content, file).not.toMatch(/spi\/(animation|render)/);
    }
    const registryFiles = listTypeScript(join(srcRoot, 'registry'));
    for (const file of registryFiles) {
      const content = readFileSync(file, 'utf8');
      expect(content, file).not.toMatch(/solver\//);
    }
  });

  it('运行时 import 图没有文件级循环', () => {
    const files = listTypeScript(srcRoot);
    const graph = new Map<string, string[]>();
    for (const file of files) {
      const content = readFileSync(file, 'utf8');
      const edges: string[] = [];
      for (const line of content.split(/\r?\n/u)) {
        // Type-only imports are erased at runtime and cannot form a cycle.
        if (/^\s*import\s+type\b/u.test(line)) continue;
        const match = line.match(/^\s*(?:import|export)\s+.*?from\s+['"](\.[^'"]+)['"]/u);
        if (match?.[1] === undefined) continue;
        edges.push(resolve(dirname(file), match[1]));
      }
      graph.set(resolve(file), edges);
    }

    const state = new Map<string, 'visiting' | 'done'>();
    const stack: string[] = [];
    const cycles: string[] = [];
    const visit = (file: string): void => {
      const current = state.get(file);
      if (current === 'done') return;
      if (current === 'visiting') {
        cycles.push([...stack.slice(stack.indexOf(file)), file].map((item) => relative(srcRoot, item)).join(' -> '));
        return;
      }
      state.set(file, 'visiting');
      stack.push(file);
      for (const target of graph.get(file) ?? []) {
        if (graph.has(target)) visit(target);
      }
      stack.pop();
      state.set(file, 'done');
    };
    for (const file of graph.keys()) visit(file);
    expect(cycles).toEqual([]);
  });
});

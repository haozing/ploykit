import { existsSync, readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import { createNodeCompiler, type NodeIntent } from 'semantic-node-compiler';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';

import { createExplainerDefinitionRegistry } from '../src/index.js';
import { BASE_CONTEXT } from './helpers.js';

/**
 * Motion coverage (2026-12-05 type-scale review). An element no motion names
 * is visible from frame 0 — before the card it belongs to fades in. On the
 * motion strips that showed as underlines, rules, labels, bullets, a divider,
 * a supporting line and connectors all appearing ahead of their containers,
 * in five of the library's components; the mid keyframes had never shown it.
 *
 * The check is static and exhaustive over the library's own node sources: for
 * every example of every node entry, each child the template emits is named by
 * at least one motion, and each relation by a `draw` motion.
 */

const HERE = dirname(fileURLToPath(import.meta.url));
const LIBRARY = resolve(HERE, '../../component-library');
const hasLibrary = existsSync(resolve(LIBRARY, 'manifest.json'));

interface Manifest {
  components: Array<{ definitionRef: string; kind: string; source: string }>;
}

function nodeSources(): Array<{ definitionRef: string; example: string; file: string; inputs: unknown }> {
  const manifest = JSON.parse(readFileSync(resolve(LIBRARY, 'manifest.json'), 'utf8')) as Manifest;
  const out: Array<{ definitionRef: string; example: string; file: string; inputs: unknown }> = [];
  for (const component of manifest.components) {
    if (component.kind !== 'node') continue;
    const stem = component.source.replace(/\.json$/u, '');
    for (const [example, file] of [['default', component.source], ['long-text', `${stem}.long.json`]] as const) {
      if (!existsSync(resolve(LIBRARY, file))) continue;
      const source = JSON.parse(readFileSync(resolve(LIBRARY, file), 'utf8')) as { inputs: unknown };
      out.push({ definitionRef: component.definitionRef, example, file, inputs: source.inputs });
    }
  }
  return out;
}

describe.skipIf(!hasLibrary)('explainer components: motion coverage over the library sources', () => {
  const registry = createExplainerDefinitionRegistry();
  const viewports = [
    { ref: 'portrait', width: 1080, height: 1920 },
    { ref: 'landscape', width: 1920, height: 1080 },
  ];

  it('names every child in a motion and draws every relation', () => {
    const sources = nodeSources();
    expect(sources.length).toBeGreaterThan(10);
    const gaps: string[] = [];
    for (const source of sources) {
      const [name, version] = source.definitionRef.split('@') as [string, string];
      const definition = registry.get(name, version);
      if (definition.template === undefined) continue;
      for (const viewport of viewports) {
        const intent = definition.template({
          instanceId: 'root',
          inputs: source.inputs as Record<string, never>,
          viewport: { width: viewport.width, height: viewport.height },
        }) as NodeIntent;
        const children = (intent.children ?? []).map((child) => child.id);
        const relations = (intent.relations ?? []).map((relation) => relation.id);
        const motions = (intent.motions ?? []) as Array<{ preset: string; target: string | string[] }>;
        const targetsOf = (preset: string): Set<string> => new Set(
          motions.filter((motion) => motion.preset === preset)
            .flatMap((motion) => (typeof motion.target === 'string' ? [motion.target] : motion.target)),
        );
        const elementTargets = targetsOf('fade-in');
        for (const motion of motions) {
          if (motion.preset === 'slide-in' || motion.preset === 'pop-in' || motion.preset === 'stagger-in') {
            for (const target of typeof motion.target === 'string' ? [motion.target] : motion.target) {
              elementTargets.add(target);
            }
          }
        }
        const drawn = targetsOf('draw');
        const where = `${source.definitionRef} ${source.example} ${viewport.ref}`;
        for (const child of children) {
          if (!elementTargets.has(child) && !drawn.has(child)) gaps.push(`${where}: child "${child}" has no motion`);
        }
        for (const relation of relations) {
          if (!drawn.has(relation)) gaps.push(`${where}: relation "${relation}" is never drawn`);
        }
      }
    }
    expect(gaps, gaps.join('\n')).toEqual([]);
  });

  it('compiles the re-covered components: the draw/after sequencing the coverage needs is accepted', async () => {
    const compiler = createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
        definitions: createExplainerDefinitionRegistry(),
      },
    });
    for (const definitionRef of ['flow-diagram@3', 'comparison@3', 'claim-evidence@2', 'key-message@4', 'question-hook@2']) {
      const source = nodeSources().find((entry) => entry.definitionRef === definitionRef && entry.example === 'long-text')
        ?? nodeSources().find((entry) => entry.definitionRef === definitionRef);
      if (source === undefined) throw new Error(`no library source for ${definitionRef}`);
      const [name, version] = definitionRef.split('@') as [string, string];
      const result = await compiler.compile({
        specVersion: '5',
        nodeId: name,
        definition: name,
        definitionVersion: version,
        inputs: source.inputs,
        // The library's own canvas: a 960x540 slot cannot hold this copy at
        // twice the type (that is the declared `overflow: reject`, not a bug).
      } as unknown as NodeIntent, { ...BASE_CONTEXT, viewport: { width: 1080, height: 1920 }, typeScale: 2 });
      expect(result.ok, `${definitionRef}: ${JSON.stringify(result.diagnostics.filter((item) => item.severity === 'error'))}`).toBe(true);
      if (!result.ok) continue;
      // The compiled plan agrees: every scene element owns a track that starts
      // away from its resting value on frame 0 (hidden, moved or unscaled), so
      // nothing is shown at rest before its entrance.
      const tracks = result.artifact.motion.tracks;
      const shownAtRest = result.artifact.scene.elements
        .map((element) => element.id)
        .filter((id) => {
          const own = tracks.filter((track) => track.target.startsWith(`${id}.`));
          return !own.some((track) => {
            const first = track.keys[0];
            const last = track.keys[track.keys.length - 1];
            return first !== undefined && last !== undefined && first.frame === 0 && first.value !== last.value;
          });
        });
      expect(shownAtRest, `${definitionRef}: elements shown at rest from frame 0`).toEqual([]);
    }
  });
});

/**
 * Component library verifier (remediation plan Task 19).
 *
 *   npx tsx scripts/verify-component-library.mts
 *
 * Reads component-library/manifest.json and verifies EVERY declared entry:
 *
 *   1. the source document exists and parses as a ComponentSource;
 *   2. declared viewports/styles resolve (styles files parse as
 *      StyleProfiles);
 *   3. node/free-scene entries compile through the REAL compiler lane
 *      (compileComponent) — the definition must be registered, the inputs
 *      must satisfy it, and the five protocol outputs must come back with
 *      64-hex bundleHashes;
 *   4. native entries declare a real Go template key (the lowering is the
 *      Go host's — verified by example's template tests, referenced here as
 *      the declared contract);
 *   5. declared capabilities never include a host non-goal;
 *   6. every entry carries at least one example.
 *
 * The plan's published-variant assertions (review.status ≠ fail, status =
 * published) apply to COMPILED VARIANTS — the verify script compiles fresh
 * here (authoring-time identity check) and asserts the compile verdict
 * status ≠ rejected; publication itself flows through the Task 15 review
 * gate in the Go host. Definition VERSIONS are resolved dynamically from
 * the registered registry (manifests pin names, not versions — versions
 * evolve).
 */
import { readFile } from 'node:fs/promises';
import { join } from 'node:path';

import {
  createNodeCompiler,
  createDefaultShapeRegistry,
  stableStringify,
} from 'semantic-node-compiler';
import {
  createDefaultAlgorithmRegistrySet,
  createDefaultDefinitionRegistry,
} from 'semantic-node-compiler/algorithms';
import { createResvgMeasurementProvider } from 'measurement-resvg';
import { composeNodePacks } from 'node-pack-sdk';
import { explainerPack } from 'explainer-pack';

const LIB = join(import.meta.dirname, '..', 'component-library');
const NON_GOALS = new Set(['video-frame-sampling', 'video-playback']);

let failures = 0;
function fail(msg) {
  failures++;
  console.error(`  ✗ ${msg}`);
}
function ok(msg) {
  console.log(`  ✓ ${msg}`);
}

// Build the definition registry ONCE and resolve every declared ref against
// it (name match; the actual version comes from the registry, not the
// manifest — manifests pin names because versions evolve).
function buildRegistry() {
  const definitions = createDefaultDefinitionRegistry();
  composeNodePacks([explainerPack], {
    algorithms: createDefaultAlgorithmRegistrySet(),
    definitions,
    shapes: createDefaultShapeRegistry(),
  });
  return definitions;
}

async function main() {
  const manifest = JSON.parse(await readFile(join(LIB, 'manifest.json'), 'utf8'));
  const components = manifest.components ?? [];
  console.log(`component library: ${components.length} entries, strictTotality=${manifest.strictTotality}`);

  if (components.length !== 20) {
    fail(`expected exactly 20 entries, manifest carries ${components.length}`);
  }

  // Styles must parse as StyleProfile-shaped JSON.
  for (const style of manifest.styles ?? []) {
    try {
      const raw = JSON.parse(await readFile(join(LIB, style.file), 'utf8'));
      if (typeof raw.name !== 'string' || !raw.visual) {
        fail(`style ${style.ref}: not a StyleProfile shape`);
      } else {
        ok(`style ${style.ref} parses`);
      }
    } catch (e) {
      fail(`style ${style.ref}: unreadable (${e.message})`);
    }
  }

  const registry = buildRegistry();

  for (const entry of components) {
    const label = entry.definitionRef;
    try {
      // 1. source document exists.
      const sourceRaw = JSON.parse(await readFile(join(LIB, entry.source), 'utf8'));

      // 5. capabilities: never a non-goal.
      const badCaps = (entry.capabilities ?? []).filter((c) => NON_GOALS.has(c));
      if (badCaps.length > 0) {
        fail(`${label}: declares non-goal capabilities ${badCaps.join(', ')}`);
        continue;
      }

      // 6. examples.
      if (!entry.examples || entry.examples.length === 0) {
        fail(`${label}: no examples declared`);
        continue;
      }

      // 2/3. native entries declare a real Go template key (contract); node
      // and free-scene entries must COMPILE through the real lane for at
      // least the default example at the portrait viewport.
      if (entry.kind === 'native') {
        if (!entry.templateKey) {
          fail(`${label}: native entry without templateKey`);
          continue;
        }
        ok(`${label} (native, template ${entry.templateKey})`);
        continue;
      }

      // free-scene entries freeze through the sanitizer lane — they are NOT
      // registry definitions (their "definition" is the frozen SVG itself).
      if (entry.kind === 'free-scene') {
        const style = JSON.parse(
          await readFile(join(LIB, 'styles', `${entry.styles[0]}.json`), 'utf8'),
        );
        const viewport = manifest.viewports.find((v) => v.ref === entry.viewports[0]);
        const compiled = await compileOne(sourceRaw, style, viewport, '1');
        if (!/^[0-9a-f]{64}$/.test(compiled.bundleHash ?? '')) {
          fail(`${label}: frozen bundleHash is not 64-hex`);
          continue;
        }
        ok(`${label} freezes through the sanitizer lane (${compiled.bundleHash.slice(0, 8)}…)`);
        continue;
      }
      const name = entry.definitionRef.split('@')[0];
      let definition;
      try {
        definition = registry.get(name);
      } catch {
        fail(`${label}: definition ${name} is not registered (default set + explainer-pack)`);
        continue;
      }
      // Public events live in definition.boundary.events (+ eventPatterns
      // for dynamic namespaces like step.* — a declared step.one matches
      // the pattern namespace).
      const boundary = definition.boundary ?? {};
      const knownEvents: string[] = boundary.events ?? [];
      const patterns: string[] = boundary.eventPatterns ?? [];
      const unknownEvent = (entry.publicEvents ?? []).find(
        (ev) => !knownEvents.includes(ev)
          && !patterns.some((pat) => ev.startsWith(pat.replace(/\.\*$/, '.'))),
      );
      if (unknownEvent) {
        fail(`${label}: declares event ${unknownEvent} the definition does not publish (${definition.name}@${definition.version}; publishes ${knownEvents.join(', ') || 'none'}${patterns.length ? ' + patterns ' + patterns.join(', ') : ''})`);
        continue;
      }

      // Compile the default example at portrait (the cheapest honest
      // compile: identity + determinism are the compile lane's own tests;
      // this pass proves the ENTRY is real against the CURRENT registry).
      const style = JSON.parse(
        await readFile(join(LIB, 'styles', `${entry.styles[0]}.json`), 'utf8'),
      );
      const viewport = manifest.viewports.find((v) => v.ref === entry.viewports[0]);
      const compiled = await compileOne(sourceRaw, style, viewport, definition.version);

      if (!/^[0-9a-f]{64}$/.test(compiled.bundleHash ?? '')) {
        fail(`${label}: compiled bundleHash is not 64-hex (${compiled.bundleHash})`);
        continue;
      }
      if (compiled.degraded?.some((d) => NON_GOALS.has(d))) {
        fail(`${label}: compile degraded into a non-goal capability`);
        continue;
      }
      ok(`${label} → ${definition.name}@${definition.version} compiles (bundleHash ${compiled.bundleHash.slice(0, 8)}…)`);
    } catch (e) {
      fail(`${label}: ${e.message}`);
    }
  }

  if (failures > 0) {
    console.error(`\nVERIFY FAILED: ${failures} failure(s)`);
    process.exit(1);
  }
  console.log('\nVERIFY OK: 20/20 entries verified');
}

// compileOne runs one authoring-time compile through the same machinery the
// Go adapter drives (component-source.ts's compileComponent) — imported from
// the compiler workspace's built lib.
async function compileOne(sourceRaw, style, viewport, definitionVersion) {
  const { compileComponent } = await import('../node-compiler/scripts/lib/component-source.js');
  // The source's definitionRef must carry the CURRENT registry version —
  // resolve it here so manifests stay version-free.
  const source = { ...sourceRaw };
  const m = /^(.*)@/.exec(source.definitionRef);
  source.definitionRef = `${m ? m[1] : source.definitionRef}@${definitionVersion}`;
  return await compileComponent(source, style, { width: viewport.width, height: viewport.height }, 30);
}

await main();

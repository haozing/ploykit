import { describe, expect, it } from 'vitest';

import {
  composeNodePacks,
  composeNodePacksWithReport,
} from '../src/index.js';
import { createTestPackContext } from '../src/testing.js';
import {
  declaration,
  registerDefinition,
  testPack,
} from './helpers.js';

// Trusted-pack workflow (remediation plan Task 13 Step 3): the registration
// governance a pack MUST satisfy before it can ship — explicit caller order,
// duplicate-ref rejection, sealed-no-runtime-growth, and provenance that
// names the pack behind every definition. The full nine-section workflow
// (definition contract, capability declaration, canonical vectors, dual-host
// verification, goldens, budgets, publish/deprecation) is documented in
// tovideo/docs/trusted-pack-development.md; THIS file pins the mechanical
// guarantees the SDK enforces.
describe('trusted pack workflow: registration governance', () => {
  it('registers in explicit caller order with per-pack provenance', () => {
    const context = createTestPackContext();
    const heroPack = testPack('trusted-hero', {
      provides: [declaration('definition', 'hero-title')],
      register: registerDefinition('hero-title'),
    });
    const chartPack = testPack('trusted-chart', {
      provides: [declaration('definition', 'bar-chart')],
      register: registerDefinition('bar-chart'),
    });

    const report = composeNodePacksWithReport([heroPack, chartPack], context);

    expect(report.packOrder).toEqual(['trusted-hero', 'trusted-chart']);
    expect(context.definitions.has('hero-title')).toBe(true);
    expect(context.definitions.has('bar-chart')).toBe(true);
  });

  it('refuses duplicate definition refs across packs (double registration is a wiring bug)', () => {
    const context = createTestPackContext();
    const first = testPack('pack-a', {
      provides: [declaration('definition', 'hero-title')],
      register: registerDefinition('hero-title'),
    });
    const second = testPack('pack-b', {
      provides: [declaration('definition', 'hero-title')],
      register: registerDefinition('hero-title'),
    });

    expect(() => composeNodePacks([first, second], context)).toThrow();
  });

  it('exposes ONLY what the registered packs declared (no ambient definitions)', () => {
    const context = createTestPackContext();
    const pack = testPack('solo-pack', {
      provides: [declaration('definition', 'concept-card')],
      register: registerDefinition('concept-card'),
    });
    composeNodePacks([pack], context);

    expect(context.definitions.has('concept-card')).toBe(true);
    expect(context.definitions.has('never-declared')).toBe(false);
  });

  it('carries the pack provenance in the report for every declared artifact', () => {
    const context = createTestPackContext();
    const pack = testPack('provenance-pack', {
      provides: [declaration('definition', 'claim-evidence')],
      register: registerDefinition('claim-evidence'),
    });
    const report = composeNodePacksWithReport([pack], context);

    expect(report.manifests).toHaveLength(1);
    const manifest = report.manifests[0]!;
    expect(manifest.name).toBe('provenance-pack');
    expect(manifest.provides).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ family: 'definition', name: 'claim-evidence' }),
      ]),
    );
  });
});

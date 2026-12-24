import { describe, expect, it } from 'vitest';

import {
  ComponentSourceError,
  computeSourceHash,
  computeVariantHash,
  compileComponent,
  GO_IR_CONSUMER_PROFILE,
  NODE_CONSUMER_PROFILE,
  normalizeStyleProfile,
  styleProfileHash,
  validateComponentSource,
} from '../scripts/lib/component-source.js';
import type { StyleProfileShape } from '../scripts/lib/component-source.js';
import { createFakeAssetProvider } from '../src/testing.js';

/**
 * Remediation plan Task 5 (author-time component compiler): the source
 * adapter's identity rules. The hash literals below are pinned by BOTH sides:
 * they were produced by the Go implementation (videoapp.ComputeSourceHash /
 * StyleProfile.Hash / ComputeVariantHash on the same fixed vector), and the
 * TS functions must reproduce them byte for byte — one canonical-JSON rule
 * across languages, or the double-hash validation in the Go compiler adapter
 * refuses every package.
 */

/** The fixed cross-language vector. Keep in sync with compiler_test.go. */
const VECTOR_INPUTS = { lines: 2, title: '春天' };

const VECTOR_CONTEXT = {
  algorithmSetVersion: 'studio-default@4',
  seed: 42,
  assets: { bg: 'video/ws-components/assets/bg-dawn.png' },
  measurements: { safeArea: [64, 64] },
};

const vectorSource = {
  workspaceId: 'ws-components',
  definitionRef: 'hero-title@3',
  kind: 'node',
  inputs: VECTOR_INPUTS,
  context: VECTOR_CONTEXT,
};

const vectorStyle: StyleProfileShape = {
  name: 'midnight',
  version: '1',
  node: { name: 'default', version: '1' },
  visual: {
    background: '#0B1020', text: '#F5F7FF', accent: '#5B8CFF',
    muted: '#6B7280', surface: '#141B33', stroke: '#27314F',
  },
  typography: { family: 'Noto Sans SC', weight: '600', scale: 1.25, lineHeight: 1.4 },
  layout: { safeMargin: 64, gap: 24, blockHeight: 160, small: 24, medium: 40, large: 64 },
  motion: { mood: 'calm', enter: 'fade-rise', exit: 'fade', easing: 'ease-out', durationFrames: 12 },
};

// Pinned by example/internal/video/adapters/tovideo/compiler_test.go via the
// Go implementation on this exact vector.
const VECTOR_SOURCE_HASH = '615e9d032bb0052a31f5c9845523d79bba830a400b53d0d2d39ddf7a5f303785';
const VECTOR_STYLE_HASH = '8ee65b6e76acbadecf964b2f96be5af99fa857e03a50423dc9f8005c5137367e';
const VECTOR_VARIANT_HASH = 'e7503a945a9f2ebd773b351f904195cddcfc43ad587129b49886402e311f0e34';

describe('component source: validation', () => {
  it('accepts a well-formed source document', () => {
    const source = validateComponentSource(vectorSource);
    expect(source.definitionRef).toBe('hero-title@3');
    expect(source.kind).toBe('node');
    expect(source.workspaceId).toBe('ws-components');
  });

  it('rejects a missing definitionRef, an unknown kind and non-object inputs with stable codes', () => {
    expect(() => validateComponentSource({ ...vectorSource, definitionRef: '' }))
      .toThrow(ComponentSourceError);
    try {
      validateComponentSource({ ...vectorSource, definitionRef: '' });
    } catch (error) {
      expect((error as ComponentSourceError).code).toBe('SOURCE_INVALID');
    }
    expect(() => validateComponentSource({ ...vectorSource, kind: 'plugin' })).toThrow(ComponentSourceError);
    expect(() => validateComponentSource({ ...vectorSource, inputs: 'not-an-object' })).toThrow(ComponentSourceError);
    expect(() => validateComponentSource({ ...vectorSource, workspaceId: '' })).toThrow(ComponentSourceError);
    expect(() => validateComponentSource(null)).toThrow(ComponentSourceError);
  });
});

describe('component source: canonical identity (Node canonical rules, Go-pinned)', () => {
  it('reproduces the Go source hash for the fixed vector', () => {
    const source = validateComponentSource(vectorSource);
    expect(computeSourceHash(source)).toBe(VECTOR_SOURCE_HASH);
  });

  it('is invariant under JSON key order', () => {
    const reordered = validateComponentSource({
      ...vectorSource,
      inputs: { title: '春天', lines: 2 },
      context: {
        measurements: { safeArea: [64, 64] },
        assets: { bg: 'video/ws-components/assets/bg-dawn.png' },
        seed: 42,
        algorithmSetVersion: 'studio-default@4',
      },
    });
    expect(computeSourceHash(reordered)).toBe(VECTOR_SOURCE_HASH);
  });

  it('moves when any identity input moves', () => {
    const base = computeSourceHash(validateComponentSource(vectorSource));
    expect(computeSourceHash(validateComponentSource({ ...vectorSource, definitionRef: 'hero-title@4' }))).not.toBe(base);
    expect(computeSourceHash(validateComponentSource({ ...vectorSource, kind: 'free-scene' }))).not.toBe(base);
    expect(computeSourceHash(validateComponentSource({ ...vectorSource, inputs: { ...VECTOR_INPUTS, title: '夏' } }))).not.toBe(base);
    expect(computeSourceHash(validateComponentSource({
      ...vectorSource,
      context: { ...VECTOR_CONTEXT, seed: 43 },
    }))).not.toBe(base);
    expect(computeSourceHash(validateComponentSource({
      ...vectorSource,
      context: { ...VECTOR_CONTEXT, algorithmSetVersion: 'studio-default@5' },
    }))).not.toBe(base);
  });
});

describe('style profile: normalized hash (Go-pinned)', () => {
  it('reproduces the Go style hash for the fixed vector', () => {
    expect(styleProfileHash(normalizeStyleProfile(vectorStyle))).toBe(VECTOR_STYLE_HASH);
  });

  it('fills Go zero values so a partial document hashes like its Go struct', () => {
    const partial = normalizeStyleProfile({
      name: 'midnight',
      version: '1',
      node: { name: 'default', version: '1' },
      visual: { background: '#0B1020', text: '#F5F7FF', accent: '#5B8CFF', muted: '#6B7280', surface: '#141B33', stroke: '#27314F' },
      typography: { family: 'Noto Sans SC', weight: '600', scale: 1.25, lineHeight: 1.4 },
      layout: { safeMargin: 64, gap: 24, blockHeight: 160, small: 24, medium: 40, large: 64 },
      motion: { mood: 'calm', enter: 'fade-rise', exit: 'fade', easing: 'ease-out', durationFrames: 12 },
    });
    expect(partial.typography).toEqual({ family: 'Noto Sans SC', weight: '600', scale: 1.25, lineHeight: 1.4 });
    expect(partial.layout).toEqual({ safeMargin: 64, gap: 24, blockHeight: 160, small: 24, medium: 40, large: 64 });
    expect(styleProfileHash(partial)).toBe(VECTOR_STYLE_HASH);
    expect(partial.motion).not.toHaveProperty('tempo');
  });

  it('refuses non-finite token values (fail closed, like the Go empty-string sentinel)', () => {
    expect(() => normalizeStyleProfile({
      ...vectorStyle,
      typography: { ...vectorStyle.typography, scale: Number.NaN },
    })).toThrow(ComponentSourceError);
    try {
      normalizeStyleProfile({ ...vectorStyle, typography: { ...vectorStyle.typography, scale: Number.NaN } });
    } catch (error) {
      expect((error as ComponentSourceError).code).toBe('STYLE_UNHASHABLE');
    }
  });
});

describe('variant identity: the Go formula pinned across languages', () => {
  it('reproduces the Go variant hash for the fixed vector', () => {
    expect(computeVariantHash({
      sourceHash: VECTOR_SOURCE_HASH,
      styleHash: VECTOR_STYLE_HASH,
      viewport: { width: 1080, height: 1920 },
      fps: 30,
      consumerProfile: NODE_CONSUMER_PROFILE,
    })).toBe(VECTOR_VARIANT_HASH);
  });

  it('moves with viewport, fps, style and consumer profile', () => {
    const base = { sourceHash: VECTOR_SOURCE_HASH, styleHash: VECTOR_STYLE_HASH, fps: 30, consumerProfile: NODE_CONSUMER_PROFILE };
    expect(computeVariantHash({ ...base, viewport: { width: 1080, height: 1920 } })).toBe(VECTOR_VARIANT_HASH);
    expect(computeVariantHash({ ...base, viewport: { width: 720, height: 1280 } })).not.toBe(VECTOR_VARIANT_HASH);
    expect(computeVariantHash({ ...base, viewport: { width: 1080, height: 1920 }, fps: 24 })).not.toBe(VECTOR_VARIANT_HASH);
    expect(computeVariantHash({
      ...base,
      viewport: { width: 1080, height: 1920 },
      styleHash: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
    })).not.toBe(VECTOR_VARIANT_HASH);
    expect(computeVariantHash({
      ...base,
      viewport: { width: 1080, height: 1920 },
      consumerProfile: GO_IR_CONSUMER_PROFILE,
    })).not.toBe(VECTOR_VARIANT_HASH);
  });
});

describe('compileComponent: one source, two styles, no cross-pollution', () => {
  it('recompiles one source into two style variants without mutating the first', async () => {
    const source = validateComponentSource({
      ...vectorSource,
      inputs: { title: 'Agent 创作', subtitle: '组件变体' },
    });
    const inkStyle = normalizeStyleProfile({
      ...vectorStyle,
      name: 'ink',
      version: '1',
      node: { name: 'default', version: '1' },
      visual: { background: 'transparent', text: '#101828', accent: '#FF3D8A', muted: '#667085', surface: '#FFFFFF', stroke: '#D0D5DD' },
    });
    const midnight = normalizeStyleProfile({
      ...vectorStyle,
      node: { name: 'dark-studio', version: 'v1' },
    });

    const snapshot = JSON.parse(JSON.stringify(source));
    const ink = await compileComponent(source, inkStyle, { width: 1080, height: 1920 }, 30);
    const night = await compileComponent(source, midnight, { width: 1080, height: 1920 }, 30);

    expect(night.variantHash).not.toBe(ink.variantHash);
    expect(night.sourceHash).toBe(ink.sourceHash);
    expect(ink.manifest.background).toBe('transparent');
    expect(night.events.enter).toBeDefined();
    expect(ink.manifest.consumerProfile).toBe(NODE_CONSUMER_PROFILE);
    expect(ink.manifest.bundleKey.startsWith('video/ws-components/nodes/')).toBe(true);
    // The first variant's identity is untouched by the second compile.
    expect(ink.review.variantHash).toBe(ink.variantHash);
    expect(source).toEqual(snapshot);
    // Identity is a pure function of (source, style, viewport, fps, profile):
    // recompiling the same inputs reproduces the exact hash.
    const replay = await compileComponent(source, inkStyle, { width: 1080, height: 1920 }, 30);
    expect(replay.variantHash).toBe(ink.variantHash);
    expect(replay.bundleText).toBe(ink.bundleText);
  }, 120_000);

  it("feeds the profile's typography.scale to the compiler as the type scale: a rescale is a new variant, never a re-fit", async () => {
    const source = validateComponentSource({
      ...vectorSource,
      inputs: { title: 'Agent 创作', subtitle: '组件变体' },
    });
    const profile = (scale: number): StyleProfileShape => normalizeStyleProfile({
      ...vectorStyle,
      typography: { ...vectorStyle.typography, scale },
    });
    // hero-title with a title and a subtitle uses the display and body roles:
    // 48 / 24 at the default style's bare sizes.
    const sizesOf = (text: string): number[] => {
      const found = new Set<number>();
      const walk = (value: unknown): void => {
        if (Array.isArray(value)) { value.forEach(walk); return; }
        if (value !== null && typeof value === 'object') {
          const record = value as Record<string, unknown>;
          if (typeof record.fontSize === 'number') found.add(record.fontSize);
          Object.values(record).forEach(walk);
        }
      };
      walk(JSON.parse(text));
      return [...found].sort((a, b) => a - b);
    };

    // An absent scale (the profile's zero value) compiles the bare roles.
    const bare = await compileComponent(source, profile(0), { width: 1080, height: 1920 }, 30);
    expect(sizesOf(bare.bundleText)).toEqual([24, 48]);

    const doubled = await compileComponent(source, profile(2), { width: 1080, height: 1920 }, 30);
    expect(sizesOf(doubled.bundleText)).toEqual([48, 96]);
    expect(doubled.variantHash).not.toBe(bare.variantHash);
    expect(doubled.styleHash).not.toBe(bare.styleHash);
    expect(doubled.sourceHash).toBe(bare.sourceHash);
  }, 120_000);

  it('refuses native sources with the structured Task-10-pending error and never calls the node lane', async () => {
    const source = validateComponentSource({ ...vectorSource, kind: 'native' });
    await expect(compileComponent(source, normalizeStyleProfile(vectorStyle), { width: 1080, height: 1920 }, 30))
      .rejects.toMatchObject({ code: 'LANE_UNSUPPORTED' });
  });

  it('refuses an unregistered definition ref with a stable code', async () => {
    const source = validateComponentSource({ ...vectorSource, definitionRef: 'no-such-component@9' });
    await expect(compileComponent(source, normalizeStyleProfile(vectorStyle), { width: 1080, height: 1920 }, 30))
      .rejects.toMatchObject({ code: 'DEFINITION_NOT_REGISTERED' });
  });

  it('refuses a definition version mismatch explicitly', async () => {
    const source = validateComponentSource({ ...vectorSource, definitionRef: 'hero-title@99' });
    await expect(compileComponent(source, normalizeStyleProfile(vectorStyle), { width: 1080, height: 1920 }, 30))
      .rejects.toMatchObject({ code: 'DEFINITION_NOT_REGISTERED' });
  });
});

describe('compileComponent: capability pre-check', () => {
  it('refuses artifacts that require video-frame-sampling or video-playback with a structured error', async () => {
    // The local-file provider physically cannot produce a video asset
    // (assets-local-svg accepts SVG/PNG/JPEG/WebP and publishes no media
    // metadata), so this test uses the documented test seam to compile a REAL
    // video-capability artifact through video-clip@3 — the exact artifact the
    // Go host's ingest gate would also reject (node_package.go
    // validateNodeCapabilities). The refusal must be explicit and name both
    // capabilities; it must never silently downgrade.
    const source = validateComponentSource({
      ...vectorSource,
      definitionRef: 'video-clip@3',
      inputs: { asset: 'clip' },
    });
    const fakeProvider = createFakeAssetProvider({
      assets: {
        clip: {
          mimeType: 'video/mp4',
          intrinsicSize: { width: 1280, height: 720 },
          media: { durationSeconds: { numerator: 4, denominator: 1 }, hasAudio: false },
        },
      },
    });
    try {
      await compileComponent(source, normalizeStyleProfile(vectorStyle), { width: 1080, height: 1920 }, 30, {
        providers: { assets: fakeProvider },
      });
      expect.fail('expected CAPABILITY_UNSUPPORTED');
    } catch (error) {
      expect(error).toBeInstanceOf(ComponentSourceError);
      const failure = error as ComponentSourceError;
      expect(failure.code).toBe('CAPABILITY_UNSUPPORTED');
      const capabilities = failure.detail.capabilities as string[];
      expect(capabilities).toContain('video-playback');
      expect(capabilities).toContain('video-frame-sampling');
    }
  }, 60_000);
});

describe('compileComponent: free-scene lane', () => {
  it('freezes a sanitized SVG scene into a node-bundle variant', async () => {
    const source = validateComponentSource({
      workspaceId: 'ws-components',
      definitionRef: 'free-scene@1',
      kind: 'free-scene',
      inputs: {
        name: 'scene-badge',
        // viewBox aspect must match the 1080x1920 viewport (90:160 = 0.5625).
        svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 90 160"><rect x="4" y="4" width="82" height="152" rx="8" fill="#dbeafe" stroke="#3e7bfa"/></svg>',
        motion: 'none',
      },
      context: VECTOR_CONTEXT,
    });
    const compiled = await compileComponent(
      source, normalizeStyleProfile(vectorStyle), { width: 1080, height: 1920 }, 30,
    );
    expect(compiled.manifest.nodeId).toBe('scene-badge');
    expect(compiled.artifactKind).toBe('node-bundle');
    expect(compiled.manifest.consumerProfile).toBe(NODE_CONSUMER_PROFILE);
    expect(compiled.review.status).toBe('ok');
  }, 120_000);
});

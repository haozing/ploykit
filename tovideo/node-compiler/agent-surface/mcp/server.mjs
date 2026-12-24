#!/usr/bin/env node
/**
 * Minimal MCP stdio server for semantic-node-compiler v2.
 *
 * Tools:
 *   compile_intent        intent + context (+ optional fake asset definitions) -> CompileResult
 *   validate_artifact     JSON text or object -> artifact/bundle diagnostics
 *   describe_capabilities Algorithm Set version -> semantic catalog + Intent Schema
 *   register_component    ComponentDeclaration@1 -> a definition usable by compile_intent
 *   freeze_scene          a freely drawn SVG -> a sanitized, hashed NodePackage
 *   inspect_scene        a freely drawn SVG -> sanitize only (the pre-flight check)
 *
 * Authoring review lives in the separate `authoring-review` MCP server so this
 * package stays self-contained inside the node-compiler repository.
 *
 * It imports only public dist entry points. Transport is the MCP stdio
 * transport from @modelcontextprotocol/sdk, so it works with any MCP client
 * that can spawn `node mcp/server.mjs`.
 *
 * Free scenes. `freeze_scene` is the escape hatch for what the declarative
 * vocabulary cannot draw: the AI produces SVG itself, and the engine freezes
 * it at compile time — sanitized to static vector, canonicalized, hashed —
 * into a NodePackage that renders as one image and executes nothing.
 * `inspect_scene` is the pre-flight check: sanitize only, no freeze.
 * Both entries are optional sibling packages, imported by file path like a
 * pack (see ./free-scene-loader.mjs): freeze_scene needs `free-scene`,
 * inspect_scene needs only `free-scene-sanitize`. When one is not built the
 * tool that needs it answers `FREE_SCENE_UNAVAILABLE`; the server still
 * starts and every other tool works.
 *
 * Packs. Without `TOVIDEO_PACK_MANIFEST` the world holds only the four
 * built-in definitions, and `describe_capabilities` says so with
 * `packsLoaded: false`. With it, every pack in the manifest is imported and
 * composed into ONE Algorithm Set (see ./world.mjs); the same composed set is
 * used by `compile_intent` and `describe_capabilities`. Load failures are
 * reported on stderr and in the tool response as `packLoadError`; they are
 * never silent.
 *
 * Declarative components. `register_component` turns a declaration into an
 * ordinary `NodeDefinition` (through `node-pack-sdk`) and adds it to this
 * process's session. Every world then contains: the composed packs (if any)
 * plus every component registered in the session.
 *
 * Logging goes to stderr only: stdout is the MCP stdio transport.
 */

import { dirname, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

import { Server } from '@modelcontextprotocol/sdk/server/index.js';
import { StdioServerTransport } from '@modelcontextprotocol/sdk/server/stdio.js';
import { CallToolRequestSchema, ListToolsRequestSchema } from '@modelcontextprotocol/sdk/types.js';

import {
  artifactHash,
  bundleHash,
  validateArtifact,
  validateBundle,
} from '../../dist/artifacts.js';
import { createFakeAssetProvider } from '../../dist/testing.js';
import { intentSchemaForCatalog } from '../generate-schema.mjs';
import {
  MEASUREMENT_PROFILE,
  MEASUREMENT_PROFILE_FALLBACK,
  createCanonicalMeasurementProvider,
  measurementProfileLabel,
} from './measurement-profile.mjs';
import {
  PackLoadError,
  buildCompiler,
  createAlgorithmSets,
  defaultAlgorithmSetVersion,
  loadPackSet,
  resolveManifestPath,
} from './world.mjs';
import { createSession, declarationSchema } from './session.mjs';
import { createFreeSceneLoader, FREE_SCENE_UNAVAILABLE } from './free-scene-loader.mjs';
import { measureScene, measureSceneArguments } from './measure-scene.mjs';
import { argumentProblem } from './arguments.mjs';

const SERVER_INFO = { name: 'semantic-node-compiler', version: '0.1.0' };
const here = dirname(fileURLToPath(import.meta.url));
/** Repository root: agent-surface/mcp -> agent-surface -> node-compiler -> root. */
const REPO_ROOT = resolve(here, '..', '..', '..');

// stderr only: stdout is the MCP stdio transport.
console.error(
  `[mcp] measurement: ${measurementProfileLabel()}`
  + (MEASUREMENT_PROFILE_FALLBACK ? ` (configured ${MEASUREMENT_PROFILE}, degraded)` : ''),
);

/**
 * Optional pack discovery, resolved once at start-up. `packLoadError` is a
 * stable, JSON-safe description kept for every tool response that depends on
 * the world; `null` means packs are either loaded or not requested.
 */
async function discoverPacks() {
  const manifestPath = resolveManifestPath(process.env.TOVIDEO_PACK_MANIFEST);
  if (manifestPath === undefined) {
    return { packSet: null, packsLoaded: false, packLoadError: null, manifestPath: null };
  }
  try {
    const packSet = await loadPackSet(manifestPath, REPO_ROOT);
    console.error(
      `[mcp] packs: ${packSet.packNames.length} loaded from ${manifestPath} `
      + `(Algorithm Set ${packSet.algorithmSetVersion})`,
    );
    return { packSet, packsLoaded: true, packLoadError: null, manifestPath };
  } catch (error) {
    const code = error instanceof PackLoadError ? error.code : 'PACK_LOAD_FAILED';
    const message = error instanceof Error ? error.message : String(error);
    const pack = error instanceof PackLoadError ? error.pack : null;
    // Loud on purpose: the Agent's vocabulary is smaller than it looks.
    console.error(`[mcp] packs: FAILED to load ${manifestPath} (${code}): ${message}`);
    console.error('[mcp] packs: the world holds only the built-in definitions; tool responses carry packLoadError.');
    return {
      packSet: null,
      packsLoaded: false,
      packLoadError: { code, message, ...(pack !== null ? { pack } : {}), manifestPath },
      manifestPath,
    };
  }
}

const discovery = await discoverPacks();
const packSet = discovery.packSet;
const defaultSet = defaultAlgorithmSetVersion(packSet);
const session = createSession(REPO_ROOT);
/** The freeze entry, imported on first use; see ./free-scene-loader.mjs. */
const loadFreeScene = createFreeSceneLoader(REPO_ROOT);

/**
 * One compiler for the current vocabulary. `createNodeCompiler` seals its
 * registries, so this is rebuilt whenever the session gains a component.
 */
function compilerFor(assets, strictTotality) {
  return buildCompiler(
    packSet,
    session.definitions(),
    {
      assets: createFakeAssetProvider({ assets }),
      measurements: createCanonicalMeasurementProvider(),
    },
    strictTotality === undefined ? undefined : { strictTotality },
  );
}

/** The pack summary published by `describe_capabilities`. */
function packsSummary() {
  if (packSet === null) return [];
  return packSet.rows.map((row) => ({
    name: row.manifestName,
    version: row.manifestVersion,
    definitions: [...row.definitions],
  }));
}

const compileIntentTool = {
  name: 'compile_intent',
  description:
    'Compile a v5 NodeIntent into a Node Artifact. Assets use the deterministic fake provider; '
    + 'text is measured with the canonical measurement profile (resvg ink metrics + OS system fonts '
    + 'by default; start the server with TOVIDEO_MEASUREMENT=fake for synthetic metrics). '
    + 'Returns ok, stable diagnostics, and an artifact summary. Set includeArtifact=true to also '
    + 'return the full artifact JSON. Image intents need an `assets` map with mimeType and '
    + 'intrinsicSize; without it the compiler reports ASSET_UNAVAILABLE. '
    + 'The usable `definition` names are the ones describe_capabilities lists for the context\'s '
    + 'algorithmSetVersion: built-ins, loaded packs (when packsLoaded is true), and components '
    + 'registered in this session with register_component.',
  inputSchema: {
    type: 'object',
    additionalProperties: false,
    required: ['intent', 'context'],
    properties: {
      intent: {
        type: 'object',
        description: 'The v5 NodeIntent (see intent.schema.json).',
      },
      context: {
        type: 'object',
        description: 'Node Context: {viewport:{width,height}, frameRate:{numerator,denominator}, styleRef:{name,version}, algorithmSetVersion, seed, assetSnapshotRef?}.',
        additionalProperties: true,
      },
      assets: {
        type: 'object',
        description: 'Fake asset definitions keyed by logical asset id, e.g. {"chart.png":{"mimeType":"image/png","intrinsicSize":{"width":640,"height":360}}}.',
        additionalProperties: {
          type: 'object',
          additionalProperties: false,
          required: ['mimeType'],
          properties: {
            mimeType: { type: 'string' },
            intrinsicSize: {
              type: 'object',
              additionalProperties: false,
              required: ['width', 'height'],
              properties: {
                width: { type: 'number', exclusiveMinimum: 0 },
                height: { type: 'number', exclusiveMinimum: 0 },
              },
            },
            fail: { type: 'boolean' },
          },
        },
      },
      includeArtifact: {
        type: 'boolean',
        description: 'Include the full NodeArtifact JSON in the result. Default false.',
      },
    },
  },
};

const validateArtifactTool = {
  name: 'validate_artifact',
  description:
    'Validate a serialized NodeArtifact (or recursive ArtifactBundle) against the strict v2 ABI. '
    + 'Accepts either `text` (JSON string) or `artifact` (already-parsed object). Returns stable '
    + 'ARTIFACT_* diagnostics and the content hash when validation succeeds.',
  inputSchema: {
    type: 'object',
    additionalProperties: false,
    properties: {
      text: { type: 'string', description: 'Artifact or bundle JSON text.' },
      artifact: { type: 'object', description: 'Already-parsed artifact or bundle object.' },
      bundle: { type: 'boolean', description: 'Validate as an ArtifactBundle instead of a leaf artifact.' },
    },
  },
};

const describeCapabilitiesTool = {
  name: 'describe_capabilities',
  description:
    'Describe the semantic capability catalog selected by one Algorithm Set, together with the '
    + 'matching Intent Schema. The catalog publishes the motion presets, relation kinds, size/'
    + 'placement words, style names and Node Definitions the compiler accepts for that set. '
    + 'Call this before writing an intent when you need the current vocabulary. '
    + 'The response also reports `packsLoaded` and `packs`: when packsLoaded is false the catalog '
    + 'holds only the built-in definitions and is NOT the full production vocabulary; start the '
    + 'server with TOVIDEO_PACK_MANIFEST to load packs. `sessionComponents` lists the components '
    + 'registered in this session with register_component.',
  inputSchema: {
    type: 'object',
    additionalProperties: false,
    properties: {
      algorithmSetVersion: {
        type: 'string',
        minLength: 1,
        description: 'The Algorithm Set to describe. Omit for the server default: the composed set '
          + 'that contains every loaded pack when packs are loaded, otherwise "studio-default@4". '
          + 'The response returns the version it described.',
      },
    },
  },
};

const registerComponentTool = {
  name: 'register_component',
  // Not part of the published schema. The declaration is checked by the
  // compiler, which reports with stable codes at an exact path
  // (DECLARATION_STYLE_KEY_FORBIDDEN, DECLARATION_BUDGET_EXCEEDED, ...); the
  // server checks only that the argument is present and is an object.
  opaquePayloads: ['declaration'],
  description:
    'Register a declarative component (ComponentDeclaration@1: pure JSON data) in this session. '
    + 'The declaration becomes an ordinary Node Definition, so every compiler gate still applies. '
    + 'After success, compile_intent accepts `definition: <name>`. The template may place only '
    + 'Intent v5 primitives (rect, ellipse, text, path, image, video, shape) with closed tokens; '
    + 'no style keys beyond fill/radius/textStyle/align/fit, no arithmetic and no code. Frame '
    + 'lengths are integers or "vw"/"vh" plus an optional integer offset; text is a literal, '
    + '"$inputs.<key>" or "$inputs.<key> ?? \\"\\"". A motion preset must be one the Algorithm Set '
    + 'selects. The name must not collide with an existing definition (nothing is overridden); '
    + 'registering the identical declaration again is idempotent. Registration lasts for this '
    + 'server process only; use unregister_component or reset_session to remove it.',
  inputSchema: {
    type: 'object',
    additionalProperties: false,
    required: ['declaration'],
    properties: {
      declaration: declarationSchema(),
      algorithmSetVersion: {
        type: 'string',
        minLength: 1,
        description: 'Algorithm Set whose motion presets the declaration may use. Omit for the server default.',
      },
    },
  },
};

const unregisterComponentTool = {
  name: 'unregister_component',
  description:
    'Remove one component registered in this session with register_component, freeing its name '
    + 'for a different declaration. Built-in and pack definitions cannot be removed.',
  inputSchema: {
    type: 'object',
    additionalProperties: false,
    required: ['name'],
    properties: {
      name: { type: 'string', minLength: 1, description: 'Session component name to remove.' },
    },
  },
};

const resetSessionTool = {
  name: 'reset_session',
  description:
    'Remove every component registered in this session with register_component. '
    + 'Built-in and pack definitions are unaffected.',
  inputSchema: {
    type: 'object',
    additionalProperties: false,
    properties: {},
  },
};

const SCENE_ARGUMENTS = {
  svg: {
    type: 'string',
    minLength: 1,
    description: 'The SVG source text. Root must be <svg> with a viewBox.',
  },
  name: {
    type: 'string',
    pattern: '^[a-z][a-z0-9-]{0,39}$',
    description: 'Scene name, used as the node id. Lowercase letters, digits and "-".',
  },
  viewport: {
    type: 'object',
    additionalProperties: false,
    required: ['width', 'height'],
    properties: {
      width: { type: 'number', exclusiveMinimum: 0 },
      height: { type: 'number', exclusiveMinimum: 0 },
    },
    description: 'The scene viewport. Its aspect ratio must match the viewBox.',
  },
  frameCount: { type: 'integer', minimum: 1, description: 'Frames in the package. Default 90.' },
  frameRate: {
    type: 'object',
    additionalProperties: false,
    required: ['numerator', 'denominator'],
    properties: {
      numerator: { type: 'integer', minimum: 1 },
      denominator: { type: 'integer', minimum: 1 },
    },
    description: 'Default 30/1.',
  },
  motion: {
    type: 'string',
    enum: ['none', 'push-in', 'fade-in', 'bounce-soft', 'bounce-strong', 'pulse', 'flash'],
    description: 'Engine-applied motion. Default "none". The SVG itself must be static.',
  },
  // freefilm P0-2: the freeze entry has always accepted `workspace` and
  // derives the manifest/bundle keys from it, but this schema omitted it with
  // additionalProperties:false — every package came out keyed for the
  // default workspace and the host rejected the upload with
  // E_VIDEO_NODE_PACKAGE_INVALID (cross-workspace keys). Expose it so the
  // caller can pass the workspace the upload will be ingested under.
  workspace: {
    type: 'string',
    pattern: '^[a-z0-9][a-z0-9_-]*$',
    description:
      'Workspace id the package keys (manifestKey/bundleKey: video/<workspace>/nodes/<hash>.…) '
      + 'are derived for. Pass the workspace you will upload to; the host rejects keys derived '
      + 'for a different workspace. Default "ws-demo" exists for local play only.',
  },
  // SHAPE only. Whether `beat` fits the motion, the frame rate and
  // frameCount (whole frames per beat, whole beats in the package) is the
  // freeze entry's to decide: it answers with FREE_SCENE_BEAT_* codes, and
  // restating its rules here would turn a coded refusal into schema prose.
  beat: {
    type: 'object',
    additionalProperties: false,
    required: ['bpm'],
    properties: {
      bpm: { type: 'number', exclusiveMinimum: 0, maximum: 1000 },
    },
    description: 'Beats per minute. Required by the loop motions; refused with any other motion.',
  },
};

const freezeSceneTool = {
  name: 'freeze_scene',
  description:
    'Freeze a freely drawn SVG into a NodePackage. For what the declarative vocabulary cannot '
    + 'express (free paths, gradients, glow, hand-drawn characters). The SVG is sanitized to '
    + 'static vector — scripts, foreignObject, <use>, <image>, animation elements, style, event '
    + 'handlers and every external reference are rejected — canonicalized, and hashed; that '
    + 'hash is the asset identity. At render time the scene is one image and executes nothing. '
    + 'Returns ok with assetHash, the package texts and the SVG bytes to upload, or every '
    + 'rejection with a line/column. Use inspect_scene to check a drawing without freezing it. '
    + 'Motion: "push-in" and "fade-in" are ENTRANCE animations — they play once at the start and '
    + 'then hold. "bounce-soft", "bounce-strong", "pulse" and "flash" are beat-locked LOOPS — they '
    + 'repeat for the whole duration and need `beat.bpm`; `beat` with any other motion is refused '
    + '(FREE_SCENE_BEAT_UNUSED), a loop without it too (FREE_SCENE_BEAT_REQUIRED). The beat grid is '
    + 'in frames, so bpm must give a whole number of frames per beat (framesPerBeat = 60 x fps / bpm) '
    + 'and frameCount must be a whole number of beats; breaking either is refused with '
    + 'FREE_SCENE_BEAT_NOT_ON_GRID. At 30 fps the grid rules out 128 bpm (14.0625 frames per beat) and '
    + 'admits e.g. 30, 40, 45, 50, 60, 72, 75, 90, 100, 120, 150, 180, 200. The default frameCount '
    + '(90) is a whole number of beats only for some of them (40, 60, 100, 120, 180, 200 bpm): at '
    + '150 bpm pass frameCount 96, 120 or 60. On success the result repeats scene.beat '
    + '({bpm, framesPerBeat, beats}) at the top level. Every beat rule is enforced by the freeze '
    + 'entry, which reports it with its own FREE_SCENE_BEAT_* code.',
  inputSchema: {
    type: 'object',
    // name and viewport are required on purpose: the freeze entry has no
    // sound default for either (the viewport's aspect ratio must match the
    // viewBox, and a wrong default would freeze a scene that letterboxes).
    // Declaring them here means a client is told by the schema, not by a
    // rejection after a request that validated.
    additionalProperties: false,
    required: ['svg', 'name', 'viewport'],
    properties: SCENE_ARGUMENTS,
  },
};

const inspectSceneTool = {
  name: 'inspect_scene',
  description:
    'Sanitize a freely drawn SVG without freezing it: the pre-flight check. Returns ok with '
    + 'the canonical hash and stats (elements, paths, bytes), or every rejection with a line '
    + 'and column. A drawing that passes here passes freeze_scene.',
  inputSchema: {
    type: 'object',
    additionalProperties: false,
    required: ['svg'],
    properties: {
      svg: SCENE_ARGUMENTS.svg,
    },
  },
};

const measureSceneTool = {
  name: 'measure_scene',
  description:
    'Where a freely drawn SVG actually PAINTS on its canvas: the box of everything that has '
    + 'ink on it, in pixels of the viewport it will be frozen with. For drawings used as '
    + 'PARTS. freeze_scene answers with the canvas, not the drawing — a small character on a '
    + '1280x540 canvas becomes a 1280x540 package with the character in a corner, and the '
    + 'host places a node at its package\'s full size, so such parts all overlap. Returns ok '
    + 'with ink {x, y, width, height} (where the paint is), margin (empty space on each side), '
    + 'coverage, suggestedViewBox (in the drawing\'s own units: the ink plus 6 px on every '
    + 'side — the viewBox to crop a STILL part to; an offer only, cropping is your decision), '
    + 'safeMargin, maxBlur and reliable. It decides nothing: how to crop and where to '
    + 'place are yours. Sanitizes first, so a drawing refused here is refused by '
    + 'freeze_scene too. Empty drawings answer empty: true. '
    + 'WHY THE SUGGESTION IS NOT THE INK ITSELF: cropping a drawing flush to its ink box '
    + 'changed one of four glowing drawings in Chrome (45 px, 11 of them on the crop\'s own '
    + 'border); with 6 px of margin all four were pixel-identical to the uncropped drawing. '
    + 'HOW FAR TO TRUST IT (measured against the production renderer, Chrome): shapes, '
    + 'strokes and faint fills are exact to the pixel; blur up to about 10 px is within 2 px; '
    + 'with a wider blur reliable is false and the box Chrome paints is 20–64 px SMALLER than '
    + 'reported (the note repeats this), and the suggestion already has that room in it. '
    + 'A part that LOOPS needs more than the suggestion: the loop moves the whole image and '
    + 'whatever leaves its viewport is cut off — add the loop\'s travel on every side '
    + '(12 px for bounce-soft, 24 for bounce-strong, about 3% of the height for pulse).',
  inputSchema: {
    type: 'object',
    additionalProperties: false,
    required: ['svg'],
    properties: measureSceneArguments,
  },
};

function jsonText(value) {
  return { content: [{ type: 'text', text: JSON.stringify(value, null, 2) }] };
}

/** Stable code for a thrown tool error: a known shaped code, or a generic one. */
function stableToolErrorCode(error) {
  const code = error !== null && typeof error === 'object' && typeof error.code === 'string'
    ? error.code
    : undefined;
  return code !== undefined && /^[A-Z][A-Z0-9_]*$/u.test(code) ? code : 'TOOL_HANDLER_FAILED';
}

/**
 * Client-facing error text: first line only, repo and absolute paths redacted,
 * bounded length. Stacks stay on the server's stderr.
 */
function sanitizeErrorText(error) {
  const raw = error instanceof Error ? error.message : String(error);
  const firstLine = raw.split(/\r?\n/u)[0] ?? '';
  return firstLine
    .replaceAll(REPO_ROOT, '<repo>')
    .replace(/[A-Za-z]:[\\/][^\s"'`):,]+/gu, '<path>')
    .replace(/file:\/\/[^\s"'`]+/gu, '<path>')
    .replace(/\s+/gu, ' ')
    .trim()
    .slice(0, 300);
}

function artifactSummary(result) {
  const artifact = result.artifact;
  return {
    ok: true,
    nodeId: artifact.nodeId,
    protocolVersion: artifact.protocolVersion,
    frameCount: artifact.temporal.frameCount,
    frameRate: artifact.temporal.frameRate,
    elements: artifact.scene.elements.map((element) => ({
      id: element.id,
      kind: element.kind,
      role: element.role,
      frame: element.frame,
      contentType: element.content?.type ?? null,
    })),
    relations: artifact.scene.relations.map((relation) => ({
      id: relation.id,
      from: relation.from,
      to: relation.to,
      length: relation.length,
      points: relation.path.points.length,
    })),
    instances: artifact.scene.instances.map((instance) => ({
      id: instance.id,
      definition: instance.definition,
      frame: instance.frame,
      boundaryHash: instance.boundaryHash,
    })),
    windows: artifact.temporal.windows,
    instants: artifact.temporal.instants,
    motionTracks: artifact.motion.tracks.map((track) => ({ target: track.target, keys: track.keys.length })),
    boundary: artifact.boundary,
    assets: artifact.assets,
    requirements: artifact.requirements,
    style: artifact.scene.style,
    provenance: artifact.provenance,
    diagnostics: artifact.diagnostics,
    children: result.children.map((child) => ({
      nodeId: child.artifact.nodeId,
      elements: child.artifact.scene.elements.length,
      instances: child.artifact.scene.instances.length,
      frameCount: child.artifact.temporal.frameCount,
    })),
  };
}

async function handleCompileIntent(args) {
  if (args === null || typeof args !== 'object') throw new Error('arguments must be an object');
  if (args.intent === undefined) throw new Error('missing required argument: intent');
  if (args.context === undefined) throw new Error('missing required argument: context');

  // The agent surface is an AI path: degraded geometry must fail closed
  // instead of publishing an artifact with a silent compromise. Text
  // truncation is already fatal through the refinement pass; this switch
  // also promotes the remaining strict blockers (measurement convergence,
  // child-outside-container, motion envelope) to errors.
  const requestedSet = args.context !== null && typeof args.context === 'object'
    && typeof args.context.algorithmSetVersion === 'string'
    ? args.context.algorithmSetVersion
    : defaultSet;
  let compiler;
  try {
    compiler = compilerFor(args.assets ?? {}, true);
  } catch (error) {
    const diagnostic = {
      code: stableToolErrorCode(error),
      phase: 'definition',
      severity: 'error',
      path: '$',
      message: sanitizeErrorText(error),
    };
    return { ok: false, errors: [diagnostic], diagnostics: [diagnostic], ...worldStatus(requestedSet) };
  }

  const result = await compiler.compile(args.intent, args.context);
  if (!result.ok) {
    return {
      ok: false,
      errors: result.errors,
      diagnostics: result.diagnostics,
      ...worldStatus(requestedSet),
    };
  }
  const summary = artifactSummary(result);
  const withSet = { ...summary, algorithmSetVersion: result.artifact.provenance.algorithmSetVersion };
  if (args.includeArtifact === true) {
    return { ...withSet, artifact: result.artifact, artifactHash: artifactHash(result.artifact) };
  }
  return withSet;
}

/**
 * The part of the world state a tool response carries so an Agent can tell a
 * vocabulary problem from a compile problem.
 */
function worldStatus(algorithmSetVersion = defaultSet) {
  return {
    algorithmSetVersion,
    packsLoaded: discovery.packsLoaded,
    ...(discovery.packLoadError !== null ? { packLoadError: discovery.packLoadError } : {}),
  };
}

async function handleDescribeCapabilities(args) {
  if (args === null || typeof args !== 'object') throw new Error('arguments must be an object');
  const version = args.algorithmSetVersion === undefined
    ? defaultSet
    : args.algorithmSetVersion;
  if (typeof version !== 'string' || version.length === 0) {
    throw new Error('algorithmSetVersion must be a non-empty string when given');
  }

  try {
    const compiler = compilerFor({}, undefined);
    const catalog = compiler.describeCapabilities(version);
    const intentSchema = await intentSchemaForCatalog(catalog);
    return {
      ok: true,
      algorithmSetVersion: catalog.algorithmSetVersion,
      catalog,
      intentSchema,
      /** True only when every pack in the manifest was composed into this set. */
      packsLoaded: discovery.packsLoaded,
      /** Every pack with the definitions it provides; empty when none are loaded. */
      packs: packsSummary(),
      /** Components registered in this session with register_component. */
      sessionComponents: session.summary(),
      /** The set compile_intent should name; omit it nowhere: contexts require it. */
      defaultAlgorithmSetVersion: defaultSet,
      ...(discovery.packLoadError !== null ? { packLoadError: discovery.packLoadError } : {}),
    };
  } catch (error) {
    return {
      ok: false,
      error: {
        code: stableToolErrorCode(error),
        message: sanitizeErrorText(error),
      },
      ...worldStatus(version),
    };
  }
}

/**
 * Names the built-ins and packs provide. Computed once at start-up from the
 * composed world; session components are added on top by the caller.
 *
 * The check is made by NAME, here and not in core: core keys definitions by
 * `name@version` and resolves a bare name to the latest registration, so a
 * declaration named like a built-in would otherwise silently shadow it.
 */
function baseDefinitionNames() {
  const catalog = compilerFor({}, undefined).describeCapabilities(defaultSet);
  const names = new Set();
  for (const entry of catalog.entries) {
    if (entry.family === 'definition') names.add(entry.name);
  }
  return names;
}

const baseNames = baseDefinitionNames();
const algorithmSets = createAlgorithmSets(packSet);

async function handleRegisterComponent(args) {
  if (args === null || typeof args !== 'object') throw new Error('arguments must be an object');
  if (args.declaration === undefined) throw new Error('missing required argument: declaration');

  const version = args.algorithmSetVersion === undefined ? defaultSet : args.algorithmSetVersion;
  if (typeof version !== 'string' || version.length === 0) {
    throw new Error('algorithmSetVersion must be a non-empty string when given');
  }

  // A name core already uses, or one a session component already holds, is taken.
  const existing = new Set(baseNames);
  for (const entry of session.summary()) existing.add(entry.name);

  const outcome = await session.register(
    args.declaration,
    existing,
    (requested) => algorithmSets.getSet(requested),
    version,
  );
  // `diagnostics` is the stable list a client reads; `errors` is the same list
  // and is not repeated here.
  const { errors: _errors, ...rest } = outcome;
  return { ...rest, ...worldStatus(version) };
}

function handleUnregisterComponent(args) {
  if (args === null || typeof args !== 'object') throw new Error('arguments must be an object');
  if (typeof args.name !== 'string' || args.name.length === 0) {
    throw new Error('missing required argument: name');
  }
  return { ...session.unregister(args.name), ...worldStatus() };
}

function handleResetSession(args) {
  if (args === null || typeof args !== 'object') throw new Error('arguments must be an object');
  return { ...session.reset(), ...worldStatus() };
}

function normalizeJsonInput(args) {
  if (args === null || typeof args !== 'object') throw new Error('arguments must be an object');
  if (args.text !== undefined) {
    if (typeof args.text !== 'string') throw new Error('`text` must be a string');
    try {
      return { value: JSON.parse(args.text) };
    } catch (error) {
      return {
        value: undefined,
        parseFailure: {
          code: 'ARTIFACT_INVALID_JSON',
          phase: 'boundary',
          severity: 'error',
          path: '$',
          message: `Artifact text is not valid JSON: ${error.message}`,
        },
      };
    }
  }
  if (args.artifact !== undefined) return { value: args.artifact };
  throw new Error('provide either `text` (JSON string) or `artifact` (object)');
}

/** The stable shape both free-scene tools return when the entry is not built. */
function freeSceneUnavailable(error) {
  return {
    ok: false,
    errors: [{
      code: FREE_SCENE_UNAVAILABLE,
      message: `${error.message}. freeze_scene and inspect_scene need it; the other tools are unaffected.`,
    }],
  };
}

function checkSceneArguments(args) {
  if (args === null || typeof args !== 'object') throw new Error('arguments must be an object');
  if (typeof args.svg !== 'string') throw new Error('missing required argument: svg');
}

/**
 * Freezes a freely drawn SVG. The heavy lifting is the freeze entry's; this
 * only shapes the call and the response. The canonical SVG is echoed on
 * purpose: those are the bytes to upload, and the asset hash is repeated at
 * the top level so a client can read it without digging.
 */
async function handleFreezeScene(args) {
  checkSceneArguments(args);
  const loaded = await loadFreeScene.freeze();
  if (!loaded.ok) return freeSceneUnavailable(loaded.error);
  // `beat` rides in `rest` like svg/name/frameCount/motion/workspace. It is
  // named here so that it cannot be dropped by a later refactor of this
  // destructuring, and forwarded UNCHECKED: its fit to the motion, the frame
  // rate and frameCount is the freeze entry's to judge (FREE_SCENE_BEAT_*).
  const { viewport, frameRate, beat, ...rest } = args;
  const result = await loaded.module.freezeScene({
    ...rest,
    ...(beat === undefined ? {} : { beat }),
    ...(viewport === undefined ? {} : { viewport }),
    ...(frameRate === undefined ? {} : { frameRate }),
  });
  // A refusal is returned as it came: every `errors[].code` is the entry's.
  if (!result.ok) return { ...result, ...worldStatus() };
  return {
    ...result,
    assetHash: result.scene.assetHash,
    // Repeated at the top level like assetHash, so a client reads the beat
    // the scene was frozen with without digging into `scene`. Present only
    // when the entry reports one.
    ...(result.scene.beat === undefined ? {} : { beat: result.scene.beat }),
    ...worldStatus(),
  };
}

/**
 * Sanitize only: the pre-flight check for a drawing. It uses the sanitizer
 * directly (not the freeze entry), so it works before free-scene is built.
 */
async function handleInspectScene(args) {
  checkSceneArguments(args);
  const loaded = await loadFreeScene.sanitize();
  if (!loaded.ok) return freeSceneUnavailable(loaded.error);
  const result = loaded.module.sanitizeSvg(args.svg);
  if (!result.ok) return { ...result, ...worldStatus() };
  return {
    ok: true,
    hash: result.hash,
    stats: result.stats,
    ...worldStatus(),
  };
}

/**
 * Measures where a drawing paints. The measuring itself is measure-scene.mjs's;
 * this only shapes the call: the sanitizer is the same one inspect_scene and
 * freeze_scene use, so the three tools agree on what a drawing is.
 */
async function handleMeasureScene(args) {
  checkSceneArguments(args);
  const loaded = await loadFreeScene.sanitize();
  if (!loaded.ok) return freeSceneUnavailable(loaded.error);
  return measureScene(args, loaded.module.sanitizeSvg);
}

function handleValidateArtifact(args) {
  const input = normalizeJsonInput(args);
  if (input.parseFailure !== undefined) {
    return { ok: false, diagnostics: [input.parseFailure] };
  }
  const bundle = args.bundle === true;
  const diagnostics = bundle ? validateBundle(input.value) : validateArtifact(input.value);
  const ok = !diagnostics.some((item) => item.severity === 'error');
  return {
    ok,
    kind: bundle ? 'bundle' : 'artifact',
    ...(ok ? { hash: bundle ? bundleHash(input.value) : artifactHash(input.value) } : {}),
    diagnostics,
  };
}

const server = new Server(SERVER_INFO, { capabilities: { tools: {} } });

/** Every tool, by name. The dispatch and the argument check both read this. */
const TOOLS = new Map([
  ['compile_intent', { tool: compileIntentTool, handle: (args) => handleCompileIntent(args) }],
  ['validate_artifact', { tool: validateArtifactTool, handle: (args) => handleValidateArtifact(args) }],
  ['describe_capabilities', { tool: describeCapabilitiesTool, handle: (args) => handleDescribeCapabilities(args) }],
  ['register_component', { tool: registerComponentTool, handle: (args) => handleRegisterComponent(args) }],
  ['unregister_component', { tool: unregisterComponentTool, handle: (args) => handleUnregisterComponent(args) }],
  ['reset_session', { tool: resetSessionTool, handle: (args) => handleResetSession(args) }],
  ['freeze_scene', { tool: freezeSceneTool, handle: (args) => handleFreezeScene(args) }],
  ['inspect_scene', { tool: inspectSceneTool, handle: (args) => handleInspectScene(args) }],
  ['measure_scene', { tool: measureSceneTool, handle: (args) => handleMeasureScene(args) }],
]);
const TOOL_NAMES = [...TOOLS.keys()].join(', ');

server.setRequestHandler(ListToolsRequestSchema, async () => ({
  tools: [...TOOLS.values()].map((entry) => entry.tool),
}));

server.setRequestHandler(CallToolRequestSchema, async (request) => {
  const { name, arguments: args } = request.params;
  const entry = TOOLS.get(name);
  if (entry === undefined) {
    return {
      content: [{ type: 'text', text: `Unknown tool "${name}". Available: ${TOOL_NAMES}.` }],
      isError: true,
    };
  }
  // Before the handler runs: the SDK does not check arguments against the
  // tool's schema, so an unknown or misnamed key would be ignored silently
  // and the tool would answer for a call that was never made.
  const problem = argumentProblem(entry.tool, args);
  if (problem !== null) {
    return { content: [{ type: 'text', text: problem }], isError: true };
  }
  try {
    return jsonText(await entry.handle(args));
  } catch (error) {
    // Full detail (including stacks and local paths) stays on the server's
    // stderr; the client gets a stable code and a redacted message.
    console.error(`[mcp] tool "${name}" failed:`, error instanceof Error ? error.stack ?? error.message : String(error));
    return {
      ...jsonText({
        ok: false,
        error: {
          code: stableToolErrorCode(error),
          message: sanitizeErrorText(error),
        },
      }),
      isError: true,
    };
  }
});

const transport = new StdioServerTransport();
await server.connect(transport);

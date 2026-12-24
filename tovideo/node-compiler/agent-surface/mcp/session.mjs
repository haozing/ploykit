/**
 * Session-scoped declarative components for the MCP agent surface.
 *
 * A session holds the `NodeDefinition` objects compiled from the declarations
 * registered during this process's lifetime. Every world the server builds
 * contains the composed packs (if any) plus all of these, so a component
 * registered with `register_component` is usable by the next `compile_intent`.
 *
 * The declaration -> definition conversion is `compileComponentDeclaration`
 * from `node-pack-sdk`. It is imported by file path (this package declares no
 * dependency on the SDK) and only when `register_component` is first called.
 */

import { dirname, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const HERE = dirname(fileURLToPath(import.meta.url));
/** This file lives in node-compiler/agent-surface/mcp. */
const CORE_ALGORITHMS_PATH = resolve(HERE, '..', '..', 'dist', 'algorithms.js');

/** Stable codes for the session-level refusals (not declaration diagnostics). */
export const SESSION_ERROR_CODES = Object.freeze([
  /** A name already names a definition (built-in, pack or another session component). */
  'DEFINITION_NAME_TAKEN',
  /** The declaration interpreter could not be loaded. */
  'DECLARATION_SDK_UNAVAILABLE',
  /** The caller asked for an Algorithm Set this server does not hold. */
  'ALGORITHM_SET_NOT_FOUND',
  /** A world could not be built (pack composition failed on rebuild). */
  'WORLD_BUILD_FAILED',
  /** The compiled definition was refused by the core registry (never committed). */
  'DEFINITION_REGISTRATION_FAILED',
  /** unregister_component named a component this session does not hold. */
  'SESSION_COMPONENT_NOT_FOUND',
]);

const DECLARATION_SDK_ENTRY = ['node-pack-sdk', 'dist', 'index.js'];
const DECLARATION_SDK_EXPORTS = ['compileComponentDeclaration', 'declarationHash', 'DECLARATION_SPEC_VERSION'];

function messageOf(error) {
  return error instanceof Error ? error.message : String(error);
}

/** Describes ComponentDeclaration@1 for the tool's input schema. */
export function declarationSchema() {
  const length = {
    description: 'An integer (node-local px), or "vw"/"vh" optionally followed by "+<integer>" or "-<integer>", e.g. "vw-48".',
    oneOf: [
      { type: 'integer' },
      { type: 'string', pattern: '^(vw|vh)([+-][0-9]+)?$' },
    ],
  };
  const paint = {
    description: 'A core color token (text, stroke, accent, surface, background, muted) or a #rrggbb literal.',
    type: 'string',
  };
  const role = { type: 'string', enum: ['title', 'label', 'data', 'decoration', 'background'] };
  const frame = {
    type: 'object',
    additionalProperties: false,
    required: ['x', 'y', 'width', 'height'],
    properties: { x: length, y: length, width: length, height: length },
  };
  const base = { type: 'object', required: ['id', 'type', 'frame'], additionalProperties: false };
  return {
    type: 'object',
    additionalProperties: false,
    required: ['specVersion', 'name', 'version', 'inputs', 'template'],
    properties: {
      specVersion: { const: '1', description: 'ComponentDeclaration@1.' },
      name: {
        type: 'string',
        pattern: '^[a-z][a-z0-9]*(-[a-z0-9]+)*$',
        description: 'Definition name. Lower-case kebab-case; must not collide with an existing definition.',
      },
      version: { type: 'string', pattern: '^[0-9]+(\\.[0-9]+)*$', description: 'Definition version (digits, optionally dotted).' },
      description: { type: 'string', maxLength: 2000 },
      component: {
        type: 'object',
        description: 'Catalog v2 metadata: category, variants, constraints (core closed vocabulary).',
      },
      inputs: {
        type: 'object',
        additionalProperties: false,
        required: ['properties', 'additionalProperties'],
        properties: {
          properties: { type: 'object', description: 'Input name -> schema (core NodeInputSchema subset).' },
          additionalProperties: { const: false },
        },
      },
      template: {
        type: 'object',
        additionalProperties: false,
        required: ['children', 'timeline'],
        properties: {
          layout: {
            type: 'object',
            additionalProperties: false,
            required: ['mode'],
            properties: {
              mode: { const: 'free' },
              padding: { description: 'A non-negative integer or a spacing token.', oneOf: [{ type: 'integer', minimum: 0 }, { type: 'string', enum: ['tight', 'normal', 'loose'] }] },
            },
          },
          children: {
            type: 'array',
            maxItems: 64,
            description: 'Intent v5 primitives only: rect | ellipse | text | path | image | video | shape. No style keys beyond the listed ones.',
            items: {
              oneOf: [
                {
                  ...base,
                  properties: {
                    id: { type: 'string' },
                    type: { const: 'rect' },
                    role,
                    frame,
                    fill: paint,
                    radius: {
                      description: 'Non-negative integer or a radius token.',
                      oneOf: [
                        { type: 'integer', minimum: 0 },
                        { type: 'string', enum: ['none', 'card', 'pill'] },
                      ],
                    },
                  },
                },
                {
                  ...base,
                  properties: {
                    id: { type: 'string' },
                    type: { const: 'ellipse' },
                    role,
                    frame,
                    fill: paint,
                  },
                },
                {
                  ...base,
                  properties: {
                    id: { type: 'string' },
                    type: { const: 'text' },
                    role,
                    frame,
                    text: {
                      type: 'string',
                      description: `A literal, "$inputs.<key>", or "$inputs.<key> ?? \\"\\"".`,
                    },
                    textStyle: { type: 'string', enum: ['display', 'title', 'body', 'label', 'caption'] },
                    align: { type: 'string', enum: ['left', 'center', 'right'] },
                    fill: paint,
                  },
                },
                {
                  ...base,
                  properties: {
                    id: { type: 'string' },
                    type: { const: 'image' },
                    role,
                    frame,
                    asset: { type: 'string' },
                    fit: { type: 'string', enum: ['contain', 'cover', 'fill'] },
                  },
                },
                {
                  ...base,
                  properties: {
                    id: { type: 'string' },
                    type: { const: 'video' },
                    role,
                    frame,
                    asset: { type: 'string' },
                    fit: { type: 'string', enum: ['contain', 'cover', 'fill'] },
                  },
                },
                {
                  ...base,
                  properties: {
                    id: { type: 'string' },
                    type: { const: 'shape' },
                    role,
                    frame,
                    shape: { type: 'string' },
                    inputs: { type: 'object' },
                  },
                },
                {
                  type: 'object',
                  required: ['id', 'type', 'points'],
                  additionalProperties: false,
                  properties: {
                    id: { type: 'string' },
                    type: { const: 'path' },
                    role,
                    points: {
                      type: 'array',
                      minItems: 2,
                      maxItems: 256,
                      items: {
                        type: 'object',
                        additionalProperties: false,
                        required: ['x', 'y'],
                        properties: { x: length, y: length },
                      },
                    },
                    closed: { type: 'boolean' },
                    fill: paint,
                  },
                },
              ],
            },
          },
          motions: {
            type: 'array',
            maxItems: 64,
            items: {
              type: 'object',
              additionalProperties: false,
              required: ['preset', 'target'],
              properties: {
                id: { type: 'string' },
                preset: { type: 'string', description: 'A motion preset selected by the Algorithm Set (see describe_capabilities).' },
                target: { description: 'A child id, or an array of child ids.', oneOf: [{ type: 'string' }, { type: 'array', minItems: 1, items: { type: 'string' } }] },
              },
            },
          },
          timeline: {
            type: 'object',
            additionalProperties: false,
            description: 'A subset of the Intent v5 timeline: end (frames), windows, instants, quantize.',
            properties: {
              end: { oneOf: [{ type: 'integer', minimum: 1 }, { type: 'object' }] },
              windows: { type: 'array' },
              instants: { type: 'array' },
              quantize: { type: 'string', enum: ['round', 'floor', 'ceil', 'error'] },
            },
          },
        },
      },
    },
  };
}

class DeclarationSdkUnavailableError extends Error {
  name = 'DeclarationSdkUnavailableError';
  code = 'DECLARATION_SDK_UNAVAILABLE';
}

let sdkPromise = null;

/** Loads `node-pack-sdk` once; every failure is a coded error, never silent. */
function loadDeclarationSdk(repoRoot) {
  if (sdkPromise === null) {
    sdkPromise = (async () => {
      const sdkPath = resolve(repoRoot, ...DECLARATION_SDK_ENTRY);
      let sdk;
      try {
        sdk = await import(pathToFileURL(sdkPath).href);
      } catch (error) {
        throw new DeclarationSdkUnavailableError(
          `Cannot import node-pack-sdk (${sdkPath}): ${messageOf(error)}. Build it with: cd node-pack-sdk && npm run build`,
        );
      }
      for (const name of DECLARATION_SDK_EXPORTS) {
        if (sdk[name] === undefined) {
          throw new DeclarationSdkUnavailableError(`node-pack-sdk does not export ${name}.`);
        }
      }
      return sdk;
    })().catch((error) => {
      // Let the next call retry rather than caching a transient failure.
      sdkPromise = null;
      throw error;
    });
  }
  return sdkPromise;
}

let corePromise = null;

/**
 * Loads the core definition registry once. Registering a trial definition in a
 * fresh registry runs every core gate (input schema, boundary, component
 * metadata) before the session commits anything.
 */
function loadCoreRegistry() {
  if (corePromise === null) {
    corePromise = (async () => {
      let core;
      try {
        core = await import(pathToFileURL(CORE_ALGORITHMS_PATH).href);
      } catch (error) {
        throw new DeclarationSdkUnavailableError(
          `Cannot import semantic-node-compiler registries (${CORE_ALGORITHMS_PATH}): ${messageOf(error)}. Build it with: cd node-compiler && npm run build`,
        );
      }
      if (typeof core.NodeDefinitionRegistry !== 'function') {
        throw new DeclarationSdkUnavailableError('semantic-node-compiler does not export NodeDefinitionRegistry.');
      }
      return core;
    })().catch((error) => {
      corePromise = null;
      throw error;
    });
  }
  return corePromise;
}

/**
 * The session. `#entries` is insertion-ordered: registration order is the
 * resolution order, the same rule core applies to packs.
 *
 * Idempotency is stated by name and hash together, because the hash covers
 * the name: registering the identical declaration twice returns the existing
 * entry (`alreadyRegistered: true`); the same name with different content is
 * refused (`DEFINITION_NAME_TAKEN`).
 */
export class Session {
  #entries = new Map();
  #repoRoot;

  constructor(repoRoot) {
    this.#repoRoot = repoRoot;
  }

  /** Every definition registered in this session, in registration order. */
  definitions() {
    return [...this.#entries.values()].map((entry) => entry.definition);
  }

  /** Summary for `describe_capabilities`. */
  summary() {
    return [...this.#entries.values()].map(describe);
  }

  /**
   * Removes one session component. Returns whether it existed; a missing name
   * is a structured refusal, not a throw.
   */
  unregister(name) {
    const existing = this.#entries.get(name);
    if (existing === undefined) {
      const diagnostic = {
        code: 'SESSION_COMPONENT_NOT_FOUND',
        phase: 'definition',
        severity: 'error',
        path: '$.name',
        message: `No session component named "${String(name)}".`,
      };
      return { ok: false, name: String(name), diagnostics: [diagnostic], errors: [diagnostic] };
    }
    this.#entries.delete(name);
    return { ok: true, name, removed: describe(existing), diagnostics: [] };
  }

  /** Clears every session component; returns the removed summaries. */
  reset() {
    const removed = this.summary();
    this.#entries.clear();
    return { ok: true, removed, diagnostics: [] };
  }

  /**
   * Registers a declaration.
   *
   * @param existingNames       names provided by core / packs; a declaration never overrides one
   * @param resolveAlgorithmSet `(version) => Algorithm Set`, for the motion check
   */
  async register(declaration, existingNames, resolveAlgorithmSet, algorithmSetVersion) {
    const name = declaration !== null && typeof declaration === 'object' && typeof declaration.name === 'string'
      ? declaration.name
      : null;

    let sdk;
    try {
      sdk = await loadDeclarationSdk(this.#repoRoot);
    } catch (error) {
      const code = error instanceof Error && typeof error.code === 'string' ? error.code : 'DECLARATION_SDK_UNAVAILABLE';
      return refused(code, messageOf(error));
    }

    // Hash first: it also rejects a value that is not JSON (no hash exists).
    const hash = sdk.declarationHash(declaration);
    if (hash === undefined) {
      return refused('DECLARATION_INVALID', 'A component declaration must be JSON-safe data.');
    }

    if (name !== null) {
      const existing = this.#entries.get(name);
      if (existing !== undefined) {
        if (existing.declarationHash === hash) {
          return accepted(existing, true);
        }
        return refused(
          'DEFINITION_NAME_TAKEN',
          `Definition name "${name}" is already registered in this session with different content.`,
          `Registered as ${name}@${existing.definition.version} (declarationHash ${existing.declarationHash}). `
          + 'Change the name, or send the identical declaration to register idempotently.',
        );
      }
      if (existingNames.has(name)) {
        return refused(
          'DEFINITION_NAME_TAKEN',
          `Definition name "${name}" is already provided by a pack or by core.`,
          'A declaration never overrides an existing definition. Choose a name that is not in describe_capabilities.',
        );
      }
    }

    let algorithmSet;
    try {
      algorithmSet = resolveAlgorithmSet(algorithmSetVersion);
    } catch (error) {
      const code = error !== null && typeof error === 'object' && typeof error.code === 'string' ? error.code : 'ALGORITHM_SET_NOT_FOUND';
      return refused(code, messageOf(error));
    }

    let compiled;
    try {
      compiled = sdk.compileComponentDeclaration(declaration, { algorithmSet });
    } catch (error) {
      const diagnostic = {
        code: 'DECLARATION_INVALID',
        phase: 'definition',
        severity: 'error',
        path: '$.name',
        message: messageOf(error),
      };
      return { ok: false, name, version: null, declarationHash: hash, diagnostics: [diagnostic], errors: [diagnostic] };
    }
    if (!compiled.ok) {
      return {
        ok: false,
        name,
        version: typeof declaration?.version === 'string' ? declaration.version : null,
        declarationHash: hash,
        diagnostics: compiled.diagnostics,
        errors: compiled.errors,
      };
    }

    // Trial-register the definition in a fresh core registry before committing
    // it to the session. A definition core rejects must never poison later
    // world builds: the session keeps working with its previous entries.
    try {
      const core = await loadCoreRegistry();
      const probe = new core.NodeDefinitionRegistry();
      probe.register(compiled.definition);
    } catch (error) {
      const diagnostic = {
        code: 'DEFINITION_REGISTRATION_FAILED',
        phase: 'definition',
        severity: 'error',
        path: '$.name',
        message: 'The compiled definition was rejected by the core registry; the session is unchanged.',
        detail: `${error instanceof Error && typeof error.code === 'string' ? `${error.code}: ` : ''}${messageOf(error)}`,
      };
      return {
        ok: false,
        name: compiled.definition.name,
        version: compiled.definition.version,
        declarationHash: hash,
        diagnostics: [diagnostic],
        errors: [diagnostic],
      };
    }

    const entry = {
      definition: compiled.definition,
      declarationHash: hash,
      algorithmSetVersion,
    };
    this.#entries.set(compiled.definition.name, entry);
    return accepted(entry, false);
  }
}

/**
 * The registration identity. `algorithmSetVersion` is the set whose motion
 * presets the declaration was checked against.
 */
function describe(entry) {
  return {
    name: entry.definition.name,
    version: entry.definition.version,
    declarationHash: entry.declarationHash,
    algorithmSetVersion: entry.algorithmSetVersion,
  };
}

/** A successful registration carries an empty diagnostic list, like a compile. */
function accepted(entry, alreadyRegistered) {
  return { ok: true, alreadyRegistered, ...describe(entry), diagnostics: [] };
}

function refused(code, message, detail) {
  const diagnostic = {
    code,
    phase: 'definition',
    severity: 'error',
    path: '$.name',
    message,
    ...(detail !== undefined ? { detail } : {}),
  };
  return { ok: false, declarationHash: null, name: null, version: null, diagnostics: [diagnostic], errors: [diagnostic] };
}

export function createSession(repoRoot) {
  return new Session(repoRoot);
}

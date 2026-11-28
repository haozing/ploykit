import type {
  MotionPreset,
  MotionPresetName,
  NodeDefinition,
  ShapeDefinition,
  SemanticDeclaration,
} from 'semantic-node-compiler/algorithms';

import type { NodeExtensionPack, PackRegistrationContext } from '../src/index.js';

export const REQUIRED_PROTOCOL = Object.freeze({ intent: '5', artifact: '9' } as const);

export interface TestPackOptions {
  provides?: SemanticDeclaration[];
  register?: (context: PackRegistrationContext) => void;
  algorithms?: NodeExtensionPack['algorithms'];
  requiredProtocol?: { intent: string; artifact: string };
}

/** A deterministic, minimal pack used to exercise the SDK protocol. */
export function testPack(name: string, options: TestPackOptions = {}): NodeExtensionPack {
  return {
    manifest: {
      name,
      version: '1',
      description: `${name} test pack`,
      requiredProtocol: (options.requiredProtocol ?? REQUIRED_PROTOCOL) as NodeExtensionPack['manifest']['requiredProtocol'],
      provides: options.provides ?? [],
    },
    ...(options.algorithms !== undefined ? { algorithms: options.algorithms } : {}),
    register: options.register ?? (() => {}),
  };
}

export function declaration(
  family: SemanticDeclaration['family'],
  name: string,
): SemanticDeclaration {
  return { family, name, summary: `${family} ${name} provided by a test pack.` };
}

export function testDefinition(name: string): NodeDefinition {
  return {
    name,
    version: '1',
    description: `${name} test definition`,
    accepts: { elements: ['rect'], relations: [], motions: ['fade-in'], instances: false },
    inputs: { properties: {}, additionalProperties: false },
    boundary: { anchors: ['left'], events: ['enter'] },
  };
}

export function testShape(name: string): ShapeDefinition {
  return {
    name,
    version: 'v1',
    description: `${name} test shape`,
    inputs: { properties: {}, additionalProperties: false },
    anchors: [],
    resolveGeometry: () => ({ ok: true, value: { paths: [], anchors: {} }, diagnostics: [] }),
  };
}

/** A new version of an existing preset name; the default set keeps v1. */
export function testMotionPreset(name: MotionPresetName, version = 'v2'): MotionPreset {
  return {
    name,
    version,
    estimate: () => ({ minFrames: 1, desiredFrames: 6, maxFrames: 10 }),
    compile: () => ({ ok: true, value: { tracks: [], diagnostics: [] }, diagnostics: [] }),
    capabilities: () => [],
  };
}

export function registerDefinition(name: string) {
  return (context: PackRegistrationContext): void => {
    context.definitions.register(testDefinition(name));
  };
}

import type { NodeDefinition, SemanticDeclaration } from 'semantic-node-compiler/algorithms';
import type { NodeExtensionPack } from 'node-pack-sdk';

import { capabilityCardDefinition } from './components/capability-card.js';
import { iconDefinition } from './components/icon.js';
import { comparisonSplitDefinition } from './components/layout.js';
import { flowNodeDefinition, protocolNodeDefinition } from './components/nodes.js';
import { verticalLabelDefinition } from './components/vertical-label.js';
import { createCurvedConnectResolver } from './relations/curved-connect.js';
import { createLoopBackResolver } from './relations/loop-back.js';
import {
  createEditorialMcpStyleExpander,
  createEditorialMustardStyleExpander,
  createEditorialProductStyleExpander,
} from './styles.js';

export const EDITORIAL_DIAGRAM_PACK_NAME = 'editorial-diagram';
export const EDITORIAL_DIAGRAM_PACK_VERSION = '2';

export const EDITORIAL_DEFINITION_NAMES = [
  'comparison-split',
  'flow-node',
  'protocol-node',
  'capability-card',
  'vertical-label',
  'icon',
] as const;

export const EDITORIAL_RELATION_ALGORITHMS = {
  'loop-back': 'v1',
  'curved-connect': 'v1',
} as const;

export const EDITORIAL_STYLE_VERSIONS = {
  'editorial-mustard': '1',
  'editorial-mcp': '1',
  'editorial-product': '1',
} as const;

const RELATION_SUMMARIES: Readonly<Record<keyof typeof EDITORIAL_RELATION_ALGORITHMS, string>> = Object.freeze({
  'loop-back': 'Deterministic return loop around one node side with margin escalation.',
  'curved-connect': 'Outward cubic connector between public anchors that clears node interiors.',
});

const STYLE_SUMMARIES: Readonly<Record<keyof typeof EDITORIAL_STYLE_VERSIONS, string>> = Object.freeze({
  'editorial-mustard': 'Warm off-white editorial palette with mustard stroke and success green accent.',
  'editorial-mcp': 'Cool high-contrast protocol palette with a clear blue accent.',
  'editorial-product': 'Neutral product-demo palette with a teal accent.',
});

/** Every definition owned by this pack, in manifest order. */
export function editorialDefinitions(): NodeDefinition[] {
  return [
    comparisonSplitDefinition(),
    flowNodeDefinition(),
    protocolNodeDefinition(),
    capabilityCardDefinition(),
    verticalLabelDefinition(),
    iconDefinition(),
  ];
}

function definitionDeclaration(definition: NodeDefinition): SemanticDeclaration {
  return {
    family: 'definition',
    name: definition.name,
    summary: definition.description ?? `Node definition ${definition.name}@${definition.version}.`,
  };
}

function relationDeclaration(name: keyof typeof EDITORIAL_RELATION_ALGORITHMS): SemanticDeclaration {
  return {
    family: 'relation',
    name,
    summary: RELATION_SUMMARIES[name],
    targets: ['element', 'instance'],
  };
}

function styleDeclaration(name: keyof typeof EDITORIAL_STYLE_VERSIONS): SemanticDeclaration {
  return {
    family: 'style',
    name,
    summary: STYLE_SUMMARIES[name],
    targets: ['node'],
  };
}

export function editorialProvides(): SemanticDeclaration[] {
  return [
    ...editorialDefinitions().map(definitionDeclaration),
    ...(Object.keys(EDITORIAL_RELATION_ALGORITHMS) as Array<keyof typeof EDITORIAL_RELATION_ALGORITHMS>)
      .map(relationDeclaration),
    ...(Object.keys(EDITORIAL_STYLE_VERSIONS) as Array<keyof typeof EDITORIAL_STYLE_VERSIONS>)
      .map(styleDeclaration),
  ];
}

/**
 * The shared editorial diagram pack. It registers only cross-scene primitives;
 * Agent, MCP and product domain packs compose it and reference the same
 * definition names instead of re-registering them.
 */
export const editorialDiagramPack: NodeExtensionPack = {
  manifest: {
    name: EDITORIAL_DIAGRAM_PACK_NAME,
    version: EDITORIAL_DIAGRAM_PACK_VERSION,
    description: 'Shared editorial diagram primitives: split layouts, nodes, cards, labels, icons, loop-back/curved relations and editorial styles.',
    requiredProtocol: { intent: '5', artifact: '9' },
    provides: editorialProvides(),
  },
  algorithms: {
    relation: { ...EDITORIAL_RELATION_ALGORITHMS },
    style: { ...EDITORIAL_STYLE_VERSIONS },
  },
  register(context) {
    for (const definition of editorialDefinitions()) {
      context.definitions.register(definition);
    }
    context.algorithms.relation.register('loop-back', 'v1', createLoopBackResolver(), {
      semantics: [relationDeclaration('loop-back')],
    });
    context.algorithms.relation.register('curved-connect', 'v1', createCurvedConnectResolver(), {
      semantics: [relationDeclaration('curved-connect')],
    });
    context.algorithms.style.register('editorial-mustard', '1', createEditorialMustardStyleExpander(), {
      semantics: [styleDeclaration('editorial-mustard')],
    });
    context.algorithms.style.register('editorial-mcp', '1', createEditorialMcpStyleExpander(), {
      semantics: [styleDeclaration('editorial-mcp')],
    });
    context.algorithms.style.register('editorial-product', '1', createEditorialProductStyleExpander(), {
      semantics: [styleDeclaration('editorial-product')],
    });
  },
};

import type { DefinitionRef, NodeSpec, SpecInstance, SpecRelation } from '../contract/node.js';

export interface ExpandedScene {
  nodeId: string;
  definition: DefinitionRef;
  elements: NodeSpec['elements'];
  relations: SpecRelation[];
  instances: SpecInstance[];
}

/**
 * Step 1 of scene building: expand the node definition into direct child
 * declarations. Child instances stay as declarations; their internals are
 * compiled separately and never read here.
 */
export function expand(spec: NodeSpec): ExpandedScene {
  return {
    nodeId: spec.nodeId,
    definition: spec.definition,
    elements: spec.elements.map((element) => ({ ...element })),
    relations: spec.relations.map((relation) => ({ ...relation })),
    instances: spec.instances.map((instance) => ({ ...instance })),
  };
}

import type { PublicNodeBoundary } from '../contract/boundary.js';
import type { SceneElement, SceneInstance, SceneModel, SceneRelation } from '../contract/node.js';
import type { ExpandedScene } from './expand.js';
import { SceneError } from './definitions.js';
import type { LayoutPlan } from '../contract/node.js';

export interface InstanceBinding {
  boundary: PublicNodeBoundary;
  /** Stable hash of the mapped boundary; identifies the public contract only. */
  boundaryHash: string;
}

function toSceneRelation(relation: ExpandedScene['relations'][number]): SceneRelation {
  return {
    id: relation.id,
    kind: 'connector',
    algorithm: relation.algorithm,
    from: { ref: relation.from.ref, anchor: relation.from.anchor },
    to: { ref: relation.to.ref, anchor: relation.to.anchor },
    avoid: {
      includeImportant: relation.avoidImportant,
      extra: relation.avoidFrames.map((frame) => ({ ...frame })),
    },
    style: { ...relation.style },
    render: { ...relation.render },
    ...(relation.target !== undefined ? { target: { ...relation.target } } : {}),
    ...(relation.text !== undefined ? { text: relation.text } : {}),
    ...(relation.preferred !== undefined ? { preferred: relation.preferred } : {}),
    ...(relation.shape !== undefined ? { shape: relation.shape } : {}),
    ...(relation.label !== undefined ? { label: { ...relation.label } } : {}),
  };
}

/**
 * Step 2: build the node-local scene model. Layout frames are attached here so
 * every later stage reads geometry from exactly one place. Child instances
 * receive their compiled, mapped public boundary; everything else about the
 * child stays opaque.
 */
export function buildScene(
  expanded: ExpandedScene,
  viewport: { width: number; height: number },
  bindings: Record<string, InstanceBinding>,
  layout: LayoutPlan,
): SceneModel {
  const instances: SceneInstance[] = expanded.instances.map((instance) => {
    const binding = Object.hasOwn(bindings, instance.id) ? bindings[instance.id] : undefined;
    if (!binding) {
      throw new SceneError('INSTANCE_BINDING_MISSING', `Instance "${instance.id}" has no compiled boundary binding.`);
    }
    const frame = Object.hasOwn(layout.frames, instance.id) ? layout.frames[instance.id] : undefined;
    if (frame === undefined) {
      throw new SceneError('INSTANCE_FRAME_MISSING', `Instance "${instance.id}" has no layout frame.`);
    }
    // Only the public contract is copied: child inputs/style stay in the
    // compiler and never enter the parent scene model.
    return {
      id: instance.id,
      definition: { name: instance.definition.name, version: instance.definition.version },
      frame: { ...frame },
      frameOffset: instance.frameOffset,
      boundary: binding.boundary,
      boundaryHash: binding.boundaryHash,
    };
  });

  const elements: SceneElement[] = expanded.elements.map((element) => {
    const frame = Object.hasOwn(layout.frames, element.id) ? layout.frames[element.id] : undefined;
    if (frame === undefined) {
      throw new SceneError('ELEMENT_FRAME_MISSING', `Element "${element.id}" has no layout frame.`);
    }
    if (element.content?.type === 'path') {
      const arranged = Object.hasOwn(layout.paths, element.id) ? layout.paths[element.id] : undefined;
      if (arranged === undefined) {
        throw new SceneError('PATH_GEOMETRY_MISSING', `Path "${element.id}" has no resolved geometry.`);
      }
      return {
        ...element,
        frame: { ...frame },
        content: {
          type: 'path',
          points: arranged.points.map((point) => ({ x: point.x, y: point.y })),
          closed: arranged.closed,
        },
      };
    }
    return { ...element, frame: { ...frame } };
  });

  return {
    nodeId: expanded.nodeId,
    viewport: { width: viewport.width, height: viewport.height },
    elements,
    relations: expanded.relations.map(toSceneRelation),
    instances,
  };
}

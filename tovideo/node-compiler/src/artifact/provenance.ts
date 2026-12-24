import type { PlanProvenance } from '../contract/artifact.js';
import type { ResolutionContext } from '../contract/context.js';
import type { DefinitionRef, NodeSpec } from '../contract/node.js';

export interface ProvenanceInput {
  spec: NodeSpec;
  context: ResolutionContext;
  /** Definition actually instantiated by the parent (or the root definition). */
  definitionRef: DefinitionRef;
  /** Algorithm Set version comes from the node context, not from the style. */
  algorithmSetVersion: string;
  /** Resolved layout implementation, e.g. `flow-overlay@v1`. */
  layoutVersion: string;
  /** Shapes actually resolved in this node, name -> version. */
  shapeDefinitionVersions: Record<string, string>;
}

export function buildProvenance(input: ProvenanceInput): PlanProvenance {
  return {
    // The Agent's version, not the compiler's internal Node Spec version.
    intentSpecVersion: input.spec.intentSpecVersion,
    nodeDefinitionVersions: { [input.definitionRef.name]: input.definitionRef.version },
    algorithmSetVersion: input.algorithmSetVersion,
    layoutVersion: input.layoutVersion,
    shapeDefinitionVersions: { ...input.shapeDefinitionVersions },
    // Resolved by the Algorithm Set at compile time; never a caller claim.
    styleVersion: `${input.context.style.ref.name}@${input.context.style.ref.version}`,
    contextHash: input.context.contextHash,
    assetSnapshotHash: input.context.assetSnapshotHash,
    measurement: { ...input.context.measurementIdentity },
  };
}

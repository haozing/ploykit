/**
 * Shared inspection types between the browser page, the render CLI and the
 * comparison CLI. This file contains types only and is erased at runtime.
 */

export interface RectLike {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface InspectedElement {
  id: string;
  kind: string;
  /** The artifact's declared local frame (node coordinates). */
  frame: RectLike;
  /** Measured DOM border box, translated into node-local coordinates. */
  rect: RectLike;
  /** getComputedStyle(...).opacity of the element wrapper. */
  opacity: number;
  /** Dynamic transform decomposed from the wrapper's computed matrix. */
  transform: InspectedTransform;
}

export interface InspectedTransform {
  translateX: number;
  translateY: number;
  scaleX: number;
  scaleY: number;
  /** Degrees, matching the artifact's protocol property. */
  rotation: number;
}

export interface InspectedRelationLabel {
  /** Measured wrapper border box, translated into node-local coordinates. */
  frame: RectLike;
  /** True once `progress * relation.length >= label.anchorLength`. */
  visible: boolean;
}

export interface InspectedRelation {
  id: string;
  /** Artifact bbox, for debugging only. */
  frame: RectLike;
  /** getTotalLength() of the rendered polyline in CSS px. */
  length: number;
  /** Parsed computed stroke-dasharray (px). */
  dashArray: number;
  /** Parsed computed stroke-dashoffset (px). */
  dashOffset: number;
  /**
   * Equivalent progress reconstructed from the animated dash offset:
   * `1 - dashOffset / length`. 1 when the relation has no progress track.
   */
  progress: number;
  strokeWidth: number;
  /** Artifact render policy, echoed so compare.ts can prove the backend honored it. */
  strokePattern: string;
  markerEnd: string;
  crossing: string;
  /** Present only when the artifact annotates the relation with a label. */
  label?: InspectedRelationLabel;
}

export interface InspectedInstance {
  id: string;
  /** Artifact instance frame, in parent-node coordinates. */
  frame: RectLike;
  /** Measured wrapper border box, in parent-node coordinates. */
  rect: RectLike;
  /** getComputedStyle(wrapper).opacity (parent instance opacity). */
  opacity: number;
  /** Dynamic transform decomposed from the instance wrapper's computed matrix. */
  transform: InspectedTransform;
  frameOffset: number;
  /** Parent-local frame minus frameOffset (may be negative before entry). */
  localFrame: number;
  /** localFrame >= 0; mirrors the reference backend's "skip before entry". */
  rendered: boolean;
}

export interface InspectedNode {
  /** Root node: artifact.nodeId. Child: parentPath + "/" + instanceId. */
  path: string;
  nodeId: string;
  /** Local frame this node was last seeked to. */
  localFrame: number;
  /** True when an ancestor instance has not entered yet. */
  hidden: boolean;
  viewport: { width: number; height: number };
  elements: InspectedElement[];
  relations: InspectedRelation[];
  instances: InspectedInstance[];
}

export interface Inspection {
  frame: number;
  fps: number;
  animations: { count: number; paused: number };
  nodes: InspectedNode[];
}

export interface PageApi {
  ready: boolean;
  animationCount: number;
  seek(frame: number): void;
  inspect(): Inspection;
}

declare global {
  interface Window {
    __ARTIFACT_BUNDLE__?: unknown;
    __WAAPI__?: PageApi;
    __WAAPI_ERROR__?: string;
    /** Convenience aliases for direct browser/DevTools use. */
    __seek?: (frame: number) => void;
    __inspect?: () => Inspection;
  }
}

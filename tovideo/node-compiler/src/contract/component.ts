/**
 * Public component metadata (Catalog v2).
 *
 * This is definition metadata, not an Artifact field: it tells an Agent what a
 * component is for and which semantic variants it publishes, while the visual
 * implementation stays factory-owned. Values are closed vocabularies; no
 * arbitrary CSS or free-form style keys enter here.
 */

export const COMPONENT_CATEGORIES = [
  'narrative',
  'media',
  'diagram',
  'data',
  'education',
  'product',
  'brand',
  'news',
  'speaker',
  'music',
] as const;

export type ComponentCategory = (typeof COMPONENT_CATEGORIES)[number];

export const COMPONENT_TONES = ['default', 'accent', 'muted', 'success', 'warning', 'danger'] as const;
export const COMPONENT_DENSITIES = ['compact', 'normal', 'comfortable'] as const;
export const COMPONENT_ORIENTATIONS = ['auto', 'horizontal', 'vertical'] as const;

export interface ComponentSlotDeclaration {
  required?: boolean;
  /** Slots accept one independent NodeIntent root (black-box compile). */
  accepts: 'node';
}

export interface ComponentVariants {
  tones?: Array<(typeof COMPONENT_TONES)[number]>;
  densities?: Array<(typeof COMPONENT_DENSITIES)[number]>;
  orientations?: Array<(typeof COMPONENT_ORIENTATIONS)[number]>;
  /** Declared semantic states, e.g. `success`, `answer-revealed`. */
  states?: string[];
}

export interface ComponentConstraints {
  /** Smallest viewport the template is designed for; hosts compile per size. */
  minViewport?: { width: number; height: number };
  /** Cosmetic cap in addition to any per-input maxItems. */
  maxInputItems?: number;
  emptyInput?: 'reject' | 'empty-state';
  overflow?: 'reflow' | 'ellipsis' | 'reject';
}

export interface NodeComponentMetadata {
  category: ComponentCategory;
  slots?: Record<string, ComponentSlotDeclaration>;
  variants: ComponentVariants;
  constraints: ComponentConstraints;
}

/**
 * Layout policy knobs. They are data, not solver branches: a style or a future
 * Algorithm Set can supply a different policy without editing layout code.
 */
export interface LayoutPolicy {
  sizeScale: Readonly<Record<string, { ratio: number; rank: number }>>;
  spacing: Readonly<Record<string, number>>;
  maxCandidates: number;
  measurementRefinements: number;
}

export const DEFAULT_LAYOUT_POLICY: LayoutPolicy = {
  sizeScale: {
    small: { ratio: 0.25, rank: 1 },
    medium: { ratio: 0.375, rank: 2 },
    large: { ratio: 0.5, rank: 3 },
  },
  spacing: { none: 0, tight: 8, normal: 16, loose: 24 },
  maxCandidates: 12,
  measurementRefinements: 2,
};

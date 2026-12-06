import type { AlgorithmRegistrySet, AlgorithmSet } from '../registry/algorithm-set.js';
import type { MotionMood, StyleRef, TextStyleName, TextStyleRole } from '../contract/style.js';
import { scaleTextStyle } from '../context/type-scale.js';

/** The text roles a definition template's text will be laid out with. */
export type TemplateTextStyles = Readonly<Record<TextStyleName, TextStyleRole>>;

/**
 * Resolves the roles a definition template should size its frames against:
 * the style the node will be compiled with, at the context's type scale.
 *
 * A template that sizes fixed frames from estimates needs the real role
 * metrics — a ladder that tries `title` → `label` → `caption` cannot measure
 * the roles it has not emitted yet, and a table baked into the pack silently
 * belongs to one style at one scale (the explainer pack assumed the
 * hand-drawn sizes, so under the library styles its ladder never matched a
 * measurement). Both expansion passes receive the roles, so the first-pass
 * placeholder and the fitted-ladder estimate are right-sized, and the
 * measurement a template got back is identifiable by `fontSize`.
 *
 * `undefined` when the style cannot expand here (unregistered style, failed
 * recipe): the style stage reports that failure with its own diagnostic, and
 * the template falls back to its own reference sizes.
 */
export function templateTextStyles(
  algorithms: AlgorithmRegistrySet,
  algorithmSet: AlgorithmSet,
  styleRef: StyleRef,
  typeScale: number | undefined,
  motionMood: MotionMood,
): TemplateTextStyles | undefined {
  try {
    const expanded = algorithms.styleExpander(algorithmSet, styleRef.name)({ styleRef, motionMood });
    if (!expanded.ok) return undefined;
    return scaleTextStyle(expanded.value, typeScale).tokens.textStyles;
  } catch {
    return undefined;
  }
}

import { MAX_TYPE_SCALE } from '../contract/context.js';
import type { ExpandedStyle, TextStyleName, TextStyleRole } from '../contract/style.js';

/**
 * Type scale (delivery audit follow-up, visual review 2026-12-05).
 *
 * A host style profile carries `typography.scale`, and the native templates
 * have always honored it (`Theme.FontScale` multiplies every base size before
 * the template lays out). The node lane never consumed the token: the library
 * styles declared `scale` and the compiler ignored it, so every node component
 * rendered at the bare style roles — 16/20/24/32/48 px, the same in a portrait
 * and a landscape 1080p canvas, where 16–24 px is unreadable on a phone.
 *
 * The multiplier lands on the expanded style's text roles, before
 * measurement: the roles are solve inputs (`effectiveTextStyle` feeds every
 * measurement request), so wrapping, the layout solve and the artifact all see
 * the scaled metrics. Nothing is scaled after the fact — that is the
 * "typography change ⇒ re-measure and re-layout" rule, not a re-fit of an
 * already-solved node.
 */

/** The range the host's style-profile validation allows for `typography.scale`. */
export function isValidTypeScale(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value) && value > 0 && value <= MAX_TYPE_SCALE;
}

/**
 * Returns `style` with every text role's font size multiplied by `typeScale`.
 * An unset or unit scale returns the same object: a context that never named a
 * scale must compile byte-for-byte as before.
 */
export function scaleTextStyle(style: ExpandedStyle, typeScale: number | undefined): ExpandedStyle {
  if (typeScale === undefined || typeScale === 1) return style;
  const textStyles = {} as Record<TextStyleName, TextStyleRole>;
  for (const [name, role] of Object.entries(style.tokens.textStyles) as Array<[TextStyleName, TextStyleRole]>) {
    textStyles[name] = { ...role, fontSize: round4(role.fontSize * typeScale) };
  }
  return { ...style, tokens: { ...style.tokens, textStyles } };
}

/** Four decimals: the product must not carry float noise into measurement requests and hashes. */
function round4(value: number): number {
  return Math.round(value * 10000) / 10000;
}

import type { TextMeasureRequest } from '../contract/measurements.js';
import type { NodeSpec } from '../contract/node.js';
import type { ExpandedStyle } from '../contract/style.js';
import { lookupSpacing } from '../contract/style.js';

/**
 * Relation labels never wrap wider than this; a label is a short annotation,
 * not a paragraph. The root content width can be narrower and wins.
 */
export const MAX_RELATION_LABEL_WIDTH = 360;

/**
 * Synthetic element id used to key a relation label in the measurement
 * snapshot. Intent ids containing `@`/`$` are rejected by the semantic stage,
 * so this namespace can never collide with a real element id.
 */
export function relationLabelElementId(relationId: string): string {
  return `@label:${relationId}`;
}

/**
 * Relation-label measurement requests. Labels are measured through the same
 * MeasurementProvider SPI as text elements, keyed by a synthetic
 * `@label:<relationId>` element id. The label typography comes from the same
 * style text roles an element uses, so a label and a text element with the same
 * role could never disagree.
 */
export function labelTextRequests(
  spec: NodeSpec,
  style: ExpandedStyle,
  viewport: { width: number; height: number },
): TextMeasureRequest[] {
  const padding = lookupSpacing(spec.layout.padding, style) ?? 0;
  const contentWidth = Math.max(1, viewport.width - 2 * padding);
  const maxWidth = Math.max(1, Math.min(contentWidth, MAX_RELATION_LABEL_WIDTH));
  const requests: TextMeasureRequest[] = [];
  for (const relation of spec.relations) {
    const label = relation.label;
    if (label === undefined) continue;
    const role = style.tokens.textStyles[label.textStyle];
    requests.push({
      elementId: relationLabelElementId(relation.id),
      text: label.text,
      fontSize: role.fontSize,
      fontFamily: style.tokens.fonts[role.font],
      lineHeight: role.lineHeight,
      maxWidth,
      align: 'center',
    });
  }
  return requests;
}

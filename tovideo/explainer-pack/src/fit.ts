import type { DefinitionTemplate } from 'semantic-node-compiler/algorithms';

/** The role table the compiler hands a template on every expansion pass. */
export type TemplateTextStyles = NonNullable<Parameters<DefinitionTemplate>[0]['textStyles']>;

/**
 * Reference line boxes for the largest style set the explainer components are
 * rendered with (`hand-drawn-*`): display 52x1.2, title 34x1.3, body 26x1.45,
 * label 22x1.4, caption 18x1.4.
 *
 * It is only the FALLBACK: the compiler hands the template the style's real
 * role table (`textStyles`, already at the host's type scale) on every pass,
 * and every estimate is made with that table when it is present. Sizing
 * against the reference for another style silently belongs to one style at one
 * scale — under the library's rescaled styles the reference is half the real
 * size, and a frame estimated from it clips or truncates its text.
 */
const REFERENCE_BOX = {
  display: { fontSize: 52, lineHeight: 1.2, box: 63 },
  title: { fontSize: 34, lineHeight: 1.3, box: 45 },
  body: { fontSize: 26, lineHeight: 1.45, box: 38 },
  label: { fontSize: 22, lineHeight: 1.4, box: 31 },
  caption: { fontSize: 18, lineHeight: 1.4, box: 26 },
} as const;

export type TextStyle = keyof typeof REFERENCE_BOX;

/** One role's line box as the text will actually be laid out. */
export interface RoleBox {
  fontSize: number;
  lineHeight: number;
  /** One line's box height in px, rounded up: the unit a block estimate is made of. */
  box: number;
}

/**
 * The line box of one role: the compiler-resolved role when the template was
 * given one, else the reference table above.
 */
export function roleBox(textStyles: TemplateTextStyles | undefined, style: TextStyle): RoleBox {
  const role = textStyles?.[style];
  if (role !== undefined) {
    return { fontSize: role.fontSize, lineHeight: role.lineHeight, box: Math.ceil(role.fontSize * role.lineHeight) };
  }
  const reference = REFERENCE_BOX[style];
  return { fontSize: reference.fontSize, lineHeight: reference.lineHeight, box: reference.box };
}

/** Greedy line count of `value` in `width`: one em per wide glyph, 0.58 em per narrow one. */
export function estimatedLines(value: string, width: number, fontSize: number): number {
  const units = Array.from(value).reduce((sum, char) => sum + (char.charCodeAt(0) > 127 ? 1 : 0.58), 0);
  const perLine = Math.max(1, width / Math.max(1, fontSize));
  return Math.max(1, Math.ceil(units / perLine));
}

/** Estimated block height of one role's text: line count × the role's own line box. */
export function estimatedBlock(value: string, width: number, box: RoleBox): number {
  return estimatedLines(value, width, box.fontSize) * box.box;
}

/**
 * The block height of `value` set in `style`, as far as the template can know
 * it: the measurement when one was taken at that role's font size, else an
 * estimate from the role table. A measurement belongs to the role the FIRST
 * pass emitted — identified by its font size — so a ladder step that names
 * another role estimates instead of reusing a number of a different size.
 */
export function blockHeight(
  textStyles: TemplateTextStyles | undefined,
  measurements: Readonly<Record<string, { fontSize: number; height: number }>> | undefined,
  style: TextStyle,
  value: string,
  width: number,
  id: string,
): number {
  const box = roleBox(textStyles, style);
  const measured = measurements?.[id];
  if (measured !== undefined && measured.fontSize === box.fontSize) {
    return Math.ceil(measured.height);
  }
  return estimatedBlock(value, width, box);
}

/**
 * The serializer: a validated tree -> deterministic text.
 *
 * Determinism rules, exactly:
 *   - two-space indent, one element per line, double quotes, `<tag />` for empty;
 *   - attributes in sorted order, default-valued attributes omitted (the
 *     validator already dropped them);
 *   - text nodes trimmed and collapsed; whitespace-only nodes dropped;
 *   - EXCEPT inside <text>/<tspan>, where whitespace between children is
 *     content: there nothing is laid out and text is only collapsed, never
 *     trimmed (see TEXT_ELEMENTS);
 *   - exactly one trailing newline, UTF-8.
 *
 * It changes FORMAT only. It never merges paths, drops invisible elements or
 * touches a number the author wrote: the canonical text still says what the
 * author said, so the bytes are a faithful, just regularized, copy.
 */

import type { NormalizedElement, ValidatedDocument } from './validate.js';
import type { XmlContent, XmlElement } from './xml.js';

const INDENT = '  ';

/**
 * Elements whose children's text is rendered as glyphs. Everything else may
 * be laid out one element per line; these may not.
 */
const TEXT_ELEMENTS: ReadonlySet<string> = new Set(['text', 'tspan']);

/** Escapes text for an attribute value or a text node. */
function escapeText(text: string, attribute: boolean): string {
  let out = text.replace(/&/gu, '&amp;').replace(/</gu, '&lt;').replace(/>/gu, '&gt;');
  if (attribute) out = out.replace(/"/gu, '&quot;');
  return out;
}

/** Collapses a text node: trimmed, internal whitespace runs reduced to one space. */
function collapseText(text: string): string {
  return text.replace(/\s+/gu, ' ').trim();
}

/**
 * Serializes one element and its subtree on a single line, with no layout
 * whitespace anywhere inside. Used for the children of a text element.
 */
function serializeInline(element: XmlElement, byElement: Map<XmlElement, NormalizedElement>): string {
  const attributes = byElement.get(element)?.attributes ?? new Map<string, string>();
  const names = [...attributes.keys()].sort();
  const attrs = names.map((name) => ` ${name}="${escapeText(attributes.get(name) ?? '', true)}"`);
  const opening = `<${element.name}${attrs.join('')}`;
  if (element.children.length === 0) return `${opening} />`;
  const inner = TEXT_ELEMENTS.has(element.name)
    ? element.children
      .map((child) => (child.kind === 'text'
        ? escapeText(child.value.replace(/\s+/gu, ' '), false)
        : serializeInline(child, byElement)))
      .join('')
    : element.children
      .map((child) => (child.kind === 'text' ? escapeText(collapseText(child.value), false) : serializeInline(child, byElement)))
      .join('');
  return `${opening}>${inner}</${element.name}>`;
}

export function serializeDocument(document: ValidatedDocument): string {
  const lines: string[] = [];
  const byElement = new Map<XmlElement, NormalizedElement>();
  for (const normalized of document.elements) byElement.set(normalized.element, normalized);

  const write = (element: XmlElement, depth: number): void => {
    const normalized = byElement.get(element);
    const attributes = normalized?.attributes ?? new Map<string, string>();
    const names = [...attributes.keys()].sort();
    const attrs = names.map((name) => ` ${name}="${escapeText(attributes.get(name) ?? '', true)}"`);
    const pad = INDENT.repeat(depth);
    const opening = `<${element.name}${attrs.join('')}`;

    // <text> and <tspan> are the one place where whitespace between children
    // is CONTENT. A newline and indentation inserted between "feature" and
    // <tspan> is collapsed by the renderer into one space, which shifts the
    // span — so inside them nothing is laid out: children are written back
    // to back, and text keeps its leading/trailing whitespace (collapsed to
    // single spaces, which is the SVG default for text).
    if (TEXT_ELEMENTS.has(element.name)) {
      const inner = element.children
        .map((child) => (child.kind === 'text' ? escapeText(child.value.replace(/\s+/gu, ' '), false) : serializeInline(child, byElement)))
        .join('');
      if (inner.length === 0) {
        lines.push(`${pad}${opening} />`);
      } else {
        lines.push(`${pad}${opening}>${inner}</${element.name}>`);
      }
      return;
    }

    const content = element.children
      .map((child) => (child.kind === 'text' ? { kind: 'text' as const, value: collapseText(child.value) } : child))
      .filter((child) => !(child.kind === 'text' && child.value.length === 0)) as XmlContent[];
    if (content.length === 0) {
      lines.push(`${pad}${opening} />`);
      return;
    }
    const onlyText = content.every((child) => child.kind === 'text');
    if (onlyText) {
      const text = content.map((child) => (child.kind === 'text' ? child.value : '')).join(' ');
      lines.push(`${pad}${opening}>${escapeText(text, false)}</${element.name}>`);
      return;
    }
    lines.push(`${pad}${opening}>`);
    for (const child of content) {
      if (child.kind === 'text') lines.push(`${INDENT.repeat(depth + 1)}${escapeText(child.value, false)}`);
      else write(child, depth + 1);
    }
    lines.push(`${pad}</${element.name}>`);
  };

  write(document.root, 0);
  return `${lines.join('\n')}\n`;
}

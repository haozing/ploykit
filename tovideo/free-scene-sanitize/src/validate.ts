/**
 * The validator: walks the parsed tree, applies the allow-lists and the
 * value grammars, and checks reference integrity.
 *
 * Order, and why:
 *   1. structural rules (root is <svg>, viewBox, budgets) — a document that
 *      fails these is not a scene at all;
 *   2. per-element rules (element and attribute allow-lists, value grammars),
 *      recording every id and every `url(#id)` as it goes;
 *   3. reference integrity — every reference resolves to an id declared in
 *      this document, and filter/mask/clip-path references do not form a
 *      cycle (a cycle makes the renderer's result undefined).
 *
 * It never mutates the tree. All problems are collected, not just the first,
 * so an author fixes a document in one round.
 */

import { ALLOWED_FILTER_PRIMITIVES, BUDGET, allowedAttributesFor, isAllowedElement, isAllowedFilterPrimitive, SVG_NAMESPACE } from './allowlists.js';
import { normalizeAttributeValue } from './attribute-values.js';
import { CYCLABLE_REFERENCES } from './attribute-tables.js';
import type { SourceSpan } from './cursor.js';
import type { XmlElement } from './xml.js';
import type { SanitizeError } from './types.js';

export interface NormalizedElement {
  element: XmlElement;
  /** Attribute name -> canonical value. Default-valued attributes are absent. */
  attributes: Map<string, string>;
}

export interface ValidatedDocument {
  root: XmlElement;
  viewBox: { minX: number; minY: number; width: number; height: number };
  elements: NormalizedElement[];
  ids: Set<string>;
  stats: { elements: number; paths: number };
}

export type ValidateOutcome =
  | { ok: true; document: ValidatedDocument }
  | { ok: false; errors: SanitizeError[] };

interface Edge {
  attribute: string;
  target: string;
  span: SourceSpan;
}

interface Collected {
  errors: SanitizeError[];
  elements: NormalizedElement[];
  /** element id -> the element that declares it. */
  ids: Map<string, XmlElement>;
  /** declaring element -> the references its attributes make. */
  outgoing: Map<XmlElement, Edge[]>;
  paths: number;
  pathCommands: number;
  textLength: number;
}

function fail(errors: SanitizeError[], code: string, message: string, span?: SourceSpan): void {
  errors.push(span === undefined ? { code, message } : { code, message, line: span.line, column: span.column });
}

function walk(element: XmlElement, depth: number, parent: XmlElement | undefined, collected: Collected): void {
  collected.elements.push({ element, attributes: new Map() });
  if (collected.elements.length > BUDGET.maxElements) {
    return fail(collected.errors, 'SVG_BUDGET_EXCEEDED',
      `elements: ${collected.elements.length} so far, limit ${BUDGET.maxElements}.`);
  }
  if (depth > BUDGET.maxDepth) {
    return fail(collected.errors, 'SVG_BUDGET_EXCEEDED',
      `nesting depth: ${depth}, limit ${BUDGET.maxDepth}.`, element.span);
  }

  // Allow-lists apply by position. A child of <filter> must be an admitted
  // filter primitive, and a primitive is legal nowhere else. The one nesting
  // inside a primitive is <feMerge> -> <feMergeNode>.
  const isPrimitive = isAllowedFilterPrimitive(element.name);
  const isMergeNode = element.name === 'feMergeNode';
  const insideFilter = parent?.name === 'filter';
  const insideMerge = parent?.name === 'feMerge';
  if (insideFilter && !isPrimitive) {
    return fail(collected.errors, 'SVG_FORBIDDEN_ELEMENT',
      `<${element.name}> is not an allowed filter primitive; <filter> may hold only ${[...ALLOWED_FILTER_PRIMITIVES].join(', ')}.`, element.span);
  }
  // A primitive sits in <filter>; the one exception is <feMergeNode>, which
  // sits in <feMerge> and nowhere else.
  const legalPrimitivePlace = insideFilter || (isMergeNode && insideMerge);
  if (isPrimitive && !legalPrimitivePlace) {
    return fail(collected.errors, 'SVG_FORBIDDEN_ELEMENT',
      `<${element.name}> is a filter primitive and must sit ${isMergeNode ? 'directly inside <feMerge>' : 'directly inside <filter>'}.`, element.span);
  }
  if (insideMerge && !isMergeNode) {
    return fail(collected.errors, 'SVG_FORBIDDEN_ELEMENT',
      `<${element.name}> is not allowed inside <feMerge>; it may hold only <feMergeNode>.`, element.span);
  }
  if (isMergeNode && !insideMerge) {
    return fail(collected.errors, 'SVG_FORBIDDEN_ELEMENT',
      '<feMergeNode> is only allowed directly inside <feMerge>.', element.span);
  }
  if (!insideFilter && !insideMerge && !isAllowedElement(element.name)) {
    return fail(collected.errors, 'SVG_FORBIDDEN_ELEMENT',
      `<${element.name}> is not allowed. A frozen scene is static vector only: shapes, paths, text, gradients, a few filters, clipping and masking.`, element.span);
  }

  const allowed = allowedAttributesFor(element.name);
  const normalized = collected.elements[collected.elements.length - 1];
  if (normalized === undefined) return;
  // The root always carries the SVG namespace in the canonical form, whether
  // or not the author wrote it. As a standalone document — which is what a
  // frozen asset is when an <image> loads it — an <svg> without xmlns is not
  // an SVG document at all, and a strict rasterizer reads it as having no
  // root node. (My own tests missed this for a round: this library's parser
  // does not care about namespaces, so only a real renderer caught it.)
  if (element.name === 'svg') normalized.attributes.set('xmlns', SVG_NAMESPACE);
  const edges: Edge[] = [];
  for (const attribute of element.attributes) {
    if (attribute.name === 'xmlns') {
      if (element.name !== 'svg') {
        fail(collected.errors, 'SVG_FORBIDDEN_ATTRIBUTE', 'xmlns is only allowed on the <svg> root.', attribute.span);
        continue;
      }
      if (attribute.value !== SVG_NAMESPACE) {
        fail(collected.errors, 'SVG_FORBIDDEN_ATTRIBUTE', `xmlns must be "${SVG_NAMESPACE}".`, attribute.span);
      }
      continue;
    }
    if (!allowed.has(attribute.name)) {
      const hint = attribute.name.startsWith('on') ? ' (event handlers are not allowed)'
        : attribute.name === 'style' ? ' (inline CSS is not allowed; use presentation attributes)'
          : attribute.name === 'href' || attribute.name === 'xlink:href' ? ' (references must be url(#id) inside this document)'
            : attribute.name === 'class' ? ' (there is no stylesheet; class means nothing here)'
              : '';
      fail(collected.errors, 'SVG_FORBIDDEN_ATTRIBUTE',
        `${element.name}[${attribute.name}] is not an allowed attribute${hint}.`, attribute.span);
      continue;
    }
    const outcome = normalizeAttributeValue(attribute.name, attribute.value, {
      element: element.name,
      onReference: (target) => edges.push({ attribute: attribute.name, target, span: attribute.span }),
      recordId: (id) => collected.ids.set(id, element),
      idExists: (id) => collected.ids.has(id),
    }, attribute.span);
    if ('error' in outcome) {
      collected.errors.push(outcome.error);
      continue;
    }
    if (outcome.value.length > 0) normalized.attributes.set(attribute.name, outcome.value);
  }
  if (edges.length > 0) collected.outgoing.set(element, edges);

  if (element.name === 'path') collected.paths += 1;
  for (const attribute of normalized.attributes.entries()) {
    if (attribute[0] === 'd') {
      collected.pathCommands += (attribute[1].match(/[MmZzLlHhVvCcSsQqTtAa]/gu) ?? []).length;
    }
  }
  for (const child of element.children) {
    if (child.kind === 'text') {
      collected.textLength += child.value.length;
      continue;
    }
    walk(child, depth + 1, element, collected);
  }
}

function checkReferences(collected: Collected, errors: SanitizeError[]): void {
  for (const [element, edges] of collected.outgoing) {
    for (const edge of edges) {
      const target = collected.ids.get(edge.target);
      if (target === undefined) {
        fail(errors, 'SVG_DANGLING_REFERENCE',
          `${element.name}[${edge.attribute}]: url(#${edge.target}) refers to an id that is not declared in this document.`, edge.span);
        continue;
      }
      // What each reference kind may point at.
      const expectedKind: Record<string, string[]> = {
        'clip-path': ['clipPath'],
        mask: ['mask'],
        filter: ['filter'],
        'marker-start': ['marker'],
        'marker-mid': ['marker'],
        'marker-end': ['marker'],
      };
      const expected = expectedKind[edge.attribute];
      if (expected !== undefined && !expected.includes(target.name)) {
        fail(errors, 'SVG_REFERENCE_TYPE_MISMATCH',
          `${element.name}[${edge.attribute}]: url(#${edge.target}) must point at a <${expected.join('|')}>, but it points at <${target.name}>.`, edge.span);
      }
      // Paint references may point at a gradient or a pattern, never a filter or a mask.
      if (edge.attribute === 'fill' || edge.attribute === 'stroke') {
        if (target.name !== 'linearGradient' && target.name !== 'radialGradient' && target.name !== 'pattern') {
          fail(errors, 'SVG_REFERENCE_TYPE_MISMATCH',
            `${element.name}[${edge.attribute}]: url(#${edge.target}) must point at a gradient or pattern, but it points at <${target.name}>.`, edge.span);
          continue;
        }
      }
    }
  }
  // Cycles through filter / mask / clip-path.
  const graph = new Map<XmlElement, Edge[]>();
  for (const [element, edges] of collected.outgoing) {
    const cyclable = edges.filter((edge) => CYCLABLE_REFERENCES.has(edge.attribute));
    if (cyclable.length > 0) graph.set(element, cyclable);
  }
  const state = new Map<XmlElement, 1 | 2>();
  const visit = (node: XmlElement): boolean => {
    const marked = state.get(node);
    if (marked === 2) return false;
    if (marked === 1) return true;
    state.set(node, 1);
    for (const edge of graph.get(node) ?? []) {
      const target = collected.ids.get(edge.target);
      if (target !== undefined && visit(target)) return true;
    }
    state.set(node, 2);
    return false;
  };
  for (const node of graph.keys()) {
    state.clear();
    if (visit(node)) {
      fail(errors, 'SVG_REFERENCE_CYCLE', 'filter, mask or clip-path references form a cycle; a cycle makes the rendered result undefined.');
      return;
    }
  }
}

export function validateDocument(root: XmlElement): ValidateOutcome {
  const errors: SanitizeError[] = [];
  if (root.name !== 'svg') {
    return { ok: false, errors: [{ code: 'SVG_ROOT_NOT_SVG', message: `the root element is <${root.name}>, not <svg>.`, line: root.span.line, column: root.span.column }] };
  }
  const viewBoxAttribute = root.attributes.find((attribute) => attribute.name === 'viewBox');
  if (viewBoxAttribute === undefined) {
    return { ok: false, errors: [{ code: 'SVG_NO_VIEWBOX', message: 'the <svg> root has no viewBox. A frozen scene needs a fixed intrinsic coordinate system: add viewBox="minX minY width height".', line: root.span.line, column: root.span.column }] };
  }
  const collected: Collected = {
    errors, elements: [], ids: new Map(), outgoing: new Map(), paths: 0, pathCommands: 0, textLength: 0,
  };
  walk(root, 0, undefined, collected);
  checkReferences(collected, errors);
  if (collected.pathCommands > BUDGET.maxPathCommands) {
    fail(errors, 'SVG_BUDGET_EXCEEDED', `path commands: ${collected.pathCommands}, limit ${BUDGET.maxPathCommands}.`);
  }
  if (collected.textLength > BUDGET.maxTextLength) {
    fail(errors, 'SVG_BUDGET_EXCEEDED', `text length: ${collected.textLength} characters, limit ${BUDGET.maxTextLength}.`);
  }
  if (errors.length > 0) return { ok: false, errors };
  const viewBox = root.attributes.find((attribute) => attribute.name === 'viewBox');
  const box = viewBox?.value.split(/[\s,]+/u).map(Number) ?? [0, 0, 0, 0];
  return {
    ok: true,
    document: {
      root, elements: collected.elements, ids: new Set(collected.ids.keys()),
      viewBox: { minX: box[0] ?? 0, minY: box[1] ?? 0, width: box[2] ?? 0, height: box[3] ?? 0 },
      stats: { elements: collected.elements.length, paths: collected.paths },
    },
  };
}

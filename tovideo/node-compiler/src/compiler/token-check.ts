import type { Diagnostic } from '../contract/diagnostics.js';
import { diagnostic } from '../contract/diagnostics.js';
import type { NodeSpec } from '../contract/node.js';
import type { ExpandedStyle } from '../contract/style.js';
import { RADIUS_TOKENS, SPACING_SCALES, STROKE_TOKENS } from '../contract/vocabulary.js';

type TokenKind = 'spacing' | 'radius' | 'strokeWidth';

function allowedFor(kind: TokenKind): readonly string[] {
  switch (kind) {
    case 'spacing': return SPACING_SCALES;
    case 'radius': return RADIUS_TOKENS;
    case 'strokeWidth': return STROKE_TOKENS;
  }
}

function tableFor(style: ExpandedStyle, kind: TokenKind): Record<string, number> | undefined {
  switch (kind) {
    case 'spacing': return style.tokens.spacing;
    case 'radius': return style.tokens.radius;
    case 'strokeWidth': return style.tokens.strokeWidth;
  }
}

/**
 * Preflight for semantic style tokens. It runs immediately after style
 * expansion, before measurement or layout: a token that the active style
 * cannot resolve is an explicit capability error, never a silent fallback.
 * Numeric values bypass every table and are never inspected further.
 */
export function checkStyleTokens(spec: NodeSpec, style: ExpandedStyle): Diagnostic[] {
  const diagnostics: Diagnostic[] = [];
  const reported = new Set<string>();
  const styleRef = `${style.ref.name}@${style.ref.version}`;

  const check = (kind: TokenKind, value: unknown, path: string): void => {
    if (value === undefined) return;
    if (typeof value === 'number') return;
    if (typeof value !== 'string') {
      diagnostics.push(diagnostic({
        code: 'INTENT_TYPE',
        phase: 'intent',
        path,
        message: `Expected a number or ${kind} token.`,
      }));
      return;
    }
    const allowed = allowedFor(kind);
    if (!allowed.includes(value)) {
      diagnostics.push(diagnostic({
        code: 'INTENT_ENUM',
        phase: 'intent',
        path,
        message: `Unsupported ${kind} token "${value}".`,
        detail: `Allowed: ${allowed.join(', ')}.`,
      }));
      return;
    }
    const table = tableFor(style, kind);
    if (table?.[value] !== undefined) return;
    const key = `${kind}:${value}`;
    if (reported.has(key)) return;
    reported.add(key);
    diagnostics.push(diagnostic({
      code: 'STYLE_TOKEN_UNAVAILABLE',
      phase: 'capability',
      path: '$.style',
      message: `Style "${styleRef}" cannot resolve ${kind} token "${value}".`,
      detail: `Style "${styleRef}" declares no ${kind} table for token "${value}" (used at ${path}).`,
    }));
  };

  check('spacing', spec.layout.gap, '$.layout.gap');
  check('spacing', spec.layout.padding, '$.layout.padding');
  for (const group of spec.groups) {
    check('spacing', group.layout.gap, `$.children.${group.id}.layout.gap`);
    check('spacing', group.layout.padding, `$.children.${group.id}.layout.padding`);
  }
  for (const element of spec.elements) {
    check('radius', element.style.radius, `$.children.${element.id}.radius`);
    check('strokeWidth', element.style.strokeWidth, `$.children.${element.id}.strokeWidth`);
  }
  for (const relation of spec.relations) {
    check('strokeWidth', relation.style.strokeWidth, `$.relations.${relation.id}.strokeWidth`);
  }
  return diagnostics;
}

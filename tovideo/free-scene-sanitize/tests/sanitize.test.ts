import { describe, expect, it } from 'vitest';

import { sanitizeSvg } from '../src/index.js';

/** A representative stage scene: gradient, glow filter, shapes, text. */
const STAGE = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540">
  <defs>
    <linearGradient id="sky" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0" stop-color="#1a1033"/><stop offset="100%" stop-color="#3b1d5e"/>
    </linearGradient>
    <filter id="glow" x="-50%" y="-50%" width="200%" height="200%">
      <feGaussianBlur stdDeviation="8" result="b"/>
      <feMerge><feMergeNode in="b"/><feMergeNode in="SourceGraphic"/></feMerge>
    </filter>
  </defs>
  <rect x="0" y="0" width="1280" height="540" fill="url(#sky)"/>
  <circle cx="640" cy="270" r="60.0" fill="#FFD70080" filter="url(#glow)" opacity="0.90"/>
  <text x="640" y="120" font-size="64" text-anchor="middle" fill="white">LIVE</text>
</svg>`;

const ok = (source: string) => {
  const result = sanitizeSvg(source);
  if (!result.ok) throw new Error(`expected ok, got ${JSON.stringify(result.errors)}`);
  return result;
};
const codes = (source: string) => {
  const result = sanitizeSvg(source);
  return result.ok ? [] : result.errors.map((error) => error.code);
};
const hashOf = (source: string) => ok(source).hash;
const withRoot = (body: string) => `<svg viewBox="0 0 10 10">${body}</svg>`;

describe('a real scene passes and is stable', () => {
  it('sanitizes the stage scene', () => {
    const result = ok(STAGE);
    expect(result.hash).toMatch(/^[0-9a-f]{64}$/u);
    expect(result.stats.elements).toBe(13);
    expect(result.svg.endsWith('\n')).toBe(true);
    expect(result.svg.endsWith('\n\n')).toBe(false);
  });

  it('produces the same hash 100 times in a row', () => {
    const first = hashOf(STAGE);
    for (let i = 0; i < 100; i += 1) expect(hashOf(STAGE)).toBe(first);
  });
});

describe('same semantics, different typing -> the same hash', () => {
  const base = hashOf(STAGE);

  it('attribute order', () => {
    expect(hashOf(STAGE.replace(
      'x="640" y="120" font-size="64" text-anchor="middle" fill="white"',
      'fill="white" text-anchor="middle" font-size="64" y="120" x="640"',
    ))).toBe(base);
  });

  it('single vs double quotes', () => {
    expect(hashOf(STAGE.replace('fill="white"', "fill='white'"))).toBe(base);
  });

  it('comments, xml declaration, blank lines', () => {
    expect(hashOf(`<?xml version="1.0"?>\n<!-- hi -->\n${STAGE.replace(/\n/gu, '\n\n\n')}`)).toBe(base);
  });

  it('number spelling: 60.0 / .5 / 0.50', () => {
    expect(hashOf(STAGE.replace('r="60.0"', 'r="60"'))).toBe(base);
    expect(hashOf(STAGE.replace('opacity="0.90"', 'opacity=".9"'))).toBe(base);
  });

  it('colour spelling: named / short hex / rgb() / hsl()', () => {
    expect(hashOf(STAGE.replace('fill="white"', 'fill="#FFF"'))).toBe(base);
    expect(hashOf(STAGE.replace('fill="white"', 'fill="rgb(255,255,255)"'))).toBe(base);
    expect(hashOf(STAGE.replace('fill="white"', 'fill="hsl(0,0%,100%)"'))).toBe(base);
    expect(hashOf(STAGE.replace('fill="white"', 'fill="rgb(100% 100% 100%)"'))).toBe(base);
  });

  it('a float that only LOOKS different: 0.1 + 0.2', () => {
    const a = hashOf(withRoot('<circle cx="5" cy="5" r="0.3" fill="red"/>'));
    const b = hashOf(withRoot(`<circle cx="5" cy="5" r="${0.1 + 0.2}" fill="red"/>`));
    expect(b).toBe(a);
  });

  it('an identity transform equals no transform', () => {
    const plain = hashOf(STAGE);
    expect(hashOf(STAGE.replace('<circle ', '<circle transform="scale(1.0)" '))).toBe(plain);
    expect(hashOf(STAGE.replace('<circle ', '<circle transform="translate(0,0)" '))).toBe(plain);
    expect(hashOf(STAGE.replace('<circle ', '<circle transform="matrix(1,0,0,1,0,0)" '))).toBe(plain);
  });

  it('a changed value changes the hash', () => {
    expect(hashOf(STAGE.replace('cy="270"', 'cy="271"'))).not.toBe(base);
  });
});

describe('what is refused, and with which code', () => {
  const cases: [string, string, string][] = [
    ['<script>', STAGE.replace('</svg>', '<script>alert(1)</script></svg>'), 'SVG_FORBIDDEN_ELEMENT'],
    ['an event handler', STAGE.replace('<circle ', '<circle onclick="alert(1)" '), 'SVG_FORBIDDEN_ATTRIBUTE'],
    ['<foreignObject>', STAGE.replace('</svg>', '<foreignObject width="10" height="10"/></svg>'), 'SVG_FORBIDDEN_ELEMENT'],
    ['<animate>', STAGE.replace('</svg>', '<animate attributeName="x" from="0" to="1" dur="1s"/></svg>'), 'SVG_FORBIDDEN_ELEMENT'],
    ['<set>', STAGE.replace('</svg>', '<set attributeName="x" to="1"/></svg>'), 'SVG_FORBIDDEN_ELEMENT'],
    ['<use href>', STAGE.replace('</svg>', '<use href="#sky"/></svg>'), 'SVG_FORBIDDEN_ELEMENT'],
    ['<image href=http>', STAGE.replace('</svg>', '<image href="http://evil/x.png" width="10" height="10"/></svg>'), 'SVG_FORBIDDEN_ELEMENT'],
    ['an external url() paint', STAGE.replace('fill="url(#sky)"', 'fill="url(http://evil/x.svg#g)"'), 'SVG_EXTERNAL_REFERENCE'],
    ['a data: url() paint', STAGE.replace('fill="url(#sky)"', 'fill="url(data:image/svg+xml;base64,AA)"'), 'SVG_EXTERNAL_REFERENCE'],
    ['a file: url()', STAGE.replace('fill="url(#sky)"', 'fill="url(file:///etc/passwd)"'), 'SVG_EXTERNAL_REFERENCE'],
    ['a style attribute', STAGE.replace('fill="white"', 'fill="white" style="fill:red"'), 'SVG_FORBIDDEN_ATTRIBUTE'],
    ['a <style> element', STAGE.replace('</svg>', '<style>text{fill:red}</style></svg>'), 'SVG_FORBIDDEN_ELEMENT'],
    ['currentColor', STAGE.replace('fill="white"', 'fill="currentColor"'), 'SVG_COLOR_INVALID'],
    ['a colour that is not one', STAGE.replace('fill="white"', 'fill="notacolor"'), 'SVG_COLOR_INVALID'],
    ['no viewBox', STAGE.replace(' viewBox="0 0 1280 540"', ''), 'SVG_NO_VIEWBOX'],
    ['a viewBox with zero width', STAGE.replace('viewBox="0 0 1280 540"', 'viewBox="0 0 0 540"'), 'SVG_VIEWBOX_INVALID'],
    ['a dangling url(#id)', STAGE.replace('fill="url(#sky)"', 'fill="url(#nope)"'), 'SVG_DANGLING_REFERENCE'],
    ['a reference to the wrong kind', STAGE.replace('fill="url(#sky)"', 'fill="url(#glow)"'), 'SVG_REFERENCE_TYPE_MISMATCH'],
    ['an invalid transform', STAGE.replace('<circle ', '<circle transform="scale(2" '), 'SVG_TRANSFORM_INVALID'],
    ['an unknown transform function', STAGE.replace('<circle ', '<circle transform="foo(1)" '), 'SVG_TRANSFORM_INVALID'],
    ['<feImage>', STAGE.replace('</filter>', '<feImage href="http://evil/x.png"/></filter>'), 'SVG_FORBIDDEN_ELEMENT'],
    ['<feTurbulence>', STAGE.replace('</filter>', '<feTurbulence baseFrequency="0.1"/></filter>'), 'SVG_FORBIDDEN_ELEMENT'],
    ['a data-* attribute (allow-list, not deny-list)', STAGE.replace('<circle ', '<circle data-foo="bar" '), 'SVG_FORBIDDEN_ATTRIBUTE'],
    ['class', STAGE.replace('<circle ', '<circle class="hero" '), 'SVG_FORBIDDEN_ATTRIBUTE'],
    ['a filter primitive outside <filter>', STAGE.replace('</defs>', '<feGaussianBlur stdDeviation="1"/></defs>'), 'SVG_FORBIDDEN_ELEMENT'],
    ['a non-primitive inside <filter>', STAGE.replace('</filter>', '<rect width="1" height="1"/></filter>'), 'SVG_FORBIDDEN_ELEMENT'],
    ['an empty document', '', 'SVG_EMPTY'],
    ['whitespace only', '   \n  ', 'SVG_EMPTY'],
  ];

  for (const [label, source, code] of cases) {
    it(`refuses ${label}`, () => {
      const found = codes(source);
      expect(found).toContain(code);
    });
  }
});

describe('reference integrity', () => {
  const filterPair = (a: string, b: string) => withRoot(`<defs>${a}${b}</defs><rect width="10" height="10" filter="url(#a)"/>`);
  const blur = '<feGaussianBlur stdDeviation="1"/>';

  it('refuses a filter cycle a -> b -> a', () => {
    const source = filterPair(
      `<filter id="a" filter="url(#b)">${blur}</filter>`,
      `<filter id="b" filter="url(#a)">${blur}</filter>`,
    );
    expect(codes(source)).toContain('SVG_REFERENCE_CYCLE');
  });

  it('refuses a longer cycle and a self-reference', () => {
    const three = withRoot(`<defs>
      <filter id="a" filter="url(#b)">${blur}</filter>
      <filter id="b" filter="url(#c)">${blur}</filter>
      <filter id="c" filter="url(#a)">${blur}</filter></defs>`);
    expect(codes(three)).toContain('SVG_REFERENCE_CYCLE');
    expect(codes(filterPair(`<filter id="a" filter="url(#a)">${blur}</filter>`, ''))).toContain('SVG_REFERENCE_CYCLE');
  });

  it('accepts a chain, which is not a cycle', () => {
    const source = filterPair(
      `<filter id="a" filter="url(#b)">${blur}</filter>`,
      `<filter id="b">${blur}</filter>`,
    );
    expect(ok(source).hash).toMatch(/^[0-9a-f]{64}$/u);
  });

  it('refuses a duplicate id', () => {
    expect(codes(withRoot('<rect id="a" width="1" height="1"/><circle id="a" r="1"/>'))).toContain('SVG_DUPLICATE_ID');
  });
});

describe('containers that hold other elements', () => {
  it('mask, clipPath, pattern and marker keep their content', () => {
    const source = `<svg viewBox="0 0 10 10"><defs>
      <mask id="m" maskUnits="userSpaceOnUse" x="0" y="0" width="10" height="10"><rect width="10" height="10" fill="white"/></mask>
      <clipPath id="c"><circle cx="5" cy="5" r="4"/></clipPath>
      <pattern id="p" patternUnits="userSpaceOnUse" width="4" height="4"><rect width="2" height="2" fill="red"/></pattern>
      <marker id="mk" markerWidth="4" markerHeight="4" refX="2" refY="2"><circle cx="2" cy="2" r="2" fill="blue"/></marker>
      </defs>
      <g clip-path="url(#c)" mask="url(#m)"><rect width="10" height="10" fill="url(#p)"/>
      <line x1="0" y1="0" x2="10" y2="10" stroke="black" marker-end="url(#mk)"/></g></svg>`;
    const result = ok(source);
    expect(result.stats.elements).toBe(13);
    expect(result.svg).toContain('marker-end="url(#mk)"');
    // x="0" y="0" on the mask are KEPT: the default is -10%, not 0.
    expect(result.svg).toContain('<mask height="10" id="m" maskUnits="userSpaceOnUse" width="10" x="0" y="0">');
  });
});

describe('budgets', () => {
  it('refuses a path with too many commands', () => {
    const d = Array.from({ length: 50_001 }, (_, i) => `L${i} ${i}`).join(' ');
    expect(codes(withRoot(`<path d="M0 0 ${d}"/>`))).toContain('SVG_BUDGET_EXCEEDED');
  });
  it('refuses nesting deeper than the limit', () => {
    const deep = withRoot('<g>'.repeat(65) + '<rect width="1" height="1"/>' + '</g>'.repeat(65));
    expect(codes(deep)).toContain('SVG_BUDGET_EXCEEDED');
  });
  it('refuses more elements than the limit', () => {
    const many = Array.from({ length: 2001 }, (_, i) => `<rect x="${i}" width="1" height="1"/>`).join('');
    expect(codes(withRoot(many))).toContain('SVG_BUDGET_EXCEEDED');
  });
});

describe('parser robustness: malformed input never throws', () => {
  const malformed = [
    '', ' ', '<', '<svg', '<svg>', '<svg><g></svg>', '<svg><g></h></svg>', '<svg a="1" a="2"/>',
    '<svg a=1/>', '<svg a/>', '<svg/><svg/>', '<svg a="unterminated', '<svg>&xxe;</svg>',
    '<!DOCTYPE svg [<!ENTITY x "y">]><svg/>', '<svg>&lt;</svg', '<svg><![CDATA[abc</svg>',
    '\uFFFD\uFFFD', '<svg>\u0000</svg>', '<svg a="\u0000"/>',
  ];
  for (const [index, source] of malformed.entries()) {
    it(`case ${index} is refused, not thrown`, () => {
      const result = sanitizeSvg(source);
      expect(result.ok).toBe(false);
      if (!result.ok) expect(result.errors[0]?.code).toMatch(/^SVG_/u);
    });
  }
});

describe('characters XML forbids are refused wherever they are written', () => {
  // A real hole, found by a hostile-input scan. The tokenizer checked the
  // character REFERENCES (&#xD800; was refused) but not the same characters
  // written directly in the source: a document containing a NUL was
  // accepted and frozen. Two cases above already contained a NUL and passed —
  // they were refused for another reason (no viewBox), so the test never
  // noticed. Here every document is legal except for the one character.
  const legal = (body: string) => `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">${body}</svg>`;
  const forbidden: Array<[string, string]> = [
    ['NUL in text', 'a\u0000b'],
    ['SOH in text', 'a\u0001b'],
    ['escape in text', 'a\u001Bb'],
    ['NUL in a CDATA section', '<![CDATA[a\u0000b]]>'],
    ['NUL in a comment', '<!-- \u0000 -->'],
    ['a lone high surrogate in text', 'a\uD800b'],
    ['a lone low surrogate in text', 'a\uDC00b'],
    ['U+FFFE', 'a\uFFFEb'],
  ];
  for (const [label, body] of forbidden) {
    it(`refuses ${label}`, () => {
      const result = sanitizeSvg(legal(body));
      expect(result.ok).toBe(false);
      if (!result.ok) {
        expect(result.errors[0]?.code).toBe('SVG_NOT_WELL_FORMED');
        expect(result.errors[0]?.message).toMatch(/not allowed in XML \(U\+[0-9A-F]{4}\)/u);
        expect(result.errors[0]?.line).toBe(1);
      }
    });
  }
  it('says where the character is', () => {
    const result = sanitizeSvg(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">\n  <desc>a\u0000b</desc></svg>`);
    if (!result.ok) {
      expect(result.errors[0]?.line).toBe(2);
      expect(result.errors[0]?.column).toBe(10);
    }
  });
  it('still accepts the characters XML allows, however odd', () => {
    for (const char of ['\u007F', '\u202E', '\t', '\n', '\r', 'é', '中', '😀']) {
      expect(sanitizeSvg(legal(`a${char}b`)).ok).toBe(true);
    }
  });
});

describe('canonicalization must not change what the picture says', () => {
  // Every case here is a bug that really happened. They got past 65 green
  // tests and a mutation test, because those tests judged the output with
  // this library's own parser — which does not care about namespaces and
  // never compared a picture. Only a real rasterizer, and looking at the
  // image, found them.
  const svgOf = (body: string) => ok(`<svg viewBox="0 0 10 10">${body}</svg>`).svg;

  it('always writes the SVG namespace on the root', () => {
    // Without xmlns a standalone SVG is not an SVG document; resvg reports
    // "the document does not have a root node".
    expect(svgOf('<rect width="1" height="1"/>')).toContain('xmlns="http://www.w3.org/2000/svg"');
    expect(ok('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"/>').svg)
      .toContain('xmlns="http://www.w3.org/2000/svg"');
  });

  it('keeps a zero that is not the default: opacity', () => {
    // stop-opacity="0" is fully transparent; omitted means fully opaque.
    // Dropping it turned a soft glow's rim into a solid disc.
    const svg = svgOf('<defs><radialGradient id="g"><stop offset="0" stop-color="red" stop-opacity="0.8"/><stop offset="1" stop-color="red" stop-opacity="0"/></radialGradient></defs><rect width="1" height="1" fill="url(#g)" opacity="0" fill-opacity="0"/>');
    expect(svg).toContain('stop-opacity="0"');
    expect(svg).toContain('opacity="0"');
    expect(svg).toContain('fill-opacity="0"');
  });

  it('keeps a zero that is not the default: gradient direction', () => {
    // x2="0" makes a linear gradient vertical; omitted means 100%, i.e.
    // horizontal. Dropping it rotated every vertical gradient.
    const svg = svgOf('<defs><linearGradient id="v" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="black"/><stop offset="1" stop-color="white"/></linearGradient></defs><rect width="1" height="1" fill="url(#v)"/>');
    expect(svg).toContain('x2="0"');
    expect(svg).toContain('y2="1"');
  });

  it('still omits a zero that IS the default', () => {
    const svg = svgOf('<line x1="0" y1="0" x2="10" y2="10" stroke="black"/><rect x="0" y="0" width="1" height="1"/>');
    expect(svg).not.toMatch(/\bx1="0"/u);
    expect(svg).not.toMatch(/\bx="0"/u);
    expect(svg).toContain('x2="10"');
  });

  it('keeps a zero that is not the default: the mask region', () => {
    // <mask x> defaults to -10% whatever maskUnits says (the units only say
    // how -10% is measured), so x="0" pins a region the default does not.
    // Dropping it grew the mask and let a fade run further down the frame.
    const svg = svgOf('<defs><mask id="m" maskUnits="userSpaceOnUse" x="0" y="0" width="10" height="10"><rect width="10" height="10"/></mask></defs><rect width="10" height="10" mask="url(#m)"/>');
    expect(svg).toMatch(/<mask[^>]*\sx="0"(?=\s|>)/u);
    expect(svg).toMatch(/<mask[^>]*\sy="0"(?=\s|>)/u);
    // ... while the same attributes on a graphics element are still omitted.
    expect(svg).not.toMatch(/<rect[^>]*\sx="0"/u);
  });

  it('writes no layout whitespace inside <text> and <tspan>', () => {
    // Between "b" and <tspan> a newline is content: the renderer collapses it
    // to one space and shifts the span. Text elements are never laid out.
    const svg = svgOf('<text x="1" y="5" font-size="4">ab<tspan x="3" dy="4">cd</tspan></text>');
    expect(svg).toContain('>ab<tspan dy="4" x="3">cd</tspan></text>');
    // A leading and a trailing space are content too, and survive collapsed.
    const spaced = svgOf('<text x="1" y="5" font-size="4">  a  b  </text>');
    expect(spaced).toMatch(/> a b </u);
  });

  it('keeps stroke-width="0" and font-size="0" (their defaults are not 0)', () => {
    const svg = svgOf('<line x1="1" y1="1" x2="9" y2="9" stroke="black" stroke-width="0"/><text x="1" y="5" font-size="0">a</text>');
    expect(svg).toContain('stroke-width="0"');
    expect(svg).toContain('font-size="0"');
  });
});

describe('a zero that is not the default: filter primitives', () => {
  it('keeps dx="0" on feDropShadow (its default is 2)', () => {
    // An explicit 0 cancels the default offset; dropping it moved the shadow.
    const svg = ok(`<svg viewBox="0 0 10 10"><defs><filter id="s"><feDropShadow dx="0" dy="0" stdDeviation="1"/></filter></defs><rect width="1" height="1" filter="url(#s)"/></svg>`).svg;
    expect(svg).toContain('dx="0"');
    expect(svg).toContain('dy="0"');
  });

  it('still omits dx="0" on text (its default is 0)', () => {
    const svg = ok('<svg viewBox="0 0 10 10"><text x="1" y="5" dx="0" dy="0">a</text></svg>').svg;
    expect(svg).not.toMatch(/\bdx="0"/u);
    expect(svg).not.toMatch(/\bdy="0"/u);
  });
});

describe('a zero that is not the default: a tspan position', () => {
  // Found by a systematic scan (every numeric attribute on every element at
  // 14 edge values, judged by raster equality). None of the hand-written
  // samples had it: each wrote a non-zero x on its tspan. `tspan` shares the
  // attribute NAMES x/y with `text`, but not their defaults.
  const svgOf = (body: string) => ok(`<svg viewBox="0 0 10 10">${body}</svg>`).svg;

  it('keeps x="0" and y="0" on a <tspan>', () => {
    // An omitted x on a tspan means "continue after the preceding text", not
    // "go to x=0": a different layout mode. `ab<tspan x="0">cd</tspan>` draws
    // "ab" then "cd" back at the left; with the x dropped it draws "abcd".
    const svg = svgOf('<text x="5" y="5" font-size="2">ab<tspan x="0" y="0">cd</tspan></text>');
    expect(svg).toMatch(/<tspan x="0" y="0">/u);
  });

  it('keeps any explicit position on a <tspan>, and still omits 0 on <text>', () => {
    const svg = svgOf('<text x="0" y="0" font-size="2">a<tspan x="0">b</tspan></text>');
    expect(svg).toMatch(/<text font-size="2">a<tspan x="0">b<\/tspan><\/text>/u);
  });

  it('still omits a zero shift (dx/dy), which is no shift on a tspan too', () => {
    const svg = svgOf('<text x="5" y="5" font-size="2">a<tspan dx="0" dy="0">b</tspan></text>');
    expect(svg).not.toMatch(/d[xy]="0"/u);
  });
});

import { describe, expect, it } from 'vitest';

import {
  decodeXmlEntities,
  MalformedSvgError,
  NotAnSvgError,
  parseViewBox,
  readRootSvgTag,
} from '../src/svg-root.js';

/**
 * These tests need no other package: the root-tag reader is this package's
 * own, and everything the freeze reads off an SVG goes through it. A wrong
 * reading here would attach the wrong intrinsic size to an asset or let a
 * mismatched scene through, so each way of being fooled is pinned.
 */

function viewBoxOf(svg: string): string | undefined {
  return readRootSvgTag(svg).attributes.get('viewBox');
}

function expectMalformed(svg: string, match: RegExp): void {
  expect(() => readRootSvgTag(svg)).toThrowError(MalformedSvgError);
  expect(() => readRootSvgTag(svg)).toThrow(match);
}

describe('readRootSvgTag: the ordinary cases', () => {
  it('reads attributes from a plain root', () => {
    const tag = readRootSvgTag('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540"></svg>');
    expect(tag.attributes.get('viewBox')).toBe('0 0 1280 540');
    expect(tag.attributes.get('xmlns')).toBe('http://www.w3.org/2000/svg');
  });

  it('reads a self-closing root', () => {
    expect(viewBoxOf('<svg viewBox="0 0 10 20"/>')).toBe('0 0 10 20');
  });

  it('accepts single quotes and whitespace around "=", the separators SVG allows', () => {
    expect(viewBoxOf("<svg viewBox = '0 0 1 2' />")).toBe('0 0 1 2');
  });

  it('skips an XML declaration, a comment and a DOCTYPE before the root', () => {
    const svg = [
      '\n  ',
      '<?xml version="1.0" encoding="UTF-8"?>',
      '<!-- drawn by an agent -->',
      '<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd">',
      '<svg viewBox="0 0 3 4"></svg>',
    ].join('\n');
    expect(viewBoxOf(svg)).toBe('0 0 3 4');
  });

  it('skips more than one comment, including one that mentions a tag', () => {
    expect(viewBoxOf('<!-- <svg viewBox="0 0 9 9"> --><!-- second --><svg viewBox="0 0 1 1"/>')).toBe('0 0 1 1');
  });

  it('accepts a namespace prefix on the root name', () => {
    expect(viewBoxOf('<svg:svg xmlns:svg="http://www.w3.org/2000/svg" viewBox="0 0 5 6"/>')).toBe('0 0 5 6');
  });

  it('is case-sensitive about the element name: <SVG> is not <svg>', () => {
    expect(() => readRootSvgTag('<SVG viewBox="0 0 1 1"/>')).toThrowError(NotAnSvgError);
  });

  it('reports a non-svg root instead of reading into it', () => {
    expect(() => readRootSvgTag('<g viewBox="0 0 1 1"><svg viewBox="0 0 2 2"/></g>'))
      .toThrowError(NotAnSvgError);
  });
});

describe('readRootSvgTag: it must read the ROOT viewBox, not a lookalike', () => {
  it('ignores a viewBox on a nested element when the root has none', () => {
    // The whole point of reading the root tag rather than searching the text.
    expect(viewBoxOf('<svg><svg viewBox="0 0 7 8"/></svg>')).toBeUndefined();
  });

  it('does not mistake a viewBox written inside a comment for one', () => {
    expect(viewBoxOf('<svg><!-- viewBox="0 0 7 8" --></svg>')).toBeUndefined();
  });

  it('does not mistake a viewBox in text content or CDATA for one', () => {
    expect(viewBoxOf('<svg><text>viewBox="0 0 7 8"</text></svg>')).toBeUndefined();
    expect(viewBoxOf('<svg><desc><![CDATA[viewBox="0 0 7 8"]]></desc></svg>')).toBeUndefined();
  });

  it('does not mistake an attribute that merely starts with "viewBox" for it', () => {
    expect(viewBoxOf('<svg viewBoxExtra="0 0 7 8"/>')).toBeUndefined();
  });

  it('stops at the end of the root start tag', () => {
    // viewBox on a child must never override the root's.
    expect(viewBoxOf('<svg viewBox="0 0 1 2"><rect viewBox="0 0 9 9"/></svg>')).toBe('0 0 1 2');
  });
});

describe('readRootSvgTag: malformed input is an error, never a guess', () => {
  it('rejects an empty document', () => {
    expectMalformed('', /No root element/u);
  });

  it('rejects a document that is only a comment', () => {
    expectMalformed('<!-- nothing here -->', /No root element/u);
  });

  it('rejects an unterminated comment before the root', () => {
    expectMalformed('<!-- never closed <svg viewBox="0 0 1 1"/>', /Unterminated comment/u);
  });

  it('rejects an unterminated root start tag', () => {
    expectMalformed('<svg viewBox="0 0 1 1"', /not terminated/u);
  });

  it('rejects an attribute with no value', () => {
    expectMalformed('<svg viewBox></svg>', /has no value/u);
  });

  it('rejects stray content between attributes, whichever message names it', () => {
    // A bare word after the attributes is either an attribute without a value
    // or junk; both are refused. Only the refusal is asserted, because which
    // of the two messages applies is a detail of how the tag is walked.
    expect(() => readRootSvgTag('<svg viewBox="0 0 1 1" junk></svg>')).toThrowError(MalformedSvgError);
    expect(() => readRootSvgTag('<svg viewBox="0 0 1 1" "orphan"></svg>')).toThrowError(MalformedSvgError);
  });

  it('rejects an unterminated quoted value', () => {
    expectMalformed('<svg viewBox="0 0 1 1></svg>', /not terminated/u);
  });

  it('rejects a duplicate attribute instead of silently keeping one', () => {
    // XML forbids duplicates. Picking one would make the intrinsic size depend
    // on which one came last.
    expectMalformed('<svg viewBox="0 0 1 1" viewBox="0 0 9 9"/>', /more than once/u);
  });

  it('rejects text before the root element', () => {
    expectMalformed('hello<svg viewBox="0 0 1 1"/>', /Unexpected character/u);
  });

  it('rejects a DOCTYPE with an internal subset', () => {
    // An internal subset can define entities that expand; it is refused outright.
    expectMalformed('<!DOCTYPE svg [ <!ENTITY a "b"> ]><svg viewBox="0 0 1 1"/>', /internal subset/u);
  });
});

describe('parseViewBox', () => {
  it('accepts the four-number forms the SVG specification allows', () => {
    expect(parseViewBox('0 0 1280 540')).toEqual({ x: 0, y: 0, width: 1280, height: 540 });
    expect(parseViewBox('0,0,1280,540')).toEqual({ x: 0, y: 0, width: 1280, height: 540 });
    expect(parseViewBox(' 0 , 0 1280  540 ')).toEqual({ x: 0, y: 0, width: 1280, height: 540 });
    expect(parseViewBox('-10 -20 30.5 40.25')).toEqual({ x: -10, y: -20, width: 30.5, height: 40.25 });
    expect(parseViewBox('.5 .5 1e2 1E2')).toEqual({ x: 0.5, y: 0.5, width: 100, height: 100 });
  });

  it('rejects the wrong number of parts', () => {
    expect(() => parseViewBox('0 0 1280')).toThrow(/4 numbers/u);
    expect(() => parseViewBox('0 0 1280 540 9')).toThrow(/4 numbers/u);
    expect(() => parseViewBox('')).toThrow(/4 numbers/u);
  });

  it('rejects things that are not numbers', () => {
    for (const bad of ['0 0 abc 5', '0 0 1e 5', '0 0 NaN 5', '0 0 Infinity 5', '0 0 0x10 5', '0 0 1,2 3 4']) {
      expect(() => parseViewBox(bad), bad).toThrow(MalformedSvgError);
    }
  });

  it('rejects non-finite results rather than passing them on', () => {
    // Each part parses as a number, but the value cannot be used.
    expect(() => parseViewBox('0 0 1e999 5')).toThrow(/not a finite number/u);
  });
});

describe('decodeXmlEntities', () => {
  it('decodes the five predefined entities and numeric references', () => {
    expect(decodeXmlEntities('a&lt;b&gt;c&amp;d&quot;e&apos;f')).toBe('a<b>c&d"e\'f');
    expect(decodeXmlEntities('&#65;&#x42;')).toBe('AB');
  });

  it('leaves an entity it cannot resolve untouched', () => {
    expect(decodeXmlEntities('&custom;')).toBe('&custom;');
    expect(decodeXmlEntities('&#xZZ;')).toBe('&#xZZ;');
  });

  it('does not decode a bare ampersand', () => {
    expect(decodeXmlEntities('Tom & Jerry')).toBe('Tom & Jerry');
  });
});

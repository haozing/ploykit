/**
 * Minimal, purpose-built reader for the root `<svg>` start tag.
 *
 * Why not an XML parser: the input here has already been through the
 * sanitizer, which owns parsing. This module only has to read four numbers
 * off the root element reliably, and it must not be fooled by the same
 * attribute name appearing in a nested element, a comment, a CDATA section
 * or the text content of the document.
 */

export interface RootSvgTag {
  /** Attribute values of the root start tag, decoded XML entities, keyed by name. */
  attributes: Map<string, string>;
}

/** The root element name is not `<svg>`. */
export class NotAnSvgError extends Error {
  override readonly name = 'NotAnSvgError';
}

/** No well-formed root start tag was found. */
export class MalformedSvgError extends Error {
  override readonly name = 'MalformedSvgError';
  constructor(message: string) {
    super(message);
  }
}

function isWhitespace(code: number): boolean {
  return code === 0x20 || code === 0x09 || code === 0x0a || code === 0x0d;
}

function isNameStart(code: number): boolean {
  return (code >= 0x41 && code <= 0x5a)
    || (code >= 0x61 && code <= 0x7a)
    || code === 0x5f
    || code === 0x3a
    || code >= 0x80;
}

function isNameChar(code: number): boolean {
  return isNameStart(code)
    || (code >= 0x30 && code <= 0x39)
    || code === 0x2d
    || code === 0x2e;
}

export function decodeXmlEntities(value: string): string {
  // Only the five predefined XML entities plus numeric character references.
  // Anything else (e.g. a custom `&foo;`) is left verbatim: there is no DTD to
  // resolve it against, and inventing a value would be wrong.
  return value.replace(/&(?:#x([0-9a-fA-F]+)|#([0-9]+)|(lt|gt|amp|quot|apos));/gu, (whole, hex, dec, named) => {
    if (named !== undefined) {
      switch (named) {
        case 'lt': return '<';
        case 'gt': return '>';
        case 'amp': return '&';
        case 'quot': return '"';
        case 'apos': return "'";
        default: return whole;
      }
    }
    const codePoint = Number.parseInt(hex ?? dec ?? '', hex !== undefined ? 16 : 10);
    if (!Number.isFinite(codePoint) || codePoint > 0x10ffff || (codePoint >= 0xd800 && codePoint <= 0xdfff)) {
      return whole;
    }
    return String.fromCodePoint(codePoint);
  });
}

/**
 * Scans past `<?...?>`, `<!--...-->`, `<!DOCTYPE ...>` and their leading
 * whitespace. Returns the index of the first `<` that is not markup of these
 * kinds, or -1 when the document holds nothing but them.
 */
function skipProlog(source: string, from: number): number {
  let index = from;
  while (index < source.length) {
    if (isWhitespace(source.charCodeAt(index))) {
      index += 1;
      continue;
    }
    if (source.charCodeAt(index) !== 0x3c) {
      throw new MalformedSvgError(`Unexpected character at index ${index} before the root element.`);
    }
    if (source.startsWith('<?', index)) {
      const end = source.indexOf('?>', index + 2);
      if (end < 0) throw new MalformedSvgError('Unterminated XML declaration or processing instruction.');
      index = end + 2;
      continue;
    }
    if (source.startsWith('<!--', index)) {
      const end = source.indexOf('-->', index + 4);
      if (end < 0) throw new MalformedSvgError('Unterminated comment.');
      index = end + 3;
      continue;
    }
    if (source.startsWith('<!', index)) {
      // DOCTYPE (internal subset in brackets not supported on purpose: the
      // sanitizer is expected to have removed it) or a stray declaration.
      const bracket = source.indexOf('[', index);
      const close = source.indexOf('>', index);
      if (close < 0) throw new MalformedSvgError('Unterminated markup declaration.');
      if (bracket >= 0 && bracket < close) {
        throw new MalformedSvgError('A DOCTYPE with an internal subset is not a frozen scene.');
      }
      index = close + 1;
      continue;
    }
    return index;
  }
  return -1;
}

function localName(qualified: string): string {
  const colon = qualified.indexOf(':');
  return colon < 0 ? qualified : qualified.slice(colon + 1);
}

function isSvgName(qualified: string): boolean {
  // `svg` and `svg:svg` are accepted. Namespace validation is the
  // sanitizer's job; a prefix that resolves to something else would have
  // been rejected there.
  return localName(qualified) === 'svg';
}

/**
 * Parses the root start tag of `source` and returns its attributes. Throws
 * `MalformedSvgError` when no root start tag can be read, and `NotAnSvgError`
 * when the root element is not `<svg>`.
 */
export function readRootSvgTag(source: string): RootSvgTag {
  const start = skipProlog(source, 0);
  if (start < 0 || source.charCodeAt(start) !== 0x3c) {
    throw new MalformedSvgError('No root element.');
  }
  let index = start + 1;
  if (index >= source.length || !isNameStart(source.charCodeAt(index))) {
    throw new MalformedSvgError('Malformed root element.');
  }
  let nameEnd = index;
  while (nameEnd < source.length && isNameChar(source.charCodeAt(nameEnd))) nameEnd += 1;
  const name = source.slice(index, nameEnd);
  if (!isSvgName(name)) {
    throw new NotAnSvgError(`Root element is <${name}>, not <svg>.`);
  }

  const attributes = new Map<string, string>();
  index = nameEnd;
  while (index < source.length) {
    const code = source.charCodeAt(index);
    if (code === 0x3e) {
      return { attributes };
    }
    if (source.startsWith('/>', index)) {
      // Self-closing root: valid, an empty document.
      return { attributes };
    }
    if (isWhitespace(code)) {
      index += 1;
      continue;
    }
    if (!isNameStart(code)) {
      throw new MalformedSvgError(`Unexpected character in the <svg> start tag at index ${index}.`);
    }
    let attributeEnd = index;
    while (attributeEnd < source.length && isNameChar(source.charCodeAt(attributeEnd))) attributeEnd += 1;
    const attributeName = source.slice(index, attributeEnd);
    index = attributeEnd;
    while (index < source.length && isWhitespace(source.charCodeAt(index))) index += 1;
    if (source.charCodeAt(index) !== 0x3d) {
      throw new MalformedSvgError(`Attribute "${attributeName}" on the root <svg> has no value.`);
    }
    index += 1;
    while (index < source.length && isWhitespace(source.charCodeAt(index))) index += 1;
    const quote = source.charCodeAt(index);
    if (quote !== 0x22 && quote !== 0x27) {
      throw new MalformedSvgError(`Attribute "${attributeName}" on the root <svg> is not quoted.`);
    }
    const valueEnd = source.indexOf(String.fromCharCode(quote), index + 1);
    if (valueEnd < 0) {
      throw new MalformedSvgError(`Attribute "${attributeName}" on the root <svg> is not terminated.`);
    }
    if (attributes.has(attributeName)) {
      throw new MalformedSvgError(`Attribute "${attributeName}" appears more than once on the root <svg>.`);
    }
    attributes.set(attributeName, decodeXmlEntities(source.slice(index + 1, valueEnd)));
    index = valueEnd + 1;
  }
  throw new MalformedSvgError('The <svg> start tag is not terminated.');
}

const NUMBER = /^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/u;

/**
 * Splits a viewBox value into four finite numbers. The SVG specification
 * allows commas and/or whitespace between the numbers.
 */
export function parseViewBox(value: string): { x: number; y: number; width: number; height: number } {
  const parts = value.trim().split(/[\s,]+/u).filter((part) => part.length > 0);
  if (parts.length !== 4) {
    throw new MalformedSvgError(`viewBox must have 4 numbers, received ${parts.length}.`);
  }
  const numbers = parts.map((part) => {
    if (!NUMBER.test(part)) {
      throw new MalformedSvgError(`viewBox contains "${part}", which is not a number.`);
    }
    const parsed = Number(part);
    if (!Number.isFinite(parsed)) {
      throw new MalformedSvgError(`viewBox contains "${part}", which is not a finite number.`);
    }
    return parsed;
  });
  return { x: numbers[0] ?? 0, y: numbers[1] ?? 0, width: numbers[2] ?? 0, height: numbers[3] ?? 0 };
}

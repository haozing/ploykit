/**
 * The element grammar over the cursor: start tags, attributes, nesting.
 *
 * What is rejected as not well-formed, on purpose:
 *   - a DOCTYPE (the only way to declare entities) and any other `<!...`
 *     declaration except CDATA and comments;
 *   - names containing ":" (namespace prefixes), because the only legal
 *     namespace is SVG and prefixed names are how `xlink:href` arrives;
 *   - an attribute without a value, with an unquoted value, or duplicated;
 *   - more than one root element or content after the root.
 */

import {
  Cursor,
  fail,
  isXmlWhitespace,
  readComment,
  readProcessingInstruction,
  readReference,
} from './cursor.js';
import type { SourceSpan } from './cursor.js';

export interface XmlAttribute {
  name: string;
  value: string;
  span: SourceSpan;
}

export type XmlContent = XmlElement | XmlText;

export interface XmlElement {
  kind: 'element';
  name: string;
  attributes: XmlAttribute[];
  children: XmlContent[];
  span: SourceSpan;
}

export interface XmlText {
  kind: 'text';
  /** Text with references and predefined entities resolved. */
  value: string;
}

export type ParseOutcome =
  | { ok: true; root: XmlElement }
  | { ok: false; problem: { message: string; span: SourceSpan } };

function isQuote(char: string): boolean {
  return char === '"' || char === "'";
}

function readAttributeValue(cursor: Cursor): string {
  const quote = cursor.advance();
  let value = '';
  for (;;) {
    if (cursor.eof) fail('unterminated attribute value', cursor.back());
    const char = cursor.peek();
    if (char === quote) {
      cursor.advance();
      return value;
    }
    if (char === '<') fail('"<" is not allowed inside an attribute value', cursor.ahead());
    value += char === '&' ? readReference(cursor) : cursor.advance();
  }
}

function readCdata(cursor: Cursor): XmlText {
  let value = '';
  for (;;) {
    if (cursor.eof) fail('unterminated CDATA section', cursor.back());
    if (cursor.consume(']]>')) return { kind: 'text', value };
    value += cursor.advance();
  }
}

/** Reads text content up to the next markup character. */
function readText(cursor: Cursor): XmlText {
  let value = '';
  for (;;) {
    if (cursor.eof) return { kind: 'text', value };
    const char = cursor.peek();
    if (char === '<') return { kind: 'text', value };
    if (char === '&') {
      value += readReference(cursor);
      continue;
    }
    // "]]>" must not appear literally in content.
    if (char === ']' && cursor.startsWith(']]>')) fail('"]]>” is not allowed in content', cursor.ahead());
    value += cursor.advance();
  }
}

function mergeAdjacentText(children: XmlContent[]): XmlContent[] {
  const merged: XmlContent[] = [];
  for (const child of children) {
    const previous = merged[merged.length - 1];
    if (child.kind === 'text' && previous?.kind === 'text') {
      merged[merged.length - 1] = { kind: 'text', value: previous.value + child.value };
    } else {
      merged.push(child);
    }
  }
  return merged;
}

function readElement(cursor: Cursor): XmlElement {
  const span = cursor.ahead();
  cursor.advance(); // <
  const name = cursor.readName();
  if (name.includes(':')) fail(`namespace prefix is not allowed in element <${name}>`, span);
  const attributes: XmlAttribute[] = [];
  let selfClosing = false;
  for (;;) {
    cursor.skipWhitespace();
    if (cursor.eof) fail(`unexpected end of document inside <${name}>`, span);
    if (cursor.consume('/>')) {
      selfClosing = true;
      break;
    }
    if (cursor.consume('>')) break;
    const attrSpan = cursor.ahead();
    const attrName = cursor.readName();
    if (attrName.includes(':')) {
      fail(`namespace prefix is not allowed in attribute "${attrName}"`, attrSpan);
    }
    if (attributes.some((other) => other.name === attrName)) {
      fail(`duplicate attribute "${attrName}"`, attrSpan);
    }
    cursor.skipWhitespace();
    if (!cursor.consume('=')) fail(`attribute "${attrName}" must have a value`, attrSpan);
    cursor.skipWhitespace();
    if (!isQuote(cursor.peek())) fail(`the value of "${attrName}" must be quoted`, cursor.ahead());
    attributes.push({ name: attrName, value: readAttributeValue(cursor), span: attrSpan });
  }
  const children: XmlContent[] = [];
  if (selfClosing) return { kind: 'element', name, attributes, children, span };

  for (;;) {
    if (cursor.eof) fail(`element <${name}> is never closed`, span);
    if (cursor.consume('</')) {
      const closeSpan = cursor.ahead();
      const closeName = cursor.readName();
      if (closeName !== name) {
        fail(`mismatched closing tag: <${name}> is closed by </${closeName}>`, closeSpan);
      }
      cursor.skipWhitespace();
      if (!cursor.consume('>')) fail('expected ">" after the closing tag name', cursor.ahead());
      return { kind: 'element', name, attributes, children: mergeAdjacentText(children), span };
    }
    if (cursor.consume('<!--')) readComment(cursor);
    else if (cursor.consume('<![CDATA[')) children.push(readCdata(cursor));
    else if (cursor.consume('<?')) readProcessingInstruction(cursor);
    else if (cursor.consume('<!')) fail('DOCTYPE and declarations are not allowed', cursor.back(2));
    else if (cursor.startsWith('<')) children.push(readElement(cursor));
    else children.push(readText(cursor));
  }
}

/** Skips what may precede or follow the root element: whitespace, comments, PIs. */
function skipMisc(cursor: Cursor): boolean {
  for (;;) {
    if (cursor.eof) return false;
    if (cursor.consume('<?')) {
      readProcessingInstruction(cursor);
    } else if (cursor.consume('<!--')) {
      readComment(cursor);
    } else if (isXmlWhitespace(cursor.peek())) {
      cursor.advance();
    } else {
      return true;
    }
  }
}

/**
 * Characters XML 1.0 forbids anywhere in a document: C0 controls except
 * tab, line feed and carriage return, U+FFFE and U+FFFF, and — not XML but
 * equally not text — a lone surrogate, which is not a character at all and
 * cannot even be encoded as UTF-8 without turning into something else.
 *
 * XML's own Char production is usually enforced by the tokenizer, on
 * characters that arrive one at a time. That is where this check was at
 * first (a character reference such as `&#xD800;` was refused correctly), and
 * it let the same character written DIRECTLY in the source go through: a
 * document containing a NUL was accepted, frozen into an asset, and handed
 * to the browser, which does not say what it does with such a document.
 * So the whole source is swept once, up front, before anything is parsed.
 */
const FORBIDDEN_CHARACTERS = /[\u0000-\u0008\u000B\u000C\u000E-\u001F\uD800-\uDFFF\uFFFE\uFFFF]/u;

/** `U+0000` — names a code point in an error message. */
function describeCodePoint(char: string): string {
  return `U+${char.codePointAt(0)?.toString(16).toUpperCase().padStart(4, '0') ?? '?'}`;
}

/** Where in the source the character at `index` sits, as a line and column. */
function positionOf(source: string, index: number): SourceSpan {
  const before = source.slice(0, index);
  return { line: (before.match(/\n/gu) ?? []).length + 1, column: index - before.lastIndexOf('\n') };
}

/**
 * Parses one document. Never throws for malformed input: the result is either
 * the root element or the first problem found.
 */
export function parseXml(source: string): ParseOutcome {
  // A UTF-8 BOM is not part of the document.
  const cursor = new Cursor(source.charCodeAt(0) === 0xfeff ? source.slice(1) : source);
  try {
    const forbidden = FORBIDDEN_CHARACTERS.exec(source);
    if (forbidden !== null) {
      fail(`the document contains a character that is not allowed in XML (${describeCodePoint(forbidden[0])})`, positionOf(source, forbidden.index));
    }
    if (!skipMisc(cursor) || !cursor.startsWith('<')) {
      fail('no root element', cursor.ahead());
    }
    if (cursor.startsWith('<!')) fail('DOCTYPE and declarations are not allowed', cursor.ahead());
    const root = readElement(cursor);
    // Only misc may follow the root; a second root is content after the root.
    if (skipMisc(cursor) && !cursor.eof) {
      fail('content after the end of the root element', cursor.ahead());
    }
    return { ok: true, root };
  } catch (error) {
    if (error instanceof Error && error.name === 'XmlSyntaxError') {
      const problem = (error as Error & { problem: { message: string; span: SourceSpan } }).problem;
      return { ok: false, problem };
    }
    return { ok: false, problem: { message: String(error), span: { line: 1, column: 1 } } };
  }
}

/**
 * The parser cursor and the reference reader: everything that advances through
 * the source text. Kept apart from the element grammar so each file stays
 * small enough to read in one go.
 */

export interface SourceSpan {
  line: number;
  column: number;
}

export interface ParseProblem {
  message: string;
  span: SourceSpan;
}

export class XmlSyntaxError extends Error {
  readonly problem: ParseProblem;

  constructor(message: string, span: SourceSpan) {
    super(`${message} (line ${span.line}, column ${span.column})`);
    this.name = 'XmlSyntaxError';
    this.problem = { message, span };
  }
}

export function fail(message: string, span: SourceSpan): never {
  throw new XmlSyntaxError(message, span);
}

export function isXmlWhitespace(char: string): boolean {
  return char === ' ' || char === '\t' || char === '\n' || char === '\r';
}

const NAME_START = /[A-Za-z_]/u;
const NAME_CHAR = /[A-Za-z0-9_.-]/u;

/** Tracks line and column (1-based) while consuming a document. */
export class Cursor {
  readonly source: string;
  #index = 0;
  #line = 1;
  #column = 1;

  constructor(source: string) {
    this.source = source;
  }

  get eof(): boolean {
    return this.#index >= this.source.length;
  }

  peek(): string {
    return this.source[this.#index] ?? '';
  }

  startsWith(text: string): boolean {
    return this.source.startsWith(text, this.#index);
  }

  /** The position just before the current character. */
  back(offset = 0): SourceSpan {
    return { line: this.#line, column: Math.max(1, this.#column - offset) };
  }

  /** The position `offset` columns ahead of the current character. */
  ahead(offset = 0): SourceSpan {
    return { line: this.#line, column: this.#column + offset };
  }

  advance(): string {
    const char = this.source[this.#index] ?? '';
    this.#index += 1;
    if (char === '\n') {
      this.#line += 1;
      this.#column = 1;
    } else {
      this.#column += 1;
    }
    return char;
  }

  skip(distance: number): void {
    for (let i = 0; i < distance; i += 1) this.advance();
  }

  skipWhitespace(): void {
    while (!this.eof && isXmlWhitespace(this.peek())) this.advance();
  }

  /** Advances past `text` when the cursor is on it. */
  consume(text: string): boolean {
    if (!this.startsWith(text)) return false;
    this.skip(text.length);
    return true;
  }

  readName(): string {
    if (this.eof || !NAME_START.test(this.peek())) fail('expected a name', this.ahead());
    let name = '';
    while (!this.eof && NAME_CHAR.test(this.peek())) name += this.advance();
    return name;
  }
}

const PREDEFINED_ENTITIES: ReadonlyMap<string, string> = new Map([
  ['lt', '<'],
  ['gt', '>'],
  ['amp', '&'],
  ['apos', "'"],
  ['quot', '"'],
]);

function codePointToString(code: number): string | undefined {
  // XML 1.0 Char production.
  const legal = code === 0x9 || code === 0xa || code === 0xd
    || (code >= 0x20 && code <= 0xd7ff)
    || (code >= 0xe000 && code <= 0xfffd)
    || (code >= 0x10000 && code <= 0x10ffff);
  return legal ? String.fromCodePoint(code) : undefined;
}

/**
 * Reads `&name;`, `&#ddd;` or `&#xhhh;` at the cursor. Only the five
 * predefined entities exist (a DTD cannot be declared), so any other named
 * reference refers to nothing and is an error.
 */
export function readReference(cursor: Cursor): string {
  const start = cursor.ahead();
  cursor.advance(); // &
  let body = '';
  while (!cursor.eof && cursor.peek() !== ';') body += cursor.advance();
  if (cursor.eof) fail('unterminated entity reference', start);
  cursor.advance(); // ;
  if (body.startsWith('#')) {
    const hex = body[1]?.toLowerCase() === 'x';
    const digits = hex ? body.slice(2) : body.slice(1);
    if (digits.length === 0 || !/^[0-9a-f]+$/iu.test(digits)) {
      fail('invalid character reference', start);
    }
    const code = Number.parseInt(digits, hex ? 16 : 10);
    const resolved = codePointToString(code);
    if (resolved === undefined) fail('character reference is not a valid XML character', start);
    return resolved;
  }
  const predefined = PREDEFINED_ENTITIES.get(body);
  if (predefined === undefined) fail(`undefined entity "&${body};"`, start);
  return predefined;
}

/** Reads a comment; the cursor is just past `<!--`. */
export function readComment(cursor: Cursor): void {
  for (;;) {
    if (cursor.eof) fail('unterminated comment', cursor.back());
    if (cursor.consume('-->')) return;
    cursor.advance();
  }
}

/** Reads a processing instruction or the XML declaration; the cursor is just past `<?`. */
export function readProcessingInstruction(cursor: Cursor): void {
  for (;;) {
    if (cursor.eof) fail('unterminated processing instruction', cursor.back());
    if (cursor.consume('?>')) return;
    cursor.advance();
  }
}

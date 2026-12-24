/** Public result types of the sanitizer. */

export interface SanitizeError {
  code: string;
  message: string;
  line?: number;
  column?: number;
}

export interface SanitizeStats {
  elements: number;
  paths: number;
  bytes: number;
  /** Harmless material that was dropped: comments, XML declaration, default-valued attributes. */
  removed: string[];
}

export type SanitizeResult =
  | { ok: true; svg: string; hash: string; stats: SanitizeStats }
  | { ok: false; errors: SanitizeError[] };

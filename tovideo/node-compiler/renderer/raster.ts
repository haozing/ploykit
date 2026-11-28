/**
 * Shared rasterization helper for tools that need selected frames instead of a
 * full render. The renderer itself uses the same resvg options and the same
 * font-file resolution.
 *
 * Font semantics: a non-empty `fontFiles` list is a *closed* font set. System
 * fonts are not loaded, so the output depends only on the supplied bytes. An
 * empty/omitted list keeps the historical behaviour (system fonts only).
 */

import { accessSync, constants, statSync } from 'node:fs';
import { isAbsolute, resolve } from 'node:path';

import { Resvg, type ResvgRenderOptions } from '@resvg/resvg-js';

export interface RasterizedSvg {
  width: number;
  height: number;
  png: Buffer;
  /** Raw RGBA, cached so callers never touch the `pixels` getter repeatedly. */
  rgba: Buffer;
}

export interface RasterizeSvgOptions {
  /**
   * Absolute TTF/OTF/TTC paths. Non-empty => closed font set, system fonts
   * disabled. Must match the measurement provider's font set.
   */
  fontFiles?: readonly string[];
}

function errorCode(cause: unknown): string {
  if (cause !== null && typeof cause === 'object' && 'code' in cause) {
    return String((cause as { code: unknown }).code);
  }
  return cause instanceof Error ? cause.message : String(cause);
}

/**
 * Validates and canonicalizes `fontFiles` for resvg.
 *
 * resvg-js silently ignores missing font files, so this preflight is the only
 * place a bad path becomes a loud error. Returns `undefined` for an empty list.
 */
export function resolveRenderFontFiles(
  fontFiles?: readonly string[],
): string[] | undefined {
  if (fontFiles === undefined || fontFiles.length === 0) return undefined;

  const paths = [...new Set(fontFiles.map((input) => {
    if (typeof input !== 'string' || input.length === 0) {
      throw new Error('fontFiles entries must be non-empty strings.');
    }
    if (!isAbsolute(input)) {
      throw new Error(
        `Font file paths must be absolute, got "${input}". Resolve the path before rendering.`,
      );
    }
    return resolve(input);
  }))].sort();

  for (const path of paths) {
    let info;
    try {
      info = statSync(path);
    } catch (cause) {
      throw new Error(`Font file not found or inaccessible: ${path} (${errorCode(cause)}).`);
    }
    if (!info.isFile()) {
      throw new Error(`Font file is not a regular file: ${path}.`);
    }
    try {
      accessSync(path, constants.R_OK);
    } catch (cause) {
      throw new Error(`Font file is not readable: ${path} (${errorCode(cause)}).`);
    }
  }
  return paths;
}

/** Maps a canonical font-file list to the matching resvg font options. */
export function resvgFontOptions(
  fontFiles?: readonly string[],
): NonNullable<ResvgRenderOptions['font']> {
  if (fontFiles === undefined || fontFiles.length === 0) {
    return { loadSystemFonts: true };
  }
  return { loadSystemFonts: false, fontFiles: [...fontFiles] };
}

export function rasterizeSvg(
  svg: string,
  options: RasterizeSvgOptions = {},
): RasterizedSvg {
  const fontFiles = resolveRenderFontFiles(options.fontFiles);
  const image = new Resvg(svg, {
    fitTo: { mode: 'original' },
    font: resvgFontOptions(fontFiles),
    logLevel: 'error',
  }).render();
  const rgba = image.pixels;
  return {
    width: image.width,
    height: image.height,
    png: image.asPng(),
    rgba,
  };
}

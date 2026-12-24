import type { CaptionCue } from 'video-composer';
import { layoutCaptionLines } from 'video-composer';

import { attribute, escapeHtml, num, seconds } from './html.js';

export interface CaptionBand {
  /**
   * Distance from the canvas bottom edge to the caption block's bottom edge,
   * in pixels (full-canvas coordinates). With the declared title-safe policy
   * (10%–90%), portrait projects pass `10% of height` so captions end on the
   * 90% line. `undefined` keeps the historical `bottom:6%` baseline.
   */
  bottomOffset: number;
  /** Wrap width limit in display columns is derived from the viewport; maxLines defaults to 2. */
  maxLines?: number;
}

export interface CaptionHtmlOptions {
  captions: readonly CaptionCue[];
  fps: number;
  viewport: { width: number; height: number };
  /** Optional safe-band placement; omit for the historical baseline. */
  captionBand?: CaptionBand;
}

/** DOM id of a caption clip. Single source for the HTML and the violation map. */
export function captionDomId(captionId: string): string {
  return `caption-${captionId.replace(/[^A-Za-z0-9_-]/gu, '_')}`;
}

export function captionsHtml(input: CaptionHtmlOptions): string {
  const maxColumns = Math.max(12, Math.floor((input.viewport.width * 0.8) / 32));
  const maxLines = input.captionBand?.maxLines ?? 2;
  // Captions ARE the tenants of the declared caption band: without this opt-out
  // the `--caption-zone` gate would flag the captions themselves. Main content
  // keeps the collision rule (plan Task 6, audit A5).
  const allowCaptionZone = ' data-layout-allow-caption-zone="true"';
  return input.captions.map((cue) => {
    const lines = layoutCaptionLines(cue.text, { maxLines, maxColumns });
    const duration = (cue.window.end - cue.window.start) / input.fps;
    const bottom = input.captionBand !== undefined
      ? `bottom:${num(input.captionBand.bottomOffset)}px`
      : 'bottom:6%';
    return `<div class="clip caption"${allowCaptionZone} id="${attribute(captionDomId(cue.id))}" data-caption-id="${attribute(cue.id)}" data-start="${seconds(cue.window.start, input.fps)}" data-duration="${num(duration)}" data-track-index="90" style="position:absolute;left:50%;${bottom};transform:translateX(-50%);z-index:50;max-width:80%;text-align:center;font-family:'Inter','Noto Sans CJK SC',sans-serif;font-size:${num(Math.max(18, input.viewport.width * 0.028))}px;line-height:1.25;color:#ffffff;background:rgba(15,20,25,0.72);padding:10px 18px;border-radius:8px;text-shadow:0 1px 2px rgba(0,0,0,0.6)">${lines.map((line) => escapeHtml(line)).join('<br>')}</div>`;
  }).join('\n');
}

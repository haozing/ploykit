import type { AudioClipPlan, VideoArtifact } from 'video-composer';

import { attribute, num, seconds } from './html.js';

export function audioAssetsHtml(
  video: VideoArtifact,
  assets: Record<string, string>,
  fps: number,
): string {
  return video.audio.map((clip, index) => {
    const source = assets[clip.assetId];
    const duration = (clip.window.end - clip.window.start) / fps;
    const sourceStart = clip.sourceStartSeconds.numerator / clip.sourceStartSeconds.denominator;
    const baseVolume = clip.volume[0]?.value ?? 1;
    const volume = clip.volume.length > 1 ? 1 : baseVolume;
    const trackIndex = clip.role === 'music' ? 90 : clip.role === 'effect' ? 70 + index : 80 + index;
    if (source === undefined) {
      return `<!-- missing audio asset ${attribute(clip.assetId)} -->`;
    }
    return `<audio class="clip" id="audio-${attribute(clip.id.replace(/[^A-Za-z0-9_-]/gu, '_'))}" data-audio-id="${attribute(clip.id)}" src="${attribute(source)}" data-start="${seconds(clip.window.start, fps)}" data-duration="${num(duration)}" data-media-start="${num(sourceStart)}" data-volume="${num(volume)}" data-track-index="${trackIndex}"></audio>`;
  }).join('\n');
}

export function audioTimelineLines(audio: readonly AudioClipPlan[], fps: number): string[] {
  const lines: string[] = [];
  for (const clip of audio) {
    const id = `audio-${clip.id.replace(/[^A-Za-z0-9_-]/gu, '_')}`;
    const points = [...clip.volume].sort((left, right) => left.frame - right.frame);
    if (points.length === 0) continue;
    const first = points[0];
    if (first === undefined) continue;
    lines.push(`tl.set(${JSON.stringify(`#${id}`)},{volume:${num(first.value)}},0);`);
    for (const point of points) {
      const time = point.frame / fps;
      lines.push(`tl.set(${JSON.stringify(`#${id}`)},{volume:${num(point.value)}},${num(time)});`);
    }
  }
  return lines;
}

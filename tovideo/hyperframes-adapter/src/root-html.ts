import type { VideoArtifact } from 'video-composer';

import { attribute, inlineJson, num } from './html.js';
import { audioAssetsHtml, audioTimelineLines } from './media-html.js';
import { sceneCompositionPath } from './scene-file.js';

function sceneHostId(index: number): string {
  return `host-${index}`;
}

function transitionLines(video: VideoArtifact, fps: number, width: number): string[] {
  const hostBySceneId = new Map(
    video.scenes.map((scene, index) => [scene.id, sceneHostId(index)] as const),
  );
  const lines: string[] = [];
  for (const transition of video.transitions) {
    for (const track of transition.motion.tracks) {
      const match = /^scene\.(.+)\.(opacity|translateX|progress)$/u.exec(track.target);
      if (match === null) continue;
      const sceneId = match[1] as string;
      const property = match[2] as string;
      const resolvedHost = hostBySceneId.get(sceneId);
      if (resolvedHost === undefined) continue;
      const host = JSON.stringify(`#${resolvedHost}`);
      const first = track.keys[0];
      if (first === undefined) continue;
      const mapValue = (value: number): number => (
        property === 'translateX' ? value * width : value
      );
      const domProperty = property === 'progress' ? '--wipe'
        : property === 'translateX' ? 'x'
          : 'opacity';
      const setup = property === 'progress'
        ? `gsap.set(${host},{clipPath:"inset(0 calc((1 - var(--wipe,1)) * 100%) 0 0)", "--wipe":1});`
        : '';
      if (setup.length > 0) lines.push(setup);
      // CSS custom properties (`--wipe`) are not valid bare JS object keys;
      // serialize the property name so every generated statement parses.
      const quotedProperty = JSON.stringify(domProperty);
      lines.push(`gsap.set(${host},{${quotedProperty}:${num(mapValue(first.value))}});`);
      for (let index = 0; index < track.keys.length; index += 1) {
        const key = track.keys[index];
        if (key === undefined) continue;
        const time = key.frame / fps;
        if (time > 0) {
          lines.push(`tl.set(${host},{${quotedProperty}:${num(mapValue(key.value))}},${num(time)});`);
        }
        const next = track.keys[index + 1];
        if (next === undefined) continue;
        const nextTime = next.frame / fps;
        lines.push(
          `tl.to(${host},{${quotedProperty}:${num(mapValue(next.value))},duration:${num(Math.max(0, nextTime - time))},ease:"none"},${num(time)});`,
        );
      }
    }
  }
  return lines;
}

export function renderRootHtml(input: {
  video: VideoArtifact;
  assets: Record<string, string>;
  captions: string;
  fps: number;
  /** Precomputed scene id -> project-relative composition path. */
  sceneFiles?: ReadonlyMap<string, string>;
}): string {
  const { video, fps } = input;
  const totalSeconds = video.frameCount / fps;
  const sceneHosts = video.scenes.map((scene, index) => {
    const start = scene.window.start / fps;
    const duration = (scene.window.end - scene.window.start) / fps;
    const id = sceneHostId(index);
    const composition = input.sceneFiles?.get(scene.id) ?? sceneCompositionPath(scene.id);
    return `<div id="${attribute(id)}" class="clip scene-host" data-scene-id="${attribute(scene.id)}" data-composition-id="${attribute(scene.id)}" data-composition-src="${attribute(composition)}" data-start="${num(start)}" data-duration="${num(duration)}" data-playback-start="0" data-track-index="${index}" style="position:absolute;left:0;top:0;width:${num(video.viewport.width)}px;height:${num(video.viewport.height)}px;z-index:${index + 1};isolation:isolate"></div>`;
  }).join('\n');
  const audio = audioAssetsHtml(video, input.assets, fps);
  const script = [
    '(function () {',
    'const gsap = window.gsap;',
    'const tl = gsap.timeline({ paused: true });',
    ...transitionLines(video, fps, video.viewport.width),
    ...audioTimelineLines(video.audio, fps),
    `tl.to({value:0},{value:1,duration:${num(totalSeconds)},ease:"none"},0);`,
    `window.__timelines[${inlineJson(video.videoId)}] = tl;`,
    '})();',
  ].join('\n');
  return `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<title>${attribute(video.videoId)}</title>
<style>
  html, body { margin: 0; padding: 0; background: #ffffff; }
  #root { position: relative; width: ${num(video.viewport.width)}px; height: ${num(video.viewport.height)}px; overflow: hidden; isolation: isolate; }
  .scene-host { transform-origin: 50% 50%; }
  .caption { box-sizing: border-box; }
</style>
<script src="assets/gsap.js"></script>
</head>
<body>
<div id="root" data-composition-id="${attribute(video.videoId)}" data-start="0" data-width="${num(video.viewport.width)}" data-height="${num(video.viewport.height)}" data-duration="${num(totalSeconds)}">
${sceneHosts}
${input.captions}
${audio}
<script>${script}</script>
</div>
</body>
</html>`;
}

import type { ArtifactBundle } from 'semantic-node-compiler/artifacts';
import type { MotionTrack } from 'semantic-node-compiler';
import { parseMotionTarget } from 'semantic-node-compiler';

import { cssId, inlineJson, num } from './html.js';

interface MotionContext {
  prefix: string;
  frameOffset: number;
  fps: number;
  viewportWidth: number;
  lines: string[];
}

function selector(id: string): string {
  return JSON.stringify(`#${id}`);
}

interface TargetRef {
  id: string;
  relationLength?: number;
  relation?: ArtifactBundle['artifact']['scene']['relations'][number];
}

function targetElement(
  artifact: ArtifactBundle['artifact'],
  base: string,
  prefix: string,
): TargetRef | undefined {
  if (artifact.scene.elements.some((element) => element.id === base)) {
    return { id: `${prefix}${cssId(base)}` };
  }
  if (artifact.scene.instances.some((instance) => instance.id === base)) {
    return { id: `${prefix}instance-${cssId(base)}` };
  }
  const relation = artifact.scene.relations.find((candidate) => candidate.id === base);
  if (relation !== undefined) {
    const lineId = relation.strokePattern === 'dashed'
      ? `${prefix}rel-${cssId(base)}-mask-line`
      : `${prefix}rel-${cssId(base)}-line`;
    return { id: lineId, relationLength: relation.length, relation };
  }
  return undefined;
}

function emitTrack(
  track: MotionTrack,
  context: MotionContext,
  artifact: ArtifactBundle['artifact'],
): void {
  const parsed = parseMotionTarget(track.target);
  if (parsed === undefined) return;
  const target = targetElement(artifact, parsed.base, context.prefix);
  if (target === undefined) return;
  const element = selector(target.id);
  const offset = context.frameOffset / context.fps;
  const keys = track.keys;
  const first = keys[0];
  const last = keys[keys.length - 1];
  if (first === undefined || last === undefined) return;
  const property = parsed.property;
  const toValue = (value: number): number => {
    if (property === 'progress') {
      const length = target.relationLength ?? 0;
      return length * (1 - value);
    }
    return value;
  };
  const domProperty = property === 'translateX' ? 'x'
    : property === 'translateY' ? 'y'
      : property === 'progress' ? 'strokeDashoffset'
        : property;
  const unit = property === 'rotation' ? '' : '';
  const firstValue = toValue(first.value);
  context.lines.push(`gsap.set(${element},{${domProperty}:${num(firstValue)}${unit}});`);
  // Each keyframe is already the exact endpoint of the tween that reaches it,
  // so a `tl.set` at the same time is redundant. Worse, rounding the shared
  // boundary to milliseconds can put that set a hair before the tween's end,
  // which HyperFrames reports as `overlapping_gsap_tweens` (a seeked timeline
  // may then keep the older value). Emit only the initial `gsap.set` and the
  // segment tweens; every key value is exact at its own frame.
  const ordered: Array<{ frame: number; value: number }> = [];
  for (const key of [...keys].sort((a, b) => a.frame - b.frame)) {
    const previous = ordered[ordered.length - 1];
    if (previous !== undefined && previous.frame === key.frame) {
      // Duplicate frame: the later key wins, as the old `tl.set` order did.
      previous.value = key.value;
      continue;
    }
    ordered.push({ frame: key.frame, value: key.value });
  }
  const roundTime = (value: number): number => Math.round(value * 1000) / 1000;
  for (let index = 0; index < ordered.length - 1; index += 1) {
    const key = ordered[index];
    const next = ordered[index + 1];
    if (key === undefined || next === undefined) continue;
    const time = roundTime(Math.max(0, key.frame / context.fps + offset));
    const nextTime = roundTime(Math.max(0, next.frame / context.fps + offset));
    const duration = Math.max(0, nextTime - time);
    if (duration <= 0) continue;
    context.lines.push(
      `tl.to(${element},{${domProperty}:${num(toValue(next.value))},duration:${num(duration)},ease:"none"},${num(time)});`,
    );
  }
  if (domProperty === 'strokeDashoffset' && target.relationLength !== undefined) {
    context.lines.push(`gsap.set(${element},{strokeDasharray:${num(target.relationLength)}});`);
  }
  if (property === 'progress' && target.relation?.markerEnd === 'arrow') {
    // The arrow belongs to the final endpoint, so it appears exactly when the
    // progress track reaches 1 — never before the line arrives.
    const arrow = selector(`${context.prefix}rel-${cssId(parsed.base)}-arrow`);
    const firstDone = first.value >= 1
      ? 0
      : keys.find((key) => key.value >= 1);
    context.lines.push(`gsap.set(${arrow},{opacity:0});`);
    if (firstDone === 0) {
      context.lines.push(`tl.set(${arrow},{opacity:1},0);`);
    } else if (firstDone !== undefined) {
      const doneTime = Math.max(0, firstDone.frame / context.fps + offset);
      context.lines.push(`tl.set(${arrow},{opacity:1},${num(doneTime)});`);
    }
  }
}

function visitBundle(
  bundle: ArtifactBundle,
  context: MotionContext,
  sceneId: string,
): void {
  for (const track of bundle.artifact.motion.tracks) {
    emitTrack(track, context, bundle.artifact);
  }
  for (const [index, instance] of bundle.artifact.scene.instances.entries()) {
    const child = bundle.children[index];
    if (child === undefined) continue;
    visitBundle(child, {
      ...context,
      prefix: `${context.prefix}${cssId(instance.id)}--`,
      frameOffset: context.frameOffset + instance.frameOffset,
    }, sceneId);
  }
}

function cssString(value: string): string {
  return value
    .replace(/\\/gu, '\\\\')
    .replace(/"/gu, '\\"')
    .replace(/\n/gu, '\\a ')
    .replace(/\r/gu, '\\d ');
}

export function buildSceneTimelineScript(input: {
  sceneId: string;
  bundle: ArtifactBundle;
  fps: number;
  frameCount: number;
}): string {
  const context: MotionContext = {
    prefix: '',
    frameOffset: 0,
    fps: input.fps,
    viewportWidth: input.bundle.artifact.scene.viewport.width,
    lines: [],
  };
  visitBundle(input.bundle, context, input.sceneId);
  const duration = num(input.frameCount / input.fps);
  const rootSelector = `[data-composition-id="${cssString(input.sceneId)}"] *`;
  return [
    '(function () {',
    'const gsap = window.gsap;',
    `const tl = gsap.timeline({ paused: true });`,
    `gsap.set(${inlineJson(rootSelector)},{transformOrigin:"50% 50%"});`,
    ...context.lines,
    `tl.to({value:0},{value:1,duration:${duration},ease:"none"},0);`,
    `window.__timelines[${inlineJson(input.sceneId)}] = tl;`,
    '})();',
  ].join('\n');
}

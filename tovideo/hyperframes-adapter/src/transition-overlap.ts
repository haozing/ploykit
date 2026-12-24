import type { ArtifactBundle } from 'semantic-node-compiler';
import type { VideoArtifact } from 'video-composer';

import { cssId } from './html.js';

/**
 * Transition co-location annotations (plan Task 7, audit A6).
 *
 * During a crossfade both adjacent scenes are visible, so same-position text
 * in the two compositions legitimately overlaps — the check would report
 * `content_overlap` for a deliberate transient. Per the finding's fixHint, the
 * two overlapping text elements carry `data-layout-allow-overlap`; a marker on
 * the scene root does NOT apply, so the annotation is per element.
 *
 * The rule is deterministic and replayable: for every declared transition
 * (from → to), text elements in both scenes whose resolved frames are equal
 * within `epsilon` pixels are annotated. Frames are absolute canvas
 * coordinates, so equality means "same place on screen".
 *
 * Pure function; no diagnostics, no randomness.
 */

export interface TransitionOverlapAnnotation {
  sceneId: string;
  /** DOM id inside the scene composition (mirrors the violation map). */
  domId: string;
  /** Artifact element id the DOM id was built from. */
  ref: string;
  withSceneId: string;
  window: { start: number; end: number };
}

export interface TextLocation {
  domId: string;
  ref: string;
  frame: { x: number; y: number; width: number; height: number };
}

function withinEpsilon(
  a: TextLocation['frame'],
  b: TextLocation['frame'],
  epsilon: number,
): boolean {
  return Math.abs(a.x - b.x) <= epsilon
    && Math.abs(a.y - b.y) <= epsilon
    && Math.abs(a.width - b.width) <= epsilon
    && Math.abs(a.height - b.height) <= epsilon;
}

function collectTextLocations(bundle: ArtifactBundle, sceneId: string, prefix = ''): TextLocation[] {
  const artifact = bundle.artifact;
  const locations: TextLocation[] = [];
  for (const element of artifact.scene.elements) {
    if (element.kind !== 'text') continue;
    locations.push({
      domId: `${prefix}${cssId(element.id)}`,
      ref: element.id,
      frame: element.frame,
    });
  }
  for (const [index, instance] of artifact.scene.instances.entries()) {
    const child = bundle.children[index];
    if (child === undefined) continue;
    locations.push(...collectTextLocations(child, sceneId, `${prefix}${cssId(instance.id)}--`));
  }
  return locations;
}

/**
 * Scene id → set of DOM ids that must carry `data-layout-allow-overlap`, plus
 * the flat annotation list for the violation map side-product.
 */
export function transitionOverlapAnnotations(
  video: VideoArtifact,
  epsilon = 0.51,
): {
  byScene: Map<string, Set<string>>;
  annotations: TransitionOverlapAnnotation[];
} {
  const byScene = new Map<string, Set<string>>();
  const annotations: TransitionOverlapAnnotation[] = [];
  const mark = (sceneId: string, domId: string): void => {
    let set = byScene.get(sceneId);
    if (set === undefined) {
      set = new Set();
      byScene.set(sceneId, set);
    }
    set.add(domId);
  };

  const scenesById = new Map(video.scenes.map((scene) => [scene.id, scene] as const));
  for (const transition of video.transitions) {
    const from = scenesById.get(transition.from);
    const to = scenesById.get(transition.to);
    if (from === undefined || to === undefined) continue;
    const fromTexts = collectTextLocations(from.bundle, from.id);
    const toTexts = collectTextLocations(to.bundle, to.id);
    for (const a of fromTexts) {
      for (const b of toTexts) {
        if (!withinEpsilon(a.frame, b.frame, epsilon)) continue;
        mark(from.id, a.domId);
        mark(to.id, b.domId);
        annotations.push(
          { sceneId: from.id, domId: a.domId, ref: a.ref, withSceneId: to.id, window: { ...transition.window } },
          { sceneId: to.id, domId: b.domId, ref: b.ref, withSceneId: from.id, window: { ...transition.window } },
        );
      }
    }
  }
  return { byScene, annotations };
}

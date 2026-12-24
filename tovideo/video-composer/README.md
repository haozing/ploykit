# video-composer

Video-level orchestration over the public `semantic-node-compiler` API.

It turns a `VideoIntent` (ordered scenes, transitions, audio) into a strictly
serializable `VideoArtifact 1`: scene bundles, global windows, narration
captions, transitions and a sample-accurate audio plan. It never imports Node
Compiler solvers or private Scene Model state.

## Commands

```bash
npm install
npm run build
npm run typecheck
npm test
npm run demo:complex        # six-scene sample, 16:9 + 9:16
```

`demo:complex` requires `node-compiler` and `explainer-pack` to be built first
(`cd ../node-compiler && npm run build`, `cd ../explainer-pack && npm run build`).

## Public API

- `createVideoCompiler({ services: { node, narration?, captions?, transitions?, audioPolicy? } })`
- `validateVideoArtifact`, `serializeVideoArtifact`, `parseVideoArtifact`
- `withNarrationExtent`, `mapNarrationCues`, `validateNarrationSnapshot`, `validateCaptionCues`
- `solveGlobalTimeline`, `planAudioMix`, `TransitionPresetRegistry`, `createDefaultTransitionRegistry`
- DTOs: `VideoIntent`, `VideoContext`, `VideoArtifact`, `CaptionCue`,
  `ResolvedTransition`, `AudioClipPlan`, `NarrationSnapshot`, `AudioIntent`,
  `TransitionIntent`

## Guarantees

- Narration snapshots are prepared and frozen before any scene compiles; a scene
  may consume `narration.end` / `narration.cue.<id>`, never the reverse.
- Caption text is never retranscribed. A caption is anchored to its narration
  clip's global start; transition overlaps may overlap pictures, but adjacent
  narration cues that would sound together are rejected with
  `VIDEO_NARRATION_OVERLAP` (and captions with `VIDEO_CAPTION_OVERLAP`) rather
  than silently clamped or mixed.
- Transition overlaps are subtracted once in `solveGlobalTimeline`; scene
  windows, captions, audio windows and total frame count all follow that answer.
  Adjacent overlaps must leave at least one exclusive frame in a middle scene
  (the default overlap reserves a third of the shorter neighbor per side).
- Music ducking follows narration cue windows with a versioned `AudioPolicy`.
- All DTOs survive JSON round trips and repeated compiles are byte-identical.

## Diagnostics (stable codes)

`VIDEO_INTENT_INVALID`, `VIDEO_INTENT_VERSION_UNSUPPORTED`,
`VIDEO_SCENE_ID_DUPLICATE`, `VIDEO_SCENE_ID_CONFLICT`,
`VIDEO_NARRATION_PROVIDER_MISSING`, `VIDEO_NARRATION_ASSET_UNKNOWN`,
`VIDEO_NARRATION_INVALID`, `VIDEO_NARRATION_CUE_ID_INVALID`,
`VIDEO_NARRATION_CUE_OUT_OF_BOUNDS`, `VIDEO_NARRATION_CUE_OVERLAP`,
`VIDEO_NARRATION_OVERLAP`, `VIDEO_NARRATION_WINDOW_INVALID`,
`VIDEO_TIMING_CYCLE`, `VIDEO_CAPTION_INVALID`, `VIDEO_CAPTION_RETRANSCRIBED`,
`VIDEO_CAPTION_WINDOW_MISMATCH`, `VIDEO_CAPTION_OVERLAP`,
`VIDEO_TRANSITION_NON_ADJACENT`, `VIDEO_TRANSITION_TOO_LONG`,
`VIDEO_TRANSITION_OVERLAP_INVALID`, `VIDEO_TRANSITION_NOT_FOUND`,
`VIDEO_AUDIO_INVALID`, `VIDEO_AUDIO_DUPLICATE`, `VIDEO_ASSET_CONFLICT`.

## Packs and the composed Algorithm Set

Video Composer itself stays domain-neutral. Scene components are supplied by
extension packs assembled through `node-pack-sdk`:

```ts
import { createVideoCompiler } from 'video-composer';
import { createNodeCompiler } from 'semantic-node-compiler';
import { composeNodePacksWithReport } from 'node-pack-sdk';
import { createTestPackContext } from 'node-pack-sdk/testing';
import { editorialDiagramPack } from 'editorial-diagram-pack';
import { explainerPack } from 'explainer-pack';

const packs = createTestPackContext();
composeNodePacksWithReport([editorialDiagramPack, explainerPack], packs);

const node = createNodeCompiler({
  services: {
    assets,
    measurements,
    algorithms: packs.algorithms,
    definitions: packs.definitions,
    shapes: packs.shapes,
  },
});
const video = createVideoCompiler({ services: { node, ... } });
```

The composed set is `node-packs@1`; it starts from `studio-default@4` and adds
the packs' relation/style selections. `createNodeCompiler` seals its registries,
so assemble packs before constructing it. `createVideoCompiler` reuses the
already-created Node Compiler and does not re-seal it.

`createExplainerDefinitionRegistry()` no longer lives in the core package. Its
new import path is:

```ts
import { createExplainerDefinitionRegistry } from 'explainer-pack';
```

Use it only when injecting a definition registry directly; it does not register
the editorial relation/style algorithms. `video-composer/examples/complex-explainer.ts`
only needs the generic explainer definitions, so it uses this convenience
registry path.

## Current scope

Implemented: sequential scenes, narration/captions, real media metadata,
video primitive, transition registry, global timeline, audio plan, six-scene
dual-aspect sample. Packs provide the domain components: generic narrative /
media / data / diagram definitions live in `explainer-pack`, shared editorial
diagram primitives and styles in `editorial-diagram-pack`, and Agent / MCP /
product-demo scenes in their own packs. The layout/relation solvers remain in
`node-compiler`.

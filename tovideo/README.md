# tovideo

Semantic animation **node compiler** and the pieces around it.

A video is described as a tree of *nodes* — a character, a card, a chart — each with
timing, layout and props. `node-compiler` turns that description into a
**Node Artifact**: a deterministic, inspectable JSON + asset bundle. Any *host*
(player, renderer, engine) can render the same artifact; the compiler knows nothing
about hosts, and a host knows nothing about how nodes were authored.

```
Node Intent  ──(node-compiler)──>  Node Artifact  ──(any host)──>  frames
     ▲                                    ▲
  packs (node definitions)         free-scene (AI-drawn SVG → hashed node package)
```

## What is here

| Directory | What it is |
|---|---|
| `node-compiler/` | The compiler. **Zero runtime dependencies**; pure and deterministic. Also holds the MCP authoring surface under `agent-surface/`. |
| `node-pack-sdk/` | The extension contract: pack manifests, explicit registration order, consistency checks. |
| `free-scene/` | Freeze an AI-drawn SVG into a content-hashed node package (sanitize → identity → compile). Includes the beat-segment layer (`buildNodePackageTexts`) and the node-package format. |
| `free-scene-sanitize/` | Canonicalize an SVG before it is frozen. |
| `measurement-resvg/` | A real `MeasurementProvider` (ink measurement via resvg). Swappable. |
| `assets-local-svg/` | A local `AssetProvider` for SVG/PNG/JPEG/WebP. Swappable. |
| `video-composer/` | Reference host: sequential scenes, global timing, one video out. |
| `explainer-pack/`, `editorial-diagram-pack/` | The open pack vocabulary: narrative/media/data nodes and editorial diagram primitives. |
| `authoring-review/` | Authoring-time observation: compile, contact sheet, motion strip. |
| `hyperframes-adapter/` | Artifact → HyperFrames HTML project (HyperFrames is an external Apache-2.0 project). |
| `packages/tovideo/` | **The package to install.** One name, eight subpaths (`.`, `./testing`, `./pack-sdk`, `./free-scene`, `./providers`, `./composer`, `./packs/explainer`, `./packs/editorial`) over the packages below. |
| `examples/film-01/` | A 30-second portrait film, end to end: drawings, frozen packages, score, final cut. |
| `scripts/` | Repository gates: boundaries, host isolation, canonical raster diff, measurement identity, pack manifest. |
| `docs/` | Contracts and notes. |

## Quick start

```bash
npm install          # one install for the whole workspace
npm run build        # builds every package
npm test             # runs every package's tests
npm run verify:boundaries    # no package imports what it does not declare
npm run verify:host-isolation
```

Consumers install one package and import by subpath:

```js
import { createNodeCompiler } from 'tovideo';
import { createFakeAssetProvider } from 'tovideo/testing';
import { explainerPack } from 'tovideo/packs/explainer';
```

Node 20+ and npm 10+ are expected. Some tests render real frames and need a Chrome-family
browser; they are skipped when none is found.

## Design promises worth knowing

- **The core never imports a host or a pack.** `node-compiler` has no runtime dependencies;
  `scripts/verify-host-isolation.mjs` copies only the compiler and the pack SDK into a clean
  directory, builds and tests them there. This is the executable form of "any host".
- **The artifact is the contract.** Compilers and hosts meet at the artifact, not at each
  other's code.
- **Packs are registered explicitly, in order** — no implicit discovery, no import side effects.
- **Determinism is a feature**: same input, same artifact bytes.

## Status and caveats

- **This directory is a nested npm workspace inside the ploykit repository** — its own
  `package.json`, lockfile and install, independent of ploykit's JS packages. It can be
  lifted out as a standalone repository again: move the directory, nothing else.
  From the repository root, `npm run video:build`, `video:test` and `video:verify` drive it.
- `examples/hello-video.mjs` is the self-contained quick start: author → compile → adapt →
  render a real mp4, with nothing but this repository (`node examples/hello-video.mjs`).
- `examples/film-01/` keeps the drawings, frozen packages, score and the final cut of a
  30-second film. Its picture is rendered by the ploykit engine in this same repository
  (`example/internal/video/testdata/film-01/`); all its script paths derive from their own
  location, so the example works from any checkout depth.
- The pack set here is the *open vocabulary* (`explainer-pack`, `editorial-diagram-pack`).
  Vertical content packs are not part of this repository.
- `packages/tovideo` is a **façade**: it declares the nine packages as dependencies and
  re-exports them under one name, so `npm i tovideo` is one command and `tsc` resolves the
  types without extra ceremony. (A fully bundled build was tried; declarations from the
  packs cannot be inlined in one pass because they import the compiler by bare name, and a
  bundle plus declared dependencies would ship two copies of everything.)
- The MCP authoring surface discovers packs through a manifest:
  `npx tsx scripts/build-pack-manifest.mts` writes `artifacts/pack-manifest.json`,
  and `TOVIDEO_PACK_MANIFEST` points the server at it.
- **License: not chosen yet.** Until a LICENSE file is added, all rights are reserved by the
  author; do not redistribute.

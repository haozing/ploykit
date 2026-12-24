# authoring-review

Mode A of the authoring observation contract: look at a whole piece during
authoring and answer only "does the overall picture hold together?".

This package consumes a `Node Intent`, compiles it with the default compiler
registries and deterministic fake providers, then produces:

- `contact-sheet.png` — key frames (`enter.start`, `enter.end`, `emphasis` peak,
  `complete`, last) plus an evenly spread fallback, de-duplicated;
- `motion-strip.png` — 10 evenly sampled frames through the public `enter`
  window (short windows fall back to the whole timeline);
- `review.json` — a coarse verdict plus five coarse checks.

It is deliberately not `extension-conformance`: no per-pixel comparison, no
anchor coordinates, no "move this 3px" advice.

## Install and run

```bash
npm install --offline   # or plain npm install
npm run typecheck
npm test
npm run review -- --intent examples/demo-intent.json --out out
```

CLI:

```bash
npm run review -- --intent <file.json> --out <dir> [--safe-zone tiktok] [--viewport 960x540] [--columns 3] [--packs open | --pack-manifest <file.json>]
```

The intent file is either a wrapper `{ "intent": {...}, "context": {...} }` or a
bare `NodeIntent` (defaults are then used). `--out` defaults to `out`;
`--safe-zone` is `none` by default; the contact sheet uses at most 3 columns by
default, and `--columns` overrides that. `--packs open` composes the in-repo
`editorial-diagram-pack` + `explainer-pack` and defaults
`context.algorithmSetVersion` to the composed set unless the intent file names
one; `--pack-manifest` loads the packs named by a pack manifest such as
`artifacts/pack-manifest.json`.

Exit codes: `0` for `PASS` and `WARN`, `1` for `FAIL` and invalid arguments, so
the CLI works as a CI/acceptance gate.

## API

```ts
import { reviewIntent } from './src/index.js';

const result = await reviewIntent({
  intent,                         // NodeIntent
  context,                        // optional Partial<NodeContext>
  safeZone: 'tiktok',             // optional, default 'none'
  columns: 3,                     // optional, contact-sheet columns (default 3)
  outDir: 'out',                  // optional: writes PNGs + review.json
  compiler,                       // optional: pack-aware compiler (see below)
  measurement: 'resvg',           // optional, default 'resvg'; 'fake' for tests
  resolveAsset,                   // optional: assetId -> data URI for images
});
```

`reviewIntent` creates the compiler with the core's default registries and
`createFakeAssetProvider` / `createFakeMeasurementProvider`. Pass a `compiler`
built from composed packs when the intent uses extension definitions. A compile
failure is returned as a structured `ReviewResult` with `summary: 'FAIL'`,
compiler diagnostics and a `compile` check; it never rejects.

`outDir` is optional. When omitted no images are rendered and no files are
written (`images` is `{}`). When provided, `out/contact-sheet.png`,
`out/motion-strip.png` and `out/review.json` are written.

### Pack-aware review

```ts
const packContext = createTestPackContext();
const report = composeNodePacksWithReport([editorialDiagramPack, explainerPack], packContext);
const compiler = createNodeCompiler({
  services: {
    assets: createFakeAssetProvider(),
    measurements: createResvgMeasurementProvider(),
    algorithms: packContext.algorithms,
    definitions: packContext.definitions,
    shapes: packContext.shapes,
  },
});
await reviewIntent({ intent, compiler, context: { algorithmSetVersion: report.algorithmSetVersion, ... } });
```

The MCP server uses the default compiler only; pack-aware review is a library
and CLI concern (`--packs open` / `--pack-manifest`). `npm run demo:segment`
shows the full loop with `flow-node`, the editorial style, labeled connectors
and two review iterations.

### Images

Pass `resolveAsset(assetId)` to inline images into the preview. Without it,
images render as labelled placeholders. `assets-local-svg` provides both a real
`AssetProvider` and a data-URI resolver:

```ts
const assets = createLocalSvgAssets({ files: { 'agent-icon-globe.svg': '/path/globe.svg' } });
await reviewIntent({ intent, compiler, resolveAsset: assets.resolveAsset });
```

`npm run demo:grid` uses six real SVG icons from `examples/assets/icons` with the in-repo
open-vocabulary packs.

### Result shape

```json
{
  "summary": "PASS",
  "diagnostics": [],
  "checks": [{ "id": "overflow", "status": "PASS", "message": "..." }],
  "frames": [{ "label": "enter.start", "frame": 0 }],
  "images": {
    "contactSheet": "out/contact-sheet.png",
    "motionStrip": "out/motion-strip.png"
  },
  "artifactSummary": {}
}
```

`summary` is the worst of the checks: any `FAIL` wins, then any `WARN`, else
`PASS`.

`artifactSummary` reports the whole artifact bundle: `artifactCount`,
`elementCount` / `relationCount` / `instanceCount` are totals, and
`rootElementCount` separates the root. This matters for node-instance
compositions where most elements live in child bundles.

## Coarse checks

| id | What it answers |
| --- | --- |
| `overflow` | Do preview text metrics exceed their frames; did compilation refuse `TEXT_TRUNCATED` (fatal), and how many `TEXT_OVERFLOW_RECORDED` spills are on the ledger? |
| `text-overlap` | Do text blocks with role `title`, `label` or `data` intersect? |
| `safe-zone` | With `safeZone: 'tiktok'`, does text enter the bottom 12% UI band? (root canvas only) |
| `contrast` | Does each text fill meet WCAG AA against its own scene background? |
| `intent-coverage` | Are every intent child, relation and motion represented in the artifact (template expansion allowed)? |

`overflow`, `text-overlap` and `contrast` traverse the full `ArtifactBundle`,
including node-instance children and their descendants. Findings are prefixed
with `nodeId/elementId` so the reviewer can locate them. Safe-zone remains a
root-canvas policy because child frames are local coordinates.

Each check returns only `PASS` / `WARN` / `FAIL` and one sentence. Duplicate or
missing event windows degrade to frame-spread fallbacks instead of failing.

Text metrics default to **`resvg`**: real ink widths from the same
`@resvg/resvg-js` engine used by the reference renderer, with a font-directory
fingerprint. `artifactSummary.measurement` records the provider id/version, so a
review says which metrics produced its verdict. `measurement: 'fake'` is a fast
test-only approximation.

Overflow is therefore based on real glyph widths for the local font set, but it
is still an authoring preview: a host with different fonts may measure
differently.

## MCP server

This package ships its own MCP stdio server, separate from the compiler's
`agent-surface` server:

```bash
npm run mcp          # node mcp/server.mjs
npm run mcp:selftest # end-to-end: list tools, call review_intent, check images
```

Tool: `review_intent`

- input: `{ intent, context?, safeZone? }`
- output: one text block (`summary`, five checks, diagnostics, frames,
  artifact summary) and two PNG image blocks (contact sheet, motion strip).

Keep the two MCP servers separate: `semantic-node-compiler` owns compile/
validate/capability tools; `authoring-review` owns the coarse design review.
This keeps the compiler repository self-contained (no sibling-directory
dependency). The extension conformance tool is **not** exposed over MCP; it is
a CLI/test kit for extension authors.

## Rendering

The SVG backend supports `rect`, `ellipse`, `text`, `path`, `shape`, relations
with solid/dashed strokes, `progress`, relation labels, arrow heads, instance
recursion, motion transforms and opacity. It intentionally omits line boil.
`@resvg/resvg-js` rasterizes the contact sheet (720 px panels, 3 columns by
default) and the motion strip (400 px panels, one row).

## Known limitations

- Real `resvg` measurement uses the local system fonts; `artifactSummary.measurement`
  records the provider and font fingerprint. A host with a different font set
  can still measure differently — the preview is not pixel-identical delivery.
- Contrast is evaluated as text fill versus `artifact.scene.style.background`,
  matching the contract; text over a card's own fill is not measured.
- The TikTok safe zone is a fixed bottom 12% band, not a device/font-specific
  UI model.
- Only the published public entries of `semantic-node-compiler` are used; packs,
  video-composer, browsers and LLMs are not involved.
- Text motion presets that reveal characters (`typewriter`, `word-reveal`) are
  drawn as the final text; only their frame timing is observed.

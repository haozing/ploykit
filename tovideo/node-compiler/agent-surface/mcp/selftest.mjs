#!/usr/bin/env node
/**
 * End-to-end MCP self test: spawns mcp/server.mjs over stdio, lists tools,
 * compiles an example, then validates the artifact JSON that came back.
 *
 * Two server processes are exercised, because pack discovery is decided once
 * at start-up from TOVIDEO_PACK_MANIFEST:
 *
 *   1. no manifest     — the built-in-only world. These are the original cases
 *                        and must keep passing unchanged.
 *   2. with manifest   — every pack composed into one Algorithm Set, plus the
 *                        declarative component entry (register_component).
 *
 * Run: node mcp/selftest.mjs
 */

import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StdioClientTransport } from '@modelcontextprotocol/sdk/client/stdio.js';

const here = dirname(fileURLToPath(import.meta.url));
const serverPath = resolve(here, 'server.mjs');
const examplePath = resolve(here, '..', 'examples', '01-connect-fade-draw.json');
/** agent-surface/mcp -> agent-surface -> node-compiler -> repository root. */
const repoRoot = resolve(here, '..', '..', '..');
const manifestPath = resolve(repoRoot, 'artifacts', 'pack-manifest.json');

const context = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'studio-default@4',
  seed: 42,
};

function readText(result) {
  const block = result.content?.find((item) => item.type === 'text');
  if (!block) throw new Error('tool returned no text content');
  return block.text;
}

function parse(result) {
  return JSON.parse(readText(result));
}

const failures = [];
/** Every assertion made, passed or failed: the count printed at the end. */
let checks = 0;
function expect(name, condition, detail = '') {
  checks += 1;
  if (condition) {
    console.log(`PASS  ${name}`);
  } else {
    failures.push(`${name}${detail ? `: ${detail}` : ''}`);
    console.log(`FAIL  ${name}${detail ? `: ${detail}` : ''}`);
  }
}

/**
 * Spawns the server and connects a client. `env` is merged over the SDK's
 * default environment (a safe allow-list), which does not include
 * TOVIDEO_PACK_MANIFEST; the second server therefore names it explicitly.
 */
async function connect(env) {
  const transport = new StdioClientTransport({
    command: process.execPath,
    args: [serverPath],
    cwd: resolve(here, '..'),
    stderr: 'inherit',
    ...(env === undefined ? {} : { env }),
  });
  const client = new Client({ name: 'agent-surface-selftest', version: '0.1.0' });
  await client.connect(transport);
  return client;
}

const call = (client, name, args) => client.callTool({ name, arguments: args }).then(parse);

/** Stable diagnostic codes of a tool response, whether success or failure. */
const codesOf = (result) => (result.diagnostics ?? result.errors ?? []).map((item) => item.code);
/** Definition names of a describe_capabilities response. */
const definitionsOf = (capabilities) => capabilities.catalog?.entries
  ?.filter((entry) => entry.family === 'definition').map((entry) => entry.name) ?? [];
/** Names published for one semantic family. */
const familiesOf = (capabilities, family) => capabilities.catalog?.entries
  ?.filter((entry) => entry.family === family).map((entry) => entry.name) ?? [];

console.log('--- server 1: no pack manifest (built-in world) ---');
const client = await connect();

try {
  const tools = await client.listTools();
  expect('tools/list exposes compile_intent', tools.tools.some((tool) => tool.name === 'compile_intent'));
  expect('tools/list exposes validate_artifact', tools.tools.some((tool) => tool.name === 'validate_artifact'));
  expect('tools/list exposes describe_capabilities', tools.tools.some((tool) => tool.name === 'describe_capabilities'));

  const described = await client.callTool({
    name: 'describe_capabilities',
    arguments: { algorithmSetVersion: 'studio-default@4' },
  });
  const capabilities = parse(described);
  expect('describe_capabilities returns ok:true', capabilities.ok === true, JSON.stringify(capabilities.error ?? {}));
  expect('describe_capabilities returns the selected catalog',
    capabilities.catalog?.algorithmSetVersion === 'studio-default@4'
    && Array.isArray(capabilities.catalog?.entries));
  expect('describe_capabilities publishes flash-in@v1',
    capabilities.catalog?.entries?.some((entry) => entry.family === 'motion'
      && entry.name === 'flash-in'
      && entry.implementation?.version === 'v1') === true);
  expect('describe_capabilities publishes Node Definitions',
    capabilities.catalog?.entries?.some((entry) => entry.family === 'definition' && entry.name === 'card') === true);
  // Without a manifest the catalog is NOT the full vocabulary. The response
  // must say so, so an Agent cannot mistake four built-ins for everything.
  expect('describe_capabilities marks packsLoaded:false when no manifest is configured',
    capabilities.packsLoaded === false && Array.isArray(capabilities.packs) && capabilities.packs.length === 0,
    JSON.stringify({ packsLoaded: capabilities.packsLoaded, packs: capabilities.packs }));
  expect('describe_capabilities does not invent a packLoadError when none was requested',
    capabilities.packLoadError === undefined);
  expect('the built-in-only catalog holds exactly the four core definitions',
    capabilities.catalog?.entries?.filter((entry) => entry.family === 'definition').length === 4);
  expect('describe_capabilities returns a matching Intent Schema',
    capabilities.intentSchema?.$defs?.motion?.properties?.preset?.enum?.includes('flash-in') === true
    && capabilities.intentSchema?.$defs?.relation?.properties?.type?.enum?.includes('connect') === true);
  expect('describe_capabilities output survives a JSON round trip',
    JSON.stringify(JSON.parse(JSON.stringify(capabilities))) === JSON.stringify(capabilities));

  const unknownSet = parse(await client.callTool({
    name: 'describe_capabilities',
    arguments: { algorithmSetVersion: 'missing@1' },
  }));
  expect('describe_capabilities rejects an unknown Algorithm Set',
    unknownSet.ok === false && unknownSet.error?.code === 'ALGORITHM_SET_NOT_FOUND');

  const intent = JSON.parse(await readFile(examplePath, 'utf8'));
  const compiled = await client.callTool({
    name: 'compile_intent',
    arguments: { intent, context, includeArtifact: true },
  });
  const summary = parse(compiled);
  expect('compile_intent returns ok:true', summary.ok === true, JSON.stringify(summary.errors ?? []));
  expect('compile_intent returns an artifact', typeof summary.artifact?.nodeId === 'string');
  expect('compile_intent reports the connector', summary.relations?.length === 1 && summary.relations[0].id === 'link');
  expect('compile_intent keeps frameCount', summary.frameCount === 48);

  if (summary.artifact !== undefined) {
    const validated = await client.callTool({
      name: 'validate_artifact',
      arguments: { text: JSON.stringify(summary.artifact) },
    });
    const validation = parse(validated);
    expect('validate_artifact accepts a compiled artifact', validation.ok === true, JSON.stringify(validation.diagnostics));
    expect('validate_artifact returns the content hash', /^[0-9a-f]{64}$/u.test(validation.hash ?? ''));
    expect('validate_artifact rejects tampering', await (async () => {
      const tampered = JSON.parse(JSON.stringify(summary.artifact));
      tampered.motion.frameCount = 999;
      const result = await client.callTool({
        name: 'validate_artifact',
        arguments: { artifact: tampered },
      });
      const parsed = parse(result);
      return parsed.ok === false && parsed.diagnostics.some((item) => item.code === 'ARTIFACT_MOTION_INVALID');
    })());
  }

  const invalid = await client.callTool({
    name: 'validate_artifact',
    arguments: { text: '{not json' },
  });
  const invalidResult = parse(invalid);
  expect('validate_artifact reports invalid JSON', invalidResult.ok === false
    && invalidResult.diagnostics[0]?.code === 'ARTIFACT_INVALID_JSON');

  const handlerFailure = await client.callTool({
    name: 'validate_artifact',
    arguments: {},
  });
  const handlerFailureResult = parse(handlerFailure);
  expect('a tool handler failure returns a stable code, not a stack trace',
    handlerFailure.isError === true
    && handlerFailureResult.ok === false
    && handlerFailureResult.error?.code === 'TOOL_HANDLER_FAILED'
    && typeof handlerFailureResult.error?.message === 'string'
    && !handlerFailureResult.error.message.includes('\n')
    && !/[A-Za-z]:[\\/]/u.test(handlerFailureResult.error.message));

  const failedCompile = await client.callTool({
    name: 'compile_intent',
    arguments: {
      intent: { specVersion: '5', nodeId: 'bad', children: [{ id: 'x', type: 'rect', fill: 'rgb(1,2,3)' }] },
      context,
    },
  });
  const failed = parse(failedCompile);
  expect('compile_intent surfaces stable error codes', failed.ok === false
    && failed.errors.some((item) => item.code === 'INTENT_PAINT_INVALID'));
} finally {
  await client.close();
}

// ---------------------------------------------------------------------------
// Server 2: packs composed into one Algorithm Set + declarative components.
// ---------------------------------------------------------------------------

/**
 * A component that does not exist in any pack: a chapter marker (kicker, title
 * and a rule). Deliberately unlike reports/probe-ai-declarative-component.mts
 * and unlike the unit-test fixtures.
 */
function chapterMarker() {
  return {
    specVersion: '1',
    name: 'chapter-marker',
    version: '1',
    description: 'A chapter opener: kicker, title and an accent rule.',
    component: {
      category: 'narrative',
      variants: { tones: ['default', 'accent'], densities: ['normal'], orientations: ['auto'] },
      constraints: { minViewport: { width: 320, height: 180 }, emptyInput: 'reject', overflow: 'reject' },
    },
    inputs: {
      properties: {
        kicker: { type: 'string', maxLength: 24 },
        title: { type: 'string', required: true, maxLength: 40 },
      },
      additionalProperties: false,
    },
    template: {
      layout: { mode: 'free', padding: 0 },
      children: [
        {
          id: 'rule',
          type: 'rect',
          frame: { x: 48, y: 'vh-96', width: 96, height: 6 },
          radius: 'pill',
          fill: 'accent',
          role: 'decoration',
        },
        {
          id: 'kicker',
          type: 'text',
          text: '$inputs.kicker ?? ""',
          textStyle: 'label',
          frame: { x: 48, y: 48, width: 'vw-96', height: 36 },
          role: 'label',
        },
        {
          id: 'title',
          type: 'text',
          text: '$inputs.title',
          textStyle: 'title',
          frame: { x: 48, y: 96, width: 'vw-96', height: 'vh-220' },
          role: 'title',
        },
      ],
      motions: [
        { id: 'rule-in', preset: 'fade-in', target: 'rule' },
        { id: 'text-in', preset: 'fade-in', target: ['kicker', 'title'] },
      ],
      timeline: { end: 48 },
    },
  };
}

console.log('');
console.log('--- server 2: TOVIDEO_PACK_MANIFEST set (packs + register_component) ---');
const packed = await connect({ TOVIDEO_PACK_MANIFEST: manifestPath });
try {
  const tools = await packed.listTools();
  const toolName = (name) => tools.tools.some((tool) => tool.name === name);
  expect('tools/list exposes register_component', toolName('register_component'));
  expect('tools/list keeps compile_intent, validate_artifact and describe_capabilities',
    toolName('compile_intent') && toolName('validate_artifact') && toolName('describe_capabilities'));
  const registerTool = tools.tools.find((tool) => tool.name === 'register_component');
  expect('register_component publishes a JSON Schema for its input',
    registerTool?.inputSchema?.required?.includes('declaration') === true
    && registerTool?.inputSchema?.properties?.declaration?.properties?.template !== undefined);

  // --- pack discovery ---------------------------------------------------
  const described = await call(packed, 'describe_capabilities', {});
  expect('describe_capabilities reports packsLoaded:true', described.packsLoaded === true);
  expect('describe_capabilities reports no packLoadError', described.packLoadError === undefined,
    JSON.stringify(described.packLoadError));
  expect('every pack in the manifest was loaded', described.packs?.length === 2,
    `${described.packs?.length} packs`);
  expect('each pack row carries name, version and its definitions',
    described.packs?.every((pack) => typeof pack.name === 'string'
      && typeof pack.version === 'string'
      && Array.isArray(pack.definitions)
      && pack.definitions.length > 0) === true);
  expect('the pack rows account for 31 pack-provided definitions',
    described.packs?.reduce((sum, pack) => sum + pack.definitions.length, 0) === 31);
  const packDefinitionCount = definitionsOf(described).length;
  expect('describe_capabilities publishes at least 35 definitions with packs loaded',
    packDefinitionCount >= 35, `${packDefinitionCount} definitions`);
  expect('the composed catalog holds the open vocabulary total of 35 definitions',
    packDefinitionCount === 35, `${packDefinitionCount}`);
  expect('pack definitions are visible (key-message, hero-title, comparison-split, card)',
    ['key-message', 'hero-title', 'comparison-split', 'capability-card', 'card']
      .every((name) => definitionsOf(described).includes(name)));
  // One Algorithm Set for all packs: core's 14 presets. (The open pack
  // vocabulary contributes no motions of its own.)
  expect('all packs are composed into ONE Algorithm Set',
    described.algorithmSetVersion === 'node-packs@1' && described.defaultAlgorithmSetVersion === 'node-packs@1',
    JSON.stringify({ described: described.algorithmSetVersion, default: described.defaultAlgorithmSetVersion }));
  expect('the composed set carries the 14 core motion presets',
    familiesOf(described, 'motion').length === 14, `${familiesOf(described, 'motion').length} motions`);
  expect('the composed set selects the pack-contributed styles (11 styles)',
    familiesOf(described, 'style').length === 11, `${familiesOf(described, 'style').length} styles`);
  expect('the Intent Schema follows the composed set (a core preset is in the enum)',
    described.intentSchema?.$defs?.motion?.properties?.preset?.enum?.includes('pulse') === true);
  expect('describe_capabilities output survives a JSON round trip with packs loaded',
    JSON.stringify(JSON.parse(JSON.stringify(described))) === JSON.stringify(described));
  expect('describe_capabilities lists session components (none yet)',
    Array.isArray(described.sessionComponents) && described.sessionComponents.length === 0);

  // The server default is the composed set; naming core's baseline still works
  // for the core vocabulary and is NOT silently given pack-only presets.
  const baseline = await call(packed, 'describe_capabilities', { algorithmSetVersion: 'studio-default@4' });
  expect('describe_capabilities still describes the baseline set when named',
    baseline.ok === true && baseline.algorithmSetVersion === 'studio-default@4');
  expect('the baseline set does not select pack-only motions',
    familiesOf(baseline, 'motion').length === 14, `${familiesOf(baseline, 'motion').length} motions`);

  // --- a real pack component through compile_intent ---------------------
  const packContext = { ...context, algorithmSetVersion: described.algorithmSetVersion };
  const keyMessage = await call(packed, 'compile_intent', {
    intent: { specVersion: '5', nodeId: 'km', definition: 'key-message', inputs: { message: '一句被强调的话。' } },
    context: packContext,
  });
  expect('compile_intent compiles the pack definition "key-message"',
    keyMessage.ok === true, JSON.stringify(keyMessage.errors ?? []));

  // --- register_component: positive ------------------------------------
  const registration = await call(packed, 'register_component', { declaration: chapterMarker() });
  expect('register_component accepts a well-formed declaration', registration.ok === true,
    JSON.stringify(registration.diagnostics ?? []));
  expect('register_component returns the definition name and version',
    registration.name === 'chapter-marker' && registration.version === '1');
  expect('register_component returns a 64-hex declarationHash',
    /^[0-9a-f]{64}$/u.test(registration.declarationHash ?? ''));
  expect('register_component reports a first registration as new', registration.alreadyRegistered === false);
  expect('register_component succeeds with no diagnostics', Array.isArray(registration.diagnostics)
    && registration.diagnostics.length === 0);
  expect('register_component response names the Algorithm Set and pack state',
    registration.algorithmSetVersion === 'node-packs@1' && registration.packsLoaded === true);

  const afterRegister = await call(packed, 'describe_capabilities', {});
  expect('describe_capabilities lists the registered session component',
    afterRegister.sessionComponents?.some((item) => item.name === 'chapter-marker'
      && item.declarationHash === registration.declarationHash) === true);
  expect('the registered component appears as a definition in the catalog',
    definitionsOf(afterRegister).includes('chapter-marker'));
  expect('the catalog grew by exactly one definition (35 -> 36)',
    definitionsOf(afterRegister).length === packDefinitionCount + 1,
    `${definitionsOf(afterRegister).length}`);

  // The world after a registration still contains every pack.
  expect('compile_intent still compiles a pack definition after a registration',
    (await call(packed, 'compile_intent', {
      intent: { specVersion: '5', nodeId: 'km2', definition: 'key-message', inputs: { message: '仍然可用。' } },
      context: packContext,
    })).ok === true);

  const compiled = await call(packed, 'compile_intent', {
    intent: {
      specVersion: '5',
      nodeId: 'marker',
      definition: 'chapter-marker',
      inputs: { kicker: '第二章', title: '声明式组件' },
    },
    context: packContext,
    includeArtifact: true,
  });
  expect('compile_intent compiles a component registered in this session',
    compiled.ok === true, JSON.stringify(compiled.errors ?? []));
  expect('the compiled session component has its three declared elements',
    compiled.elements?.map((element) => element.id).join(',') === 'rule,kicker,title');
  expect('the session component resolves its input expressions into text',
    compiled.artifact?.scene?.elements
      ?.filter((element) => element.content?.type === 'text')
      .map((element) => element.content.text).join('|') === '第二章|声明式组件');
  // `vh-96` -> 540 - 96 = 444; `vw-96` -> 960 - 96 = 864.
  expect('the session component resolves vw/vh against the viewport',
    compiled.elements?.find((element) => element.id === 'rule')?.frame?.y === 444
    && compiled.elements?.find((element) => element.id === 'title')?.frame?.width === 864);
  expect('the session component keeps its declared timeline (48 frames)',
    compiled.frameCount === 48);

  const validated = await call(packed, 'validate_artifact', { artifact: compiled.artifact });
  expect('validate_artifact accepts the artifact of a session component',
    validated.ok === true, JSON.stringify(validated.diagnostics));
  expect('validate_artifact returns the content hash for a session component',
    validated.hash === compiled.artifactHash);

  // --- register_component: idempotency ---------------------------------
  const again = await call(packed, 'register_component', { declaration: chapterMarker() });
  expect('register_component is idempotent for the identical declaration',
    again.ok === true && again.alreadyRegistered === true,
    JSON.stringify(again.diagnostics ?? []));
  expect('an idempotent registration returns the same declarationHash',
    again.declarationHash === registration.declarationHash);
  // Key order must not matter: the hash is over a canonical serialization.
  const reordered = chapterMarker();
  const shuffled = Object.fromEntries(Object.entries(reordered).reverse());
  const againReordered = await call(packed, 'register_component', { declaration: shuffled });
  expect('register_component is idempotent across object key order',
    againReordered.ok === true && againReordered.alreadyRegistered === true
    && againReordered.declarationHash === registration.declarationHash);
  expect('an idempotent registration does not add a second definition',
    definitionsOf(await call(packed, 'describe_capabilities', {})).length === packDefinitionCount + 1);

  // --- register_component: names are never overridden ------------------
  const renamed = (name) => ({ ...chapterMarker(), name });
  const takenByBuiltIn = await call(packed, 'register_component', { declaration: renamed('card') });
  expect('register_component refuses a name a core built-in already uses',
    takenByBuiltIn.ok === false && codesOf(takenByBuiltIn).includes('DEFINITION_NAME_TAKEN'),
    JSON.stringify(codesOf(takenByBuiltIn)));
  const takenByPack = await call(packed, 'register_component', { declaration: renamed('key-message') });
  expect('register_component refuses a name a pack already provides',
    takenByPack.ok === false && codesOf(takenByPack).includes('DEFINITION_NAME_TAKEN'));
  const edited = chapterMarker();
  edited.template.timeline.end = 49;
  const takenBySession = await call(packed, 'register_component', { declaration: edited });
  expect('register_component refuses a different declaration under a session name',
    takenBySession.ok === false && codesOf(takenBySession).includes('DEFINITION_NAME_TAKEN'));
  expect('a refused registration changes nothing (still 84 definitions)',
    definitionsOf(await call(packed, 'describe_capabilities', {})).length === packDefinitionCount + 1);
  // The core registry would allow `card@9` beside `card@1` and then resolve
  // `card` to the later one; the name check above must prevent that shadowing.
  const builtInStillWorks = await call(packed, 'compile_intent', {
    intent: { specVersion: '5', nodeId: 'c', definition: 'card', inputs: { title: 't' } },
    context: packContext,
  });
  expect('the built-in "card" still resolves to core after a refused shadow attempt',
    builtInStillWorks.ok === true, JSON.stringify(builtInStillWorks.errors ?? []));
  const stillOurs = await call(packed, 'compile_intent', {
    intent: { specVersion: '5', nodeId: 'm', definition: 'chapter-marker', inputs: { title: '未变' } },
    context: packContext,
  });
  expect('the original session component is unchanged after a refused re-registration',
    stillOurs.ok === true && stillOurs.frameCount === 48);

  // --- register_component: rejection classes -----------------------------
  // An `async` arrow: it must be awaited, and it must actually run. (An earlier
  // version wrapped the body as `=> (async () => {...})`, which RETURNS a
  // function instead of running it, so every rejection assertion was skipped
  // while the suite still reported all-green.)
  //
  // Each case uses a FRESH name: `chapter-marker` is already registered by the
  // positive cases above, so reusing it would be refused as DEFINITION_NAME_TAKEN
  // before the declaration's own content is ever examined.
  let rejectedIndex = 0;
  const rejected = async (name, mutate, code) => {
    rejectedIndex += 1;
    const declaration = chapterMarker();
    declaration.name = `rejected-${rejectedIndex}`;
    mutate(declaration);
    const result = await call(packed, 'register_component', { declaration });
    const codes = codesOf(result);
    expect(`register_component rejects: ${name}`,
      result.ok === false && codes.includes(code) && result.definition === undefined,
      JSON.stringify({ ok: result.ok, codes }));
    expect(`  -> phase=definition, severity=error diagnostics only: ${name}`,
      result.ok === false
      && Array.isArray(result.diagnostics)
      && result.diagnostics.length > 0
      && result.diagnostics.every((item) => item.phase === 'definition' && item.severity === 'error'));
  };

  await rejected('an unknown style key (filter)', (d) => { d.template.children[1].filter = 'blur(4px)'; },
    'DECLARATION_STYLE_KEY_FORBIDDEN');
  await rejected('an unknown style key (fontFamily)', (d) => { d.template.children[2].fontFamily = 'Comic Sans MS'; },
    'DECLARATION_STYLE_KEY_FORBIDDEN');
  await rejected('an unknown style key (opacity)', (d) => { d.template.children[0].opacity = 0.5; },
    'DECLARATION_STYLE_KEY_FORBIDDEN');
  await rejected('arithmetic in a frame length', (d) => { d.template.children[0].frame.width = 'vw*2'; },
    'DECLARATION_EXPRESSION_INVALID');
  await rejected('code in a text value', (d) => { d.template.children[2].text = '${process.exit(1)}'; },
    'DECLARATION_TEXT_EXPRESSION_INVALID');
  await rejected('an unknown motion preset', (d) => { d.template.motions[0].preset = 'explode'; },
    'DECLARATION_MOTION_PRESET_UNKNOWN');
  await rejected('a motion target that names no child', (d) => { d.template.motions[0].target = 'nope'; },
    'DECLARATION_MOTION_TARGET_UNKNOWN');
  await rejected('a text expression reading an undeclared input', (d) => { d.template.children[2].text = '$inputs.nope'; },
    'DECLARATION_INPUT_UNKNOWN');
  await rejected('an unsupported spec version', (d) => { d.specVersion = '2'; },
    'DECLARATION_SPEC_VERSION_UNSUPPORTED');
  await rejected('a field outside ComponentDeclaration@1', (d) => { d.algorithms = { motion: { fake: 'v1' } }; },
    'DECLARATION_UNKNOWN_FIELD');
  await rejected('nesting another node', (d) => {
    d.template.children.push({ id: 'nested', type: 'node-instance', definition: 'card', frame: { x: 0, y: 0, width: 8, height: 8 } });
  }, 'DECLARATION_PRIMITIVE_UNSUPPORTED');
  await rejected('more than 64 children', (d) => {
    d.template.children.push(...Array.from({ length: 62 }, (_, index) => ({
      id: `filler-${index}`, type: 'rect', frame: { x: 0, y: 0, width: 8, height: 8 },
    })));
  }, 'DECLARATION_BUDGET_EXCEEDED');
  await rejected('a string longer than 2000 characters', (d) => { d.description = 'a'.repeat(2001); },
    'DECLARATION_BUDGET_EXCEEDED');
  await rejected('more than 32 inputs', (d) => {
    d.inputs.properties = Object.fromEntries(Array.from({ length: 33 }, (_, index) => [`k${index}`, { type: 'string' }]));
  }, 'DECLARATION_BUDGET_EXCEEDED');
  await rejected('an object input schema without properties', (d) => {
    d.inputs.properties.meta = { type: 'object', additionalProperties: false };
  }, 'DECLARATION_FIELD_INVALID');
  await rejected('an object input schema that is not closed', (d) => {
    d.inputs.properties.meta = { type: 'object', properties: {} };
  }, 'DECLARATION_FIELD_INVALID');
  await rejected('an array input schema without bounded maxItems', (d) => {
    d.inputs.properties.list = { type: 'array', items: { type: 'string' } };
  }, 'DECLARATION_FIELD_INVALID');
  await rejected('an input schema that is null', (d) => {
    d.inputs.properties.nothing = null;
  }, 'DECLARATION_FIELD_INVALID');
  await rejected('a component category outside the core vocabulary', (d) => {
    d.component.category = 'widget';
  }, 'DECLARATION_FIELD_INVALID');
  expect('bad input schemas never poison the session (chapter-marker still compiles)',
    (await call(packed, 'compile_intent', {
      intent: { specVersion: '5', nodeId: 'still-valid', definition: 'chapter-marker', inputs: { title: '仍可用' } },
      context: packContext,
    })).ok === true);

  // (There is no pack-contributed-motion case here: the open pack vocabulary
  // contributes no motions, so core's baseline and the composed set select the
  // same presets. The unknown-set refusal is still exercised below.)
  const unknownSet = await call(packed, 'register_component', {
    declaration: { ...chapterMarker(), name: 'no-such-set' },
    algorithmSetVersion: 'missing@1',
  });
  expect('register_component refuses an unknown algorithmSetVersion',
    unknownSet.ok === false && codesOf(unknownSet).includes('ALGORITHM_SET_NOT_FOUND'),
    JSON.stringify(codesOf(unknownSet)));

  // --- rejections that need a viewport: resolved at compile time -------
  // A declaration cannot know the viewport, so an out-of-frame child is
  // refused when the template is expanded, with the stable code kept.
  const outside = chapterMarker();
  outside.name = 'outside-marker';
  outside.template.children[0].frame.x = 4000;
  const outsideRegistered = await call(packed, 'register_component', { declaration: outside });
  expect('a declaration whose frame leaves the viewport still registers (the viewport is unknown yet)',
    outsideRegistered.ok === true, JSON.stringify(codesOf(outsideRegistered)));
  const outsideCompiled = await call(packed, 'compile_intent', {
    intent: { specVersion: '5', nodeId: 'o', definition: 'outside-marker', inputs: { title: 'x' } },
    context: packContext,
  });
  expect('compile_intent refuses it with DECLARATION_FRAME_OUTSIDE',
    outsideCompiled.ok === false && codesOf(outsideCompiled).includes('DECLARATION_FRAME_OUTSIDE'),
    JSON.stringify(codesOf(outsideCompiled)));
  expect('the frame rejection is reported at phase=definition',
    outsideCompiled.errors?.every((item) => item.phase === 'definition') === true);

  // The unknown-input case is about the CALL, not the schema: the caller
  // passes a key the declaration never declared, and core refuses it.
  const unknownInput = await call(packed, 'compile_intent', {
    intent: {
      specVersion: '5',
      nodeId: 'u',
      definition: 'chapter-marker',
      inputs: { kicker: 'k', title: 't', notAnInput: 'x' },
    },
    context: packContext,
  });
  expect('compile_intent refuses an unknown input key in the call (core: DEFINITION_UNKNOWN_INPUT)',
    unknownInput.ok === false && codesOf(unknownInput).includes('DEFINITION_UNKNOWN_INPUT'),
    JSON.stringify(codesOf(unknownInput)));

  // After every refusal the session still holds exactly its valid components.
  const finalState = await call(packed, 'describe_capabilities', {});
  expect('the session holds only the accepted components',
    finalState.sessionComponents?.map((item) => item.name).sort().join(',') === 'chapter-marker,outside-marker',
    JSON.stringify(finalState.sessionComponents?.map((item) => item.name)));

  const unregistered = await call(packed, 'unregister_component', { name: 'outside-marker' });
  expect('unregister_component removes one session component',
    unregistered.ok === true && unregistered.removed?.name === 'outside-marker',
    JSON.stringify(unregistered.diagnostics ?? []));
  const afterUnregister = await call(packed, 'describe_capabilities', {});
  expect('an unregistered component is no longer listed',
    afterUnregister.sessionComponents?.map((item) => item.name).join(',') === 'chapter-marker');
  const missingUnregister = await call(packed, 'unregister_component', { name: 'missing-component' });
  expect('unregister_component refuses an unknown session component',
    missingUnregister.ok === false && codesOf(missingUnregister).includes('SESSION_COMPONENT_NOT_FOUND'));
  const resetSession = await call(packed, 'reset_session', {});
  expect('reset_session removes every session component',
    resetSession.ok === true && Array.isArray(resetSession.removed) && resetSession.removed.length === 1,
    JSON.stringify(resetSession.diagnostics ?? []));
  const afterReset = await call(packed, 'describe_capabilities', {});
  expect('the session is empty after reset_session',
    Array.isArray(afterReset.sessionComponents) && afterReset.sessionComponents.length === 0);
  const removedCompile = await call(packed, 'compile_intent', {
    intent: { specVersion: '5', nodeId: 'gone', definition: 'chapter-marker', inputs: { title: 't' } },
    context: packContext,
  });
  expect('a reset session component no longer compiles',
    removedCompile.ok === false && codesOf(removedCompile).includes('DEFINITION_NOT_FOUND'));
} finally {
  await packed.close();
}

// ---------------------------------------------------------------------------
// Server 3: a manifest that cannot be loaded. A pack load failure must never
// be silent: the server stays usable with the built-ins, says so on stderr,
// and every affected tool response carries `packLoadError`.
// ---------------------------------------------------------------------------

console.log('');
console.log('--- server 3: TOVIDEO_PACK_MANIFEST points at a broken manifest ---');
const brokenDir = await mkdtemp(join(tmpdir(), 'mcp-broken-manifest-'));
const brokenManifestPath = join(brokenDir, 'pack-manifest.json');
let broken = null;
try {
  // Built from the real manifest, so the failure is exactly one missing dist
  // entry and nothing else: the pack that was never built.
  const real = JSON.parse(await readFile(manifestPath, 'utf8'));
  real.packs[real.packs.length - 1].entry = 'never-built-pack/dist/index.js';
  await writeFile(brokenManifestPath, JSON.stringify(real), 'utf8');

  broken = await connect({ TOVIDEO_PACK_MANIFEST: brokenManifestPath });
  const brokenDescribed = await call(broken, 'describe_capabilities', {});
  expect('a broken manifest does not crash the server (describe_capabilities answers)',
    brokenDescribed.ok === true);
  expect('a broken manifest yields packsLoaded:false', brokenDescribed.packsLoaded === false);
  expect('a broken manifest yields an empty packs list', brokenDescribed.packs?.length === 0);
  expect('describe_capabilities carries a packLoadError with a stable code',
    brokenDescribed.packLoadError?.code === 'PACK_IMPORT_FAILED',
    JSON.stringify(brokenDescribed.packLoadError));
  expect('the packLoadError names the offending pack',
    brokenDescribed.packLoadError?.pack === 'editorial-diagram',
    JSON.stringify(brokenDescribed.packLoadError?.pack));
  expect('the packLoadError names the manifest path',
    brokenDescribed.packLoadError?.manifestPath === brokenManifestPath);
  expect('with a broken manifest the catalog falls back to the four built-ins',
    definitionsOf(brokenDescribed).length === 4);
  expect('with a broken manifest the default set is core\'s baseline',
    brokenDescribed.defaultAlgorithmSetVersion === 'studio-default@4');

  const brokenCompile = await call(broken, 'compile_intent', {
    intent: { specVersion: '5', nodeId: 'km', definition: 'key-message', inputs: { message: 'x' } },
    context: { ...context, algorithmSetVersion: brokenDescribed.defaultAlgorithmSetVersion },
  });
  expect('compile_intent still answers with a broken manifest (and reports the missing pack definition)',
    brokenCompile.ok === false && codesOf(brokenCompile).includes('DEFINITION_NOT_FOUND'),
    JSON.stringify(codesOf(brokenCompile)));
  expect('compile_intent carries packsLoaded:false and the same packLoadError',
    brokenCompile.packsLoaded === false && brokenCompile.packLoadError?.code === 'PACK_IMPORT_FAILED');

  // The declarative entry must keep working when packs could not be loaded.
  const builtinRegistration = await call(broken, 'register_component', { declaration: chapterMarker() });
  expect('register_component works without packs (session components need no pack)',
    builtinRegistration.ok === true, JSON.stringify(codesOf(builtinRegistration)));
  const builtinCompile = await call(broken, 'compile_intent', {
    intent: { specVersion: '5', nodeId: 'm', definition: 'chapter-marker', inputs: { kicker: 'k', title: 't' } },
    context: { ...context, algorithmSetVersion: brokenDescribed.defaultAlgorithmSetVersion },
  });
  expect('a session component compiles in the built-in-only world',
    builtinCompile.ok === true, JSON.stringify(builtinCompile.errors ?? []));
} finally {
  if (broken !== null) await broken.close();
  await rm(brokenDir, { recursive: true, force: true });
}

console.log('--- server 4: free scenes (freeze_scene / inspect_scene) ---');
// A drawing that uses what the declarative vocabulary cannot express: a
// gradient, a glow filter, free paths. Static vector, no text.
const SCENE = [
  '<svg viewBox="0 0 1280 540">',
  '<defs><linearGradient id="sky" x1="0" y1="0" x2="0" y2="1">',
  '<stop offset="0" stop-color="#1a1033"/><stop offset="100%" stop-color="#3b1d5e"/></linearGradient>',
  '<filter id="glow"><feGaussianBlur stdDeviation="8"/></filter></defs>',
  '<rect width="1280" height="540" fill="url(#sky)"/>',
  '<circle cx="640" cy="270" r="80" fill="#FFD700" filter="url(#glow)"/></svg>',
].join('');
/**
 * Arguments of a valid beat-locked loop freeze: 120 bpm at 30 fps is 15
 * frames per beat, and 30 frames is a whole number of beats (2).
 */
const BEAT_BASE = {
  svg: SCENE, name: 'selftest-beat', viewport: { width: 1280, height: 540 },
  frameCount: 30, frameRate: { numerator: 30, denominator: 1 },
};
const scenes = await connect({ TOVIDEO_PACK_MANIFEST: manifestPath });
try {
  const listed = await scenes.listTools();
  /** The published freeze_scene tool, for assertions on its schema and text. */
  const freezeTool = listed.tools.find((tool) => tool.name === 'freeze_scene');
  for (const name of ['freeze_scene', 'inspect_scene']) {
    expect(`tools/list exposes ${name}`, listed.tools.some((tool) => tool.name === name));
  }

  const inspected = await call(scenes, 'inspect_scene', { svg: SCENE });
  expect('inspect_scene accepts a legal drawing', inspected.ok === true, JSON.stringify(inspected.errors));
  expect('inspect_scene returns a 64-hex hash', /^[0-9a-f]{64}$/u.test(inspected.hash ?? ''));
  // svg, defs, linearGradient, 2 stops, filter, feGaussianBlur, rect, circle.
  expect('inspect_scene reports stats', inspected.stats?.elements === 9, JSON.stringify(inspected.stats));
  const respelled = await call(scenes, 'inspect_scene', {
    svg: SCENE.replace('fill="#FFD700"', 'fill="rgb(255, 215, 215)"').replace('fill="rgb(255, 215, 215)"', 'fill="gold"'),
  });
  expect('the same drawing typed differently has the same hash',
    respelled.hash === inspected.hash, `${inspected.hash?.slice(0, 12)} vs ${respelled.hash?.slice(0, 12)}`);

  for (const [label, svg, code] of [
    ['a script', SCENE.replace('</svg>', '<script>alert(1)</script></svg>'), 'SVG_FORBIDDEN_ELEMENT'],
    ['an external reference', SCENE.replace('fill="url(#sky)"', 'fill="url(http://evil/x.svg#g)"'), 'SVG_EXTERNAL_REFERENCE'],
    ['no viewBox', SCENE.replace(' viewBox="0 0 1280 540"', ''), 'SVG_NO_VIEWBOX'],
  ]) {
    const rejectedScene = await call(scenes, 'inspect_scene', { svg });
    expect(`inspect_scene refuses ${label}`, rejectedScene.ok === false && codesOf(rejectedScene).includes(code),
      JSON.stringify(codesOf(rejectedScene)));
  }

  const frozen = await call(scenes, 'freeze_scene', {
    svg: SCENE, name: 'selftest-scene', viewport: { width: 1280, height: 540 }, frameCount: 30,
    // freefilm P0-2: `workspace` must be schema-exposed so callers can derive
    // keys for their own workspace instead of the ws-demo default (which the
    // ingest host rejects as cross-workspace).
    workspace: 'ws-selftest',
  });
  if (frozen.ok) {
    expect('freeze_scene echoes the asset hash', frozen.assetHash === inspected.hash,
      `${inspected.hash?.slice(0, 12)} vs ${String(frozen.assetHash).slice(0, 12)}`);
    expect('freeze_scene returns the package texts',
      typeof frozen.scene?.package?.manifestText === 'string' && typeof frozen.scene?.package?.bundleText === 'string');
    {
      const manifestForWs = JSON.parse(frozen.scene?.package?.manifestText ?? '{}');
      expect('freeze_scene derives the manifest keys for the requested workspace',
        manifestForWs.manifestKey === `video/ws-selftest/nodes/${manifestForWs.bundleHash}.manifest.json`
        && manifestForWs.bundleKey === `video/ws-selftest/nodes/${manifestForWs.bundleHash}.bundle.json`,
        JSON.stringify({ manifestKey: manifestForWs.manifestKey, bundleKey: manifestForWs.bundleKey }));
    }
    // The echoed SVG IS the asset: its bytes hash to the identity.
    const { createHash } = await import('node:crypto');
    const svgSha = createHash('sha256').update(frozen.scene?.svg ?? '', 'utf8').digest('hex');
    expect('the echoed SVG bytes hash to the asset hash', svgSha === frozen.assetHash,
      `${svgSha.slice(0, 12)} vs ${String(frozen.assetHash).slice(0, 12)}`);
    const manifest = JSON.parse(frozen.scene?.package?.manifestText ?? '{}');
    const bundle = JSON.parse(frozen.scene?.package?.bundleText ?? '{}');
    // transparent: a frozen scene is a layer that paints what its author drew
    // and nothing behind it (see free-scene/src/freeze.ts, BACKGROUND).
    expect('the frozen package declares background "transparent" and its viewport',
      manifest.background === 'transparent' && manifest.viewport?.width === 1280 && manifest.viewport?.height === 540,
      JSON.stringify({ background: manifest.background, viewport: manifest.viewport }));
    expect('the frozen package is exactly one image element and nothing else',
      Array.isArray(bundle.artifact?.scene?.elements) && bundle.artifact.scene.elements.length === 1
      && bundle.artifact.scene.elements[0]?.content?.type === 'image'
      && bundle.artifact.motion?.tracks?.length === 0,
      JSON.stringify(bundle.artifact?.scene?.elements?.map((element) => `${element.id}:${element.kind}`)));
    expect('the package manifest names the asset with the same hash',
      manifest.assets?.length === 1 && manifest.assets[0]?.hash === `sha256:${frozen.assetHash}`,
      JSON.stringify(manifest.assets));
  } else {
    // Not built yet: the tool must fail in the stable way, not crash.
    expect('freeze_scene reports FREE_SCENE_UNAVAILABLE when free-scene is not built',
      codesOf(frozen).includes('FREE_SCENE_UNAVAILABLE'), JSON.stringify(frozen));
  }
  const aspectMismatch = await call(scenes, 'freeze_scene', {
    svg: '<svg viewBox="0 0 100 100"><rect width="100" height="100"/></svg>',
    name: 'square', viewport: { width: 1280, height: 540 },
  });
  expect('freeze_scene refuses a viewBox whose aspect differs from the viewport, or reports the entry as unavailable',
    aspectMismatch.ok === false, 'a square drawing must not be frozen into a 1280x540 viewport');

  // The call itself is checked against the tool's schema. The SDK does not
  // do it, and before the server did, an unknown key was ignored and the
  // tool answered for a call that was never made. These go through the raw
  // client call: a refused call is a tool error, not a JSON body.
  const raw = (name, args) => scenes.callTool({ name, arguments: args });
  const refusals = [
    ['an unknown argument', { svg: SCENE, name: 's', viewport: { width: 1280, height: 540 }, sneaky: true }, 'unknown argument "sneaky"', 'this tool takes: svg, name, viewport'],
    ['a required argument missing', { svg: SCENE, name: 's' }, 'missing required argument "viewport"'],
    ['a wrong type', { svg: SCENE, name: 's', viewport: { width: '1280', height: 540 } }, 'viewport.width must be of type number', 'received 1280'],
    ['a misnamed optional argument', { svg: SCENE, name: 's', viewport: { width: 1280, height: 540 }, framecount: 60 }, 'unknown argument "framecount"', 'frameCount'],
  ];
  for (const [label, args, ...fragments] of refusals) {
    const result = await raw('freeze_scene', args);
    const text = String(result.content?.[0]?.text ?? '');
    expect(`a call with ${label} is refused as a tool error, not answered`,
      result.isError === true && fragments.every((fragment) => text.includes(fragment)),
      `isError=${result.isError} text=${text.slice(0, 160)}`);
  }
  // The suggestion of the right name is the point of listing what is taken.
  {
    const result = await raw('freeze_scene', { svg: SCENE, name: 's', viewport: { width: 1280, height: 540 }, framecount: 60 });
    expect('the refusal lists the accepted arguments', String(result.content?.[0]?.text).includes('frameCount'));
  }
  // A payload with an authority of its own is NOT checked structurally here:
  // the compiler's refusal carries a stable code, which is what a caller
  // needs. A forbidden style key must still come back as a JSON body with
  // DECLARATION_STYLE_KEY_FORBIDDEN, not as schema prose.
  {
    const bad = chapterMarker();
    bad.name = 'schema-does-not-preempt-compiler';
    bad.template.children[0].filter = 'blur(4px)';
    const result = await raw('register_component', { declaration: bad });
    const body = JSON.parse(result.content?.[0]?.text ?? '{}');
    expect('register_component: a structural fault in the declaration is the compiler\'s to report, with its code',
      body.ok === false && codesOf(body).includes('DECLARATION_STYLE_KEY_FORBIDDEN'),
      `isError=${result.isError} codes=${JSON.stringify(codesOf(body))}`);
  }
  // ...while the call around it still is.
  {
    const result = await raw('register_component', { declarationx: chapterMarker() });
    expect('register_component: a misnamed argument is the server\'s to refuse',
      result.isError === true && String(result.content?.[0]?.text).includes('missing required argument "declaration"'),
      String(result.content?.[0]?.text).slice(0, 120));
  }

  // --- freeze_scene: beat-locked loop motions ---------------------------
  // `beat` is SHAPE-checked here and nothing more: whether it fits the
  // motion, the frame rate and frameCount is the freeze entry's to judge,
  // and its coded refusals (FREE_SCENE_BEAT_*) must arrive UNCHANGED.
  //
  // Every refusal case below names the LAYER that refuses it, because the
  // two are different answers to a caller: a SCHEMA refusal is an is-error
  // tool failure whose text is prose; a COMPILER refusal is a JSON body with
  // `ok:false` and `errors[].code`. Each case asserts which one it got.
  const beatOf = (over) => {
    const args = { ...BEAT_BASE, ...over };
    // An explicit `undefined` means "do not send this argument", so the
    // entry's own default applies. Deleting it here says that directly,
    // instead of relying on JSON dropping `undefined` on the way out.
    for (const key of Object.keys(args)) if (args[key] === undefined) delete args[key];
    return args;
  };
  /**
   * { isError, text, body } of one raw freeze_scene call. The two layers
   * answer differently and `body` records which: a COMPILER refusal is a JSON
   * body (isError unset); a SCHEMA refusal is prose with isError set, so
   * there is no body and `body` is null. Parsing is therefore attempted, not
   * assumed — an earlier version called JSON.parse unconditionally and
   * crashed on the first schema case, which was the difference itself.
   */
  const beatCall = async (over) => {
    const result = await raw('freeze_scene', beatOf(over));
    const text = String(result.content?.[0]?.text ?? '');
    let body = null;
    try { body = JSON.parse(text); } catch { body = null; }
    return { isError: result.isError === true, text, body };
  };
  /** The compiled motion tracks of a frozen scene, read from its bundle. Null-safe: a refused or schema-blocked call has no scene. */
  const tracksOf = (body) => (body?.scene?.package?.bundleText
    ? JSON.parse(body.scene.package.bundleText).artifact?.motion?.tracks
    : undefined);
  /** One field of the frozen bundle's artifact, or undefined when there is no bundle. */
  const artifactField = (body, pick) => (body?.scene?.package?.bundleText
    ? pick(JSON.parse(body.scene.package.bundleText).artifact)
    : undefined);

  // 120 bpm at 30 fps is 15 frames per beat, and 30 frames is 2 beats. Each
  // beat is one rise to a peak and back (the peak lands on the half-beat),
  // so the keys are 0, 8, 15, 23 and a closing 29: the preset closes on the
  // window end (30), which is not renderable in a 30-frame package, and the
  // core's clampMotionTrack moves it to frameCount-1
  // (node-compiler/src/contract/motion.ts). These values were read off the
  // real entry over this protocol, not derived.
  for (const [motion, target, peak] of [
    ['bounce-soft', 'scene.translateY', -12],
    ['bounce-strong', 'scene.translateY', -24],
    ['pulse', 'scene.scaleY', 1.06],
    ['flash', 'scene.opacity', 0.35],
  ]) {
    const { isError, body, text } = await beatCall({ motion, beat: { bpm: 120 } });
    const tracks = tracksOf(body);
    const rest = motion === 'pulse' ? 1 : (motion === 'flash' ? 1 : 0);
    const label = `freeze_scene loop "${motion}"`;
    expect(`${label}: freezes and reports ok`,
      !isError && body?.ok === true, body ? JSON.stringify(body.errors ?? body) : text.slice(0, 160));
    expect(`${label}: echoes the beat at the top level and in scene.beat`,
      JSON.stringify(body?.beat) === JSON.stringify({ bpm: 120, framesPerBeat: 15, beats: 2 })
      && JSON.stringify(body?.scene?.beat) === JSON.stringify(body?.beat),
      `${JSON.stringify(body?.beat)} / ${JSON.stringify(body?.scene?.beat)}`);
    expect(`${label}: compiles under the loop Algorithm Set in provenance`,
      artifactField(body, (artifact) => artifact?.provenance?.algorithmSetVersion)
      === 'studio-default@4+free-scene-beat@1',
      JSON.stringify(artifactField(body, (artifact) => artifact?.provenance?.algorithmSetVersion)));
    expect(`${label}: produces exactly one motion track on ${target}`,
      Array.isArray(tracks) && tracks.length === 1 && tracks[0]?.target === target,
      JSON.stringify(tracks?.map((track) => track.target)));
    expect(`${label}: the track holds every key, repeated and held (before/after)`,
      tracks?.[0]?.before === 'hold' && tracks?.[0]?.after === 'hold', JSON.stringify(tracks?.[0]));
    expect(`${label}: keys are the full observed array (frames AND values)`,
      JSON.stringify(tracks?.[0]?.keys) === JSON.stringify([
        { frame: 0, value: rest }, { frame: 8, value: peak }, { frame: 15, value: rest },
        { frame: 23, value: peak }, { frame: 29, value: rest },
      ]), JSON.stringify(tracks?.[0]?.keys));
    // A warning is not a refusal: the loop lifts/scales a full-viewport image.
    expect(`${label}: every warning carries a code (none is a bare string)`,
      Array.isArray(body?.warnings) && body.warnings.every((item) => typeof item.code === 'string'));
  }
  // --- refusals that reach the COMPILER ---------------------------------
  // Each of these passes the schema by construction (right SHAPE, wrong
  // meaning), so the freeze entry is the one that refuses. Its answer must
  // be a JSON body whose `errors[].code` is the entry's own string: the
  // documented past mistake is a call layer that re-validated the meaning
  // and turned these coded refusals into schema prose.
  for (const [label, over, code, path] of [
    ['a loop motion without beat', { motion: 'bounce-soft' }, 'FREE_SCENE_BEAT_REQUIRED', '$.beat'],
    ['beat with motion "none"', { motion: 'none', beat: { bpm: 120 } }, 'FREE_SCENE_BEAT_UNUSED', '$.beat'],
    ['beat with the entrance motion "push-in"', { motion: 'push-in', beat: { bpm: 120 } }, 'FREE_SCENE_BEAT_UNUSED', '$.beat'],
    ['beat with the entrance motion "fade-in"', { motion: 'fade-in', beat: { bpm: 120 } }, 'FREE_SCENE_BEAT_UNUSED', '$.beat'],
    ['beat with no motion at all (the default is "none")', { beat: { bpm: 120 } }, 'FREE_SCENE_BEAT_UNUSED', '$.beat'],
    ['a bpm that is not on the frame grid (128 at 30 fps = 14.0625 frames a beat)',
      { motion: 'bounce-soft', beat: { bpm: 128 } }, 'FREE_SCENE_BEAT_NOT_ON_GRID', '$.beat.bpm'],
    // Same code, different rule: the bpm IS on the grid (12 frames a beat)
    // but frameCount is not sent, so the entry's default of 90 applies, and
    // 90 frames are 7.5 beats.
    ['a bpm on the grid with the DEFAULT frameCount (150 bpm: 90 frames is 7.5 beats)',
      { motion: 'bounce-soft', beat: { bpm: 150 }, frameCount: undefined }, 'FREE_SCENE_BEAT_NOT_ON_GRID', '$.frameCount'],
    ['a bpm on the grid with an explicit frameCount that is not whole beats (120 bpm, 40 frames)',
      { motion: 'bounce-soft', beat: { bpm: 120 }, frameCount: 40 }, 'FREE_SCENE_BEAT_NOT_ON_GRID', '$.frameCount'],
  ]) {
    const { isError, body, text } = await beatCall(over);
    // Null-safe on purpose. If the schema ever grew strict enough to stop
    // one of these calls first, `body` would be null — and that must show up
    // as a RED assertion, not as a crash that ends the run before the count
    // is printed (which is what happened when this was `codesOf(body)`).
    const codes = body?.errors?.map((item) => item.code) ?? [];
    expect(`freeze_scene [compiler layer]: ${label} is refused by the freeze entry, not by the schema`,
      !isError && body?.ok === false, `isError=${isError} text=${(body ? JSON.stringify(body) : text).slice(0, 160)}`);
    expect(`freeze_scene [compiler layer]: ${label} keeps its exact code in errors`,
      codes.includes(code), JSON.stringify(codes));
    // The no-downgrade regression: the code arrives as a `code` STRING in
    // `errors`, at the entry's own path — never only inside a sentence.
    expect(`freeze_scene [no downgrade]: ${label} carries code and path as structured fields`,
      Array.isArray(body?.errors) && body.errors.some((item) => item.code === code
        && item.path === path && typeof item.message === 'string' && item.message.length > 0),
      body ? JSON.stringify(body.errors) : `no JSON body; text=${text.slice(0, 160)}`);
  }
  // The VALID request on either side of the refusals above still passes. The
  // body is parsed: a compiler refusal is a JSON body with isError unset, so
  // `!isError` alone would be satisfied by a refused call too.
  {
    const { isError, body, text } = await beatCall({ motion: 'bounce-soft', beat: { bpm: 120 } });
    expect('freeze_scene: the valid loop freeze still passes after the compiler refusals',
      !isError && body?.ok === true, body ? JSON.stringify(body.errors ?? body) : text.slice(0, 160));
  }
  // ...and each refusal has a VALID twin that differs only in the one field
  // that was wrong, so no refusal above is passing because the call itself
  // is unusable.
  for (const [label, over] of [
    ['the loop that lacked a beat, given one', { motion: 'bounce-soft', beat: { bpm: 120 } }],
    ['the "none" scene that carried a beat, without it', { motion: 'none' }],
    ['push-in without a beat (entrance motions are unchanged)', { motion: 'push-in' }],
    ['128 bpm replaced by the next tempo on the grid (120)', { motion: 'bounce-soft', beat: { bpm: 120 } }],
    ['150 bpm with a frameCount that is whole beats (96 = 8 beats)', { motion: 'bounce-soft', beat: { bpm: 150 }, frameCount: 96 }],
  ]) {
    const { isError, body, text } = await beatCall(over);
    expect(`freeze_scene [valid twin]: ${label} freezes`,
      !isError && body?.ok === true,
      body ? JSON.stringify(body.errors ?? body).slice(0, 200) : text.slice(0, 200));
  }
  // --- refusals by the SCHEMA (shape) -----------------------------------
  // These never reach the freeze entry: the CALL is malformed, so the server
  // answers with an is-error tool failure whose text names the field. That
  // is the right layer for a shape fault, and the wrong layer for a meaning
  // fault (see the compiler group above).
  for (const [label, over, fragment] of [
    ['a string bpm', { motion: 'bounce-soft', beat: { bpm: '120' } }, 'beat.bpm must be of type number'],
    ['an unknown property inside beat', { motion: 'bounce-soft', beat: { bpm: 120, foo: 1 } }, 'unknown property "foo" at beat'],
    ['a bpm above the maximum (2000)', { motion: 'bounce-soft', beat: { bpm: 2000 } }, 'beat.bpm must be <= 1000'],
    ['a bpm just above the maximum (1000.5)', { motion: 'bounce-soft', beat: { bpm: 1000.5 } }, 'beat.bpm must be <= 1000'],
    ['a bpm of zero', { motion: 'bounce-soft', beat: { bpm: 0 } }, 'beat.bpm must be > 0'],
    ['a negative bpm', { motion: 'bounce-soft', beat: { bpm: -1 } }, 'beat.bpm must be > 0'],
    ['a bpm that is null', { motion: 'bounce-soft', beat: { bpm: null } }, 'beat.bpm must be of type number'],
    ['a bpm that is a boolean', { motion: 'pulse', beat: { bpm: true } }, 'beat.bpm must be of type number'],
    ['a beat object without bpm', { motion: 'bounce-soft', beat: {} }, 'missing required property "bpm" at beat'],
    ['a beat that is not an object (a number)', { motion: 'pulse', beat: 120 }, 'beat must be of type object'],
    ['a beat that is not an object (an array)', { motion: 'pulse', beat: [120] }, 'beat must be of type object'],
    ['a beat that is null', { motion: 'pulse', beat: null }, 'beat must be of type object'],
  ]) {
    const { isError, text } = await beatCall(over);
    expect(`freeze_scene [schema layer]: ${label} is refused by the schema as a tool error`,
      isError && text.includes(fragment), `isError=${isError} text=${text.slice(0, 200)}`);
    // And it is the SCHEMA speaking, not the entry: no JSON body, no code.
    expect(`freeze_scene [schema layer]: ${label} never reaches the freeze entry (no FREE_SCENE_ code in the answer)`,
      isError && !text.includes('FREE_SCENE_'), text.slice(0, 200));
  }
  {
    // Two-sided proof that the string is not silently turned into 120 and
    // passed on: the schema refuses the STRING, and the NUMBER 120 freezes.
    const stringBpm = await beatCall({ motion: 'bounce-soft', beat: { bpm: '120' } });
    const numberBpm = await beatCall({ motion: 'bounce-soft', beat: { bpm: 120 } });
    expect('freeze_scene: a string bpm is never coerced to a number (the string is refused, the number freezes)',
      stringBpm.isError && numberBpm.body?.ok === true,
      `string isError=${stringBpm.isError}; number ok=${numberBpm.body?.ok}`);
  }

  // --- FREE_SCENE_BEAT_INVALID: no input reaches it through this layer ---
  // The entry raises this code for (a) a field inside `beat` that is not
  // bpm and (b) a bpm that is not a finite number in (0, 1000]. BOTH are
  // shape faults, so the schema refuses every such call first — verified
  // case by case in the loop above and once more here, at the exact
  // boundaries. There is nothing left for the entry to see, and inventing a
  // call that "reaches" it would mean testing a stub, not the protocol.
  // The entry's own handling of this code is covered by free-scene's tests.
  for (const [label, over] of [
    ['an unknown field inside beat', { motion: 'bounce-soft', beat: { bpm: 120, foo: 1 } }],
    ['bpm 0 (the open end of the range)', { motion: 'bounce-soft', beat: { bpm: 0 } }],
    ['bpm above the maximum', { motion: 'bounce-soft', beat: { bpm: 1000.5 } }],
  ]) {
    const { isError, text } = await beatCall(over);
    expect(`freeze_scene [schema layer, boundary]: ${label} is stopped before the entry, so FREE_SCENE_BEAT_INVALID is not reachable from here`,
      isError && !text.includes('FREE_SCENE_BEAT_INVALID'), `isError=${isError} text=${text.slice(0, 160)}`);
  }
  // The two layers agree on where the range ends: a bpm exactly at the
  // maximum is ADMITTED by the schema and judged by the entry (it is on no
  // grid at 30 fps, so the entry refuses it — with ITS code, not the
  // schema's). A schema stricter than the entry would answer here instead.
  {
    const { isError, body, text } = await beatCall({ motion: 'bounce-soft', beat: { bpm: 1000 } });
    expect('freeze_scene: bpm exactly at the maximum (1000) passes the schema and is judged by the entry',
      !isError && body?.ok === false && (body?.errors ?? []).some((item) => item.code === 'FREE_SCENE_BEAT_NOT_ON_GRID'),
      body ? `isError=${isError} codes=${JSON.stringify(codesOf(body))}` : `isError=${isError} text=${text.slice(0, 160)}`);
  }
  expect('freeze_scene: the four loop motions are published in the motion enum',
    ['bounce-soft', 'bounce-strong', 'pulse', 'flash'].every((value) => freezeTool?.inputSchema?.properties?.motion?.enum?.includes(value)));
  expect('freeze_scene: `beat` is published as an object taking only bpm',
    freezeTool?.inputSchema?.properties?.beat?.additionalProperties === false
    && freezeTool?.inputSchema?.properties?.beat?.required?.join(',') === 'bpm');
  expect('freeze_scene: the published description explains entrance vs loop',
    freezeTool?.description?.includes('ENTRANCE') && freezeTool?.description?.includes('LOOPS')
    && freezeTool?.description?.includes('beat.bpm'));
  expect('freeze_scene: the published description lists bpm values verified at 30 fps',
    freezeTool?.description?.includes('30, 40, 45, 50, 60, 72, 75, 90, 100, 120, 150, 180, 200'));

  // ------------------------------------------------------------------ measure_scene
  // Where a drawing PAINTS, for drawings used as parts. Every number below is
  // a KNOWN ANSWER: the drawings are written here with their ink stated in
  // advance, so a wrong measurement shows up as a wrong number.
  console.log('  measure_scene: where a drawing paints');
  const measureTool = listed.tools.find((tool) => tool.name === 'measure_scene');
  expect('tools/list exposes measure_scene', measureTool !== undefined);
  /** Call measure_scene; isError is the schema layer, body is the tool's own answer. */
  const measureCall = async (args) => {
    const result = await scenes.callTool({ name: 'measure_scene', arguments: args });
    const isError = result.isError === true;
    const text = readText(result);
    if (isError) return { isError: true, text, body: null };
    let body = null;
    try { body = JSON.parse(text); } catch { /* left null */ }
    return { isError: false, text, body };
  };
  const measureSchema = measureTool?.inputSchema;
  expect('measure_scene takes svg and an optional viewport, and nothing else',
    measureSchema?.required?.join(',') === 'svg' && measureSchema?.additionalProperties === false
    && Object.keys(measureSchema?.properties ?? {}).sort().join(',') === 'svg,viewport');
  // The description is where an author decides whether to trust the numbers,
  // so it must carry them: what is exact, what is not, by how much.
  expect('measure_scene publishes how it measures and how far to trust it',
    ['measured against the production renderer', 'reliable', 'suggestedviewbox'].every((needle) => measureTool?.description?.toLowerCase().includes(needle)));
  expect('measure_scene: the description gives the measured size of the error, not "somewhat"',
    measureTool?.description?.includes('20–64 px') && !/\bsomewhat\b/u.test(measureTool?.description ?? ''));
  // The safe margin is NOT room to move in: the description must say that a
  // looping part needs its travel on top, and state the travel.
  expect('measure_scene: the description says a looping part needs more than the suggestion, and by how much',
    /A part that LOOPS needs more than the suggestion/iu.test(measureTool?.description ?? '') && /12 px for bounce-soft, 24 for bounce-strong/iu.test(measureTool?.description ?? ''));

  // A 200x120 rectangle at (100,50) on a 640x480 canvas: that is exactly the ink.
  const RECT = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 640 480"><rect x="100" y="50" width="200" height="120" fill="#2468d9"/></svg>';
  const rect = await measureCall({ svg: RECT });
  expect('measure_scene: a plain rectangle is measured exactly', !rect.isError
    && JSON.stringify(rect.body?.ink) === JSON.stringify({ x: 100, y: 50, width: 200, height: 120 }),
    rect.isError ? rect.text.slice(0, 160) : JSON.stringify(rect.body?.ink));
  expect('measure_scene: the margin is the empty space on each side of the ink', !rect.isError
    && JSON.stringify(rect.body?.margin) === JSON.stringify({ left: 100, top: 50, right: 340, bottom: 310 }), JSON.stringify(rect.body?.margin));
  expect('measure_scene: coverage is the painted share of the canvas', !rect.isError && Math.abs(rect.body?.coverage - 24000 / (640 * 480)) < 1e-9,
    String(rect.body?.coverage));
  expect('measure_scene: a drawing with no blur is reliable', !rect.isError && rect.body?.maxBlur === 0 && rect.body?.reliable === true);
  expect('measure_scene: says which rasterizer measured', !rect.isError && rect.body?.measuredBy === 'resvg');
  // "Where the paint is" and "where the canvas may be cut" are two boxes.
  // Cropping flush to the ink changed one of four glowing drawings in Chrome
  // (45 px, 11 on the crop's border); 6 px of margin made all four
  // pixel-identical. The suggestion carries that margin and says so.
  expect('measure_scene: the suggested viewBox is the ink PLUS a stated margin, not the ink', !rect.isError
    && JSON.stringify(rect.body?.suggestedViewBox) === JSON.stringify([94, 44, 212, 132]) && rect.body?.safeMargin === 6,
    JSON.stringify([rect.body?.suggestedViewBox, rect.body?.safeMargin]));
  expect('measure_scene: the description says why the suggestion is not the ink itself',
    /why the suggestion is not the ink itself/iu.test(measureTool?.description ?? '') && /45 px/iu.test(measureTool?.description ?? ''));

  // The gap this tool closes: a small drawing on a big canvas. The package
  // would be the canvas; the part is the ink.
  const SMALL = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 540"><circle cx="200" cy="400" r="60" fill="#e33"/></svg>';
  const small = await measureCall({ svg: SMALL });
  expect('measure_scene: a small drawing on a big canvas is measured as the small drawing', !small.isError
    && JSON.stringify(small.body?.ink) === JSON.stringify({ x: 140, y: 340, width: 120, height: 120 })
    && small.body?.canvas?.width === 1280 && small.body?.canvas?.height === 540,
    small.isError ? small.text.slice(0, 160) : JSON.stringify(small.body?.ink));
  expect('measure_scene: coverage shows how little of the canvas the drawing uses', !small.isError
    && small.body?.coverage < 0.02, String(small.body?.coverage));

  // A stroke is ink, half of it outside the shape.
  const STROKE = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 640 480"><rect x="100" y="100" width="200" height="100" fill="none" stroke="#111" stroke-width="10"/></svg>';
  const stroke = await measureCall({ svg: STROKE });
  expect('measure_scene: a 10 px stroke is measured, 5 px outside the shape on every side', !stroke.isError
    && JSON.stringify(stroke.body?.ink) === JSON.stringify({ x: 95, y: 95, width: 210, height: 110 }), JSON.stringify(stroke.body?.ink));
  // The faintest thing is still ink: a crop meant to lose nothing must see it.
  const FAINT = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 640 480"><circle cx="300" cy="300" r="80" fill="#2468d9" opacity="0.01"/></svg>';
  const faint = await measureCall({ svg: FAINT });
  expect('measure_scene: a shape at 1% opacity counts as painted', !faint.isError && faint.body?.empty === false
    && JSON.stringify(faint.body?.ink) === JSON.stringify({ x: 220, y: 220, width: 160, height: 160 }), JSON.stringify(faint.body?.ink));

  // Nothing painted: said so, not answered with a box at the origin.
  const EMPTY = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 640 480"></svg>';
  const empty = await measureCall({ svg: EMPTY });
  expect('measure_scene: an empty drawing answers empty, with no ink box', !empty.isError && empty.body?.ok === true && empty.body?.empty === true
    && empty.body?.ink === null && empty.body?.paintedPixels === 0 && typeof empty.body?.note === 'string', empty.isError ? empty.text.slice(0, 160) : JSON.stringify(empty.body));
  // ...and a drawing whose everything was REMOVED by sanitizing measures empty too:
  // the tool measures the sanitized bytes, the ones that would be frozen.
  const REMOVED = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 640 480"><!-- <rect width="10" height="10"/> --></svg>';
  const removed = await measureCall({ svg: REMOVED });
  expect('measure_scene: a drawing left empty by sanitizing measures empty', !removed.isError && removed.body?.empty === true && removed.body?.paintedPixels === 0,
    removed.isError ? removed.text.slice(0, 160) : JSON.stringify(removed.body?.ink));

  // The viewport is the space a part is placed in: measured at 320x240 the
  // same rectangle is half the size, and the suggested viewBox (the drawing's
  // own units) does not change.
  const scaled = await measureCall({ svg: RECT, viewport: { width: 320, height: 240 } });
  expect('measure_scene: measured at half the viewport, the ink is half the size', !scaled.isError
    && JSON.stringify(scaled.body?.ink) === JSON.stringify({ x: 50, y: 25, width: 100, height: 60 })
    && scaled.body?.canvas?.width === 320, JSON.stringify(scaled.body?.ink));
  expect('measure_scene: the suggested viewBox stays in the drawing\'s units whatever the viewport', !scaled.isError
    && JSON.stringify(scaled.body?.suggestedViewBox) === JSON.stringify([88, 38, 224, 144]), JSON.stringify(scaled.body?.suggestedViewBox));

  // Reliability, both sides. A narrow blur is exact; a wide one is not, and
  // the tool says so instead of presenting one number as exact.
  const blur = (sigma, region) => `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 640 480"><defs><filter id="g" ${region}><feGaussianBlur stdDeviation="${sigma}"/></filter></defs><rect x="300" y="200" width="200" height="100" fill="#111" filter="url(#g)"/></svg>`;
  const narrow = await measureCall({ svg: blur(4, 'x="-10%" y="-10%" width="120%" height="120%"') });
  expect('measure_scene: maxBlur is the largest Gaussian blur in the drawing', !narrow.isError && narrow.body?.maxBlur === 4, String(narrow.body?.maxBlur));
  expect('measure_scene: a narrow blur is reliable, with no note', !narrow.isError && narrow.body?.reliable === true && narrow.body?.note === undefined);
  const wide = await measureCall({ svg: blur(30, 'x="-100%" y="-100%" width="300%" height="300%"') });
  expect('measure_scene: a wide blur is reported as not reliable, and the note says which way the truth lies', !wide.isError
    && wide.body?.reliable === false && wide.body?.maxBlur === 30 && typeof wide.body?.note === 'string'
    && wide.body.note.includes('Chrome') && wide.body.note.includes('LESS'), wide.isError ? wide.text.slice(0, 160) : JSON.stringify([wide.body?.reliable, wide.body?.note]));

  // Refusals, each at its own layer.
  const forbidden = await measureCall({ svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><script>alert(1)</script></svg>' });
  expect('measure_scene: the sanitizer\'s refusal passes through with ITS code (not schema prose)',
    !forbidden.isError && forbidden.body?.ok === false && codesOf(forbidden.body).includes('SVG_FORBIDDEN_ELEMENT'),
    forbidden.isError ? forbidden.text.slice(0, 160) : JSON.stringify(codesOf(forbidden.body ?? {})));
  const noBox = await measureCall({ svg: '<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="5" height="5"/></svg>' });
  expect('measure_scene: a drawing with no viewBox is refused by the sanitizer', !noBox.isError && noBox.body?.ok === false && codesOf(noBox.body).includes('SVG_NO_VIEWBOX'),
    noBox.isError ? noBox.text.slice(0, 160) : JSON.stringify(codesOf(noBox.body ?? {})));
  for (const [label, args, needle] of [
    ['no svg', {}, 'svg'],
    ['svg is not a string', { svg: 42 }, 'svg'],
    ['viewport without its height', { svg: RECT, viewport: { width: 320 } }, 'height'],
    ['a viewport side of 0', { svg: RECT, viewport: { width: 0, height: 240 } }, 'viewport'],
    ['an unknown field', { svg: RECT, extra: 1 }, 'extra'],
  ]) {
    const refused = await measureCall(args);
    expect(`measure_scene [schema]: ${label} is refused by the schema`, refused.isError && refused.text.includes(needle), `isError=${refused.isError} text=${refused.text.slice(0, 160)}`);
  }
  // The valid twin of every refusal above still passes: the refusals are about
  // what was wrong, not about the tool refusing everything.
  const twin = await measureCall({ svg: RECT, viewport: { width: 320, height: 240 } });
  expect('measure_scene: the valid twin of the refused calls succeeds', !twin.isError && twin.body?.ok === true);
  // The three scene tools agree on what a drawing is: the same hash.
  expect('measure_scene, inspect_scene and freeze_scene sanitize the same way (one hash for one drawing)',
    !rect.isError && rect.body?.hash === (await call(scenes, 'inspect_scene', { svg: RECT })).hash);
} finally {
  await scenes.close();
}

console.log('');
console.log(`${checks} checks: ${checks - failures.length} passed, ${failures.length} failed.`);
if (failures.length > 0) {
  console.log(`MCP self test failed (${failures.length}):`);
  for (const failure of failures) console.log(`- ${failure}`);
  process.exitCode = 1;
} else {
  console.log('MCP self test passed.');
}

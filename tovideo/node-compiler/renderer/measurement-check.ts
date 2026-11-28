/**
 * Self-check for the real resvg MeasurementProvider.
 *
 * It compiles a text-heavy intent with the real provider, then independently
 * rasterizes every returned line and compares the ink width with the width the
 * Artifact publishes. If the compiler's wrapping and the renderer's glyphs ever
 * disagree, this check fails.
 */

import { mkdir, writeFile } from 'node:fs/promises';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { Resvg } from '@resvg/resvg-js';

import { createNodeCompiler } from '../dist/index.js';
import { createFakeAssetProvider } from '../dist/testing.js';
import { createResvgMeasurementProvider } from './measurement.js';

const here = dirname(fileURLToPath(import.meta.url));

const CONTEXT = {
  viewport: { width: 960, height: 900 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'studio-default@4',
  seed: 42,
};

const INTENT = {
  specVersion: '5',
  nodeId: 'real-measurement-check',
  layout: { mode: 'free' },
  children: [
    {
      id: 'title',
      type: 'text',
      text: '语义编译器 Semantic Compiler 中文 😀 İstanbul',
      textStyle: 'title',
      role: 'title',
      frame: { x: 40, y: 40, width: 880, height: 120 },
    },
    {
      id: 'body',
      type: 'text',
      text: '这是一段很长的中文正文，用来验证编译期换行与最终光栅化是否一致；' +
        '如果测量器和渲染器使用的字体不同，换行位置和文本宽度就会漂移。' +
        'Mixed English words such as deterministic, reproducible and backend-independent must also wrap correctly.',
      textStyle: 'body',
      role: 'data',
      frame: { x: 40, y: 200, width: 320, height: 600 },
    },
    {
      id: 'label',
      type: 'text',
      text: 'Grüße aus İstanbul — ııı İİİ şşş ğğğ 😀😀 中文标签',
      textStyle: 'label',
      role: 'label',
      frame: { x: 400, y: 200, width: 260, height: 120 },
    },
  ],
};

function escapeXml(value: string): string {
  return value
    .replace(/&/gu, '&amp;')
    .replace(/</gu, '&lt;')
    .replace(/>/gu, '&gt;')
    .replace(/"/gu, '&quot;')
    .replace(/'/gu, '&apos;');
}

/**
 * Independent rasterizer probe. Intentionally separate from the provider's
 * helper (different x/y and canvas sizing) so a clipping bug in one path shows
 * up as a width mismatch.
 */
function rasterInkWidth(text: string, fontSize: number, fontFamily: string): number {
  if (text.length === 0) return 0;
  const x = fontSize * 2;
  const width = Math.max(64, Math.ceil(text.length * fontSize * 2 + fontSize * 12));
  const height = Math.max(8, Math.ceil(fontSize * 4));
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}">`
    + `<text x="${x.toFixed(3)}" y="${(fontSize * 1.2).toFixed(3)}" font-family="${escapeXml(fontFamily)}" font-size="${fontSize}" fill="#000000">${escapeXml(text)}</text>`
    + '</svg>';
  const image = new Resvg(svg, {
    fitTo: { mode: 'original' },
    font: { loadSystemFonts: true },
    logLevel: 'error',
  }).render();

  let minX = Number.POSITIVE_INFINITY;
  let maxX = Number.NEGATIVE_INFINITY;
  const pixels = image.pixels;
  for (let y = 0; y < image.height; y += 1) {
    const row = y * image.width * 4;
    for (let px = 0; px < image.width; px += 1) {
      const alpha = pixels[row + px * 4 + 3] as number;
      if (alpha > 0) {
        if (px < minX) minX = px;
        if (px > maxX) maxX = px;
      }
    }
  }
  if (maxX >= image.width - 1) {
    throw new Error(`probe canvas was too narrow for "${text.slice(0, 24)}..."`);
  }
  return maxX >= minX ? maxX - minX + 1 : 0;
}

interface LineCheck {
  text: string;
  publishedWidth: number;
  rasterWidth: number;
  delta: number;
}

async function main(): Promise<void> {
  const provider = createResvgMeasurementProvider();
  const compiler = createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: provider,
    },
  });

  const result = await compiler.compile(INTENT, CONTEXT);
  if (!result.ok) {
    console.error('compile failed:');
    for (const error of result.errors) console.error(`- [${error.code}] ${error.phase} ${error.path}: ${error.message}`);
    process.exitCode = 1;
    return;
  }

  const artifact = result.artifact;
  const identity = provider.identity();
  const samples: Array<{
    id: string;
    frame: { x: number; y: number; width: number; height: number };
    fontSize: number;
    fontFamily: string;
    lineHeight: number;
    lines: LineCheck[];
  }> = [];
  let maxDelta = 0;
  let failures = 0;

  for (const element of artifact.scene.elements) {
    if (element.content?.type !== 'text') continue;
    const content = element.content;
    const lines: LineCheck[] = content.lines.map((line) => {
      const rasterWidth = rasterInkWidth(line.text, content.fontSize, content.fontFamily);
      const delta = Math.abs(rasterWidth - line.width);
      maxDelta = Math.max(maxDelta, delta);
      if (delta > 1) failures += 1;
      return { text: line.text, publishedWidth: line.width, rasterWidth, delta };
    });
    samples.push({
      id: element.id,
      frame: element.frame,
      fontSize: content.fontSize,
      fontFamily: content.fontFamily,
      lineHeight: content.lineHeight,
      lines,
    });

    // Layout must have at least as much room as the published line width,
    // unless a single unbreakable unit itself exceeds the requested width.
    const maxLine = Math.max(0, ...content.lines.map((line) => line.width));
    if (maxLine > element.frame.width + 1) {
      failures += 1;
      console.error(`layout overflow: ${element.id} line ${maxLine} > frame ${element.frame.width}`);
    }
  }

  // Text overflow is graded (stage 0.1/0.2): `TEXT_TRUNCATED` is fatal, so a
  // published artifact never carries it; `TEXT_OVERFLOW_RECORDED` is the
  // warning ledger for harmless spill. Neither describes the measurement
  // contract, but a fatal code here would mean this probe fixture was clipped
  // and its raster comparison is meaningless.
  const truncated = artifact.diagnostics.filter((item) => item.code === 'TEXT_TRUNCATED');
  const recorded = artifact.diagnostics.filter((item) => item.code === 'TEXT_OVERFLOW_RECORDED');
  const report = {
    identity,
    identityExposed: artifact.provenance.measurement,
    fontFingerprintLength: identity.fontFingerprint.length,
    maxLineWidthDelta: maxDelta,
    samples,
    textTruncationDiagnostics: truncated,
    textOverflowRecordedDiagnostics: recorded,
    pass: failures === 0 && maxDelta <= 1 && truncated.length === 0,
  };

  const outDir = resolve(here, 'out', 'real-measurement');
  await mkdir(outDir, { recursive: true });
  await writeFile(resolve(outDir, 'report.json'), `${JSON.stringify(report, null, 2)}\n`, 'utf8');

  console.log(`measurement identity: ${identity.id}@${identity.version}`);
  console.log(`font fingerprint: ${identity.fontFingerprint.slice(0, 16)}... (${identity.fontFingerprint.length} hex chars)`);
  console.log(`provenance match: ${artifact.provenance.measurement.fontFingerprint === identity.fontFingerprint ? 'YES' : 'NO'}`);
  console.log('');
  for (const sample of samples) {
    console.log(`[${sample.id}] frame=${sample.frame.width}x${sample.frame.height} fontSize=${sample.fontSize} lines=${sample.lines.length}`);
    for (const line of sample.lines) {
      console.log(`  ${String(line.publishedWidth).padStart(7)} vs ${String(line.rasterWidth).padStart(7)} (Δ${line.delta})  ${line.text.slice(0, 48)}`);
    }
  }
  console.log('');
  console.log(`max line width delta: ${maxDelta}`);
  console.log(`TEXT_TRUNCATED diagnostics (fatal): ${truncated.length}`);
  console.log(`TEXT_OVERFLOW_RECORDED diagnostics (warning ledger): ${recorded.length}`);
  console.log(`RESULT: ${report.pass ? 'PASS' : 'FAIL'}`);
  console.log(`report: ${resolve(outDir, 'report.json')}`);
  if (!report.pass) process.exitCode = 1;
}

await main();

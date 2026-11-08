/**
 * 逐帧 GC/分配剖析（铁律 1 补充）：P5 P95 与 P50 差 4 倍的成因假设——
 * (a) 帧间 GC 暂停（每帧分配大量短命对象）；(b) 特定帧类型（ctrl/墙面/子物）本身慢。
 * 方法：v8 模块 takeHeapSnapshot 太重；用 process.memoryUsage().heapUsed 逐帧采样
 * + --expose-gc 手动全量 GC 对照（跑两次：一次正常、一次每帧前 gc()，差值即 GC 贡献）。
 */
import { performance, PerformanceObserver } from 'node:perf_hooks';
import { makeGeometry, makeScene } from '../fixtures/scene7';
import { deriveFaces } from '../../../src/editor/constraints/geometry/faces';
import { runPipeline } from '../../../src/editor/constraints/pipeline/run';
import type { Face, FaceId, Scene, SceneItem, Snapshot } from '../../../src/editor/constraints/types';

function mulberry32(seed: number): () => number {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function buildPerfSceneAndFrames(nFrames: number): { scene0: Scene; frames: Array<{ itemId: string; px: number; py: number; ctrl: boolean }> } {
  const rnd = mulberry32(20261109);
  const geometry = makeGeometry();
  const items: SceneItem[] = [];
  const addFace = (fid: 'A' | 'B' | 'C', k: number): void => {
    const w = 0.05 + rnd() * 0.25;
    const h = 0.05 + rnd() * 0.25;
    const u = rnd() * (1 - w);
    const v = rnd() * (1 - h);
    const wall = fid !== 'C';
    items.push({
      id: `perf_${fid}_${k}`,
      assetId: 'asset_perf',
      mountType: wall ? (k % 2 === 0 ? 'wall' : 'any') : k % 3 === 0 ? 'floor' : 'any',
      faceId: fid,
      u, v, w, h,
      rotationDeg: 0,
      zBias: rnd() < 1 / 6 ? Math.floor(rnd() * 5) - 2 : undefined,
      tags: wall && k % 2 === 0 ? ['wall-mount-layer'] : undefined,
    });
  };
  for (let k = 0; k < 30; k++) addFace('A', k);
  for (let k = 0; k < 30; k++) addFace('B', k);
  for (let k = 0; k < 40; k++) addFace('C', k);
  const frames: Array<{ itemId: string; px: number; py: number; ctrl: boolean }> = [];
  let px = 640;
  let py = 500;
  for (let f = 0; f < nFrames; f++) {
    const target = items[(f * 7) % items.length]!;
    px += (rnd() * 2 - 1) * 120;
    py += (rnd() * 2 - 1) * 90;
    frames.push({ itemId: target.id, px, py, ctrl: f % 9 === 0 });
  }
  return { scene0: makeScene({ id: 'sc_perf', geometry, items }), frames };
}

const PIPE_OPTS = { snapEnabled: true } as const;

function runOnce(withGc: boolean, nFrames = 100): { times: number[]; heapDeltas: number[] } {
  const { scene0, frames } = buildPerfSceneAndFrames(nFrames);
  const faces: Record<FaceId, Face> = deriveFaces(scene0.geometry, 'perspective');
  let cur: Scene = structuredClone(scene0);
  let lv: Snapshot = { seq: 0, scene: structuredClone(scene0) };
  const times: number[] = [];
  const heapDeltas: number[] = [];
  for (let f = 0; f < nFrames; f++) {
    const fr = frames[f]!;
    if (withGc && globalThis.gc) globalThis.gc();
    const heapBefore = process.memoryUsage().heapUsed;
    const t0 = performance.now();
    const r = runPipeline(
      { scene: cur, faces, drag: { itemId: fr.itemId, frame: { pointer: { x: fr.px, y: fr.py }, modifiers: { alt: false, shift: false, ctrl: fr.ctrl } } }, options: PIPE_OPTS },
      lv,
    );
    times.push(performance.now() - t0);
    heapDeltas.push(process.memoryUsage().heapUsed - heapBefore);
    cur = r.scene;
    lv = r.lastValid;
  }
  return { times, heapDeltas };
}

function stats(times: number[]): { p50: number; p95: number; max: number; mean: number } {
  const s = [...times].sort((a, b) => a - b);
  return {
    p50: s[Math.floor(s.length * 0.5)]!,
    p95: s[Math.floor(s.length * 0.95)]!,
    max: s[s.length - 1]!,
    mean: times.reduce((a, b) => a + b, 0) / times.length,
  };
}

function main(): void {
  // 【升级】用 PerformanceObserver('gc') 统计 minor GC 次数与单次暂停时长——
  // 直接检验"P95 尾部 = GC 暂停叠加"假设：若慢帧时刻与 GC 事件对齐且暂停
  // 量级匹配（~0.1-0.5ms），则降分配对 P95 有直接收益。
  const { PerformanceObserver: PO } = { PerformanceObserver };
  const gcEntries: Array<{ kind: number; dur: number; t: number }> = [];
  const obs = new PO((list) => {
    for (const e of list.getEntries() as Array<{ kind?: number; detail?: { kind?: number }; duration: number; startTime: number }>) {
      // node 22: kind 可能挂在 entry 顶（旧）或 detail（新），两者都探测
      gcEntries.push({ kind: e.detail?.kind ?? e.kind ?? -1, dur: e.duration, t: e.startTime });
    }
  });
  try {
    obs.observe({ entryTypes: ['gc'] });
  } catch {
    console.log('PerformanceObserver(gc) 不可用');
  }

  const { times } = runOnce(false);
  const st = stats(times);
  // observer 回调是异步派发的：同步主循环跑完后等一拍再汇总
  setTimeout(() => {
    const minor = gcEntries.filter((g) => g.kind === 1); // kind 1 = scavenge(minor)
    const major = gcEntries.filter((g) => g.kind !== 1 && g.kind !== -1);
    const minorTotal = minor.reduce((a, g) => a + g.dur, 0);
    console.log(
      `正常(允许GC): P50=${st.p50.toFixed(3)}ms P95=${st.p95.toFixed(3)}ms max=${st.max.toFixed(3)}ms mean=${st.mean.toFixed(3)}ms`,
    );
    console.log(
      `GC 统计: minor=${minor.length} 次(合计 ${minorTotal.toFixed(2)}ms, 单次 max ${Math.max(0, ...minor.map((g) => g.dur)).toFixed(3)}ms) major=${major.length} 次 未知kind=${gcEntries.filter((g) => g.kind === -1).length} 全部事件=${gcEntries.length}`,
    );
    obs.disconnect();
  }, 50);
}

main();

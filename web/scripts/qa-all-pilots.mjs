#!/usr/bin/env node
/**
 * qa-all-pilots.mjs —— 11 个视频 pilot 发布前全量验收总表。
 *
 * 对每个 `.runtime/videos/<name>-pilot/`：
 *   1. ffprobe 成片（时长/分辨率/fps/音轨 presence/大小）
 *   2. ir.json 摘要（elements/effects 数、meta fps/时长与成片一致性）
 *   3. 对照原片 `<name>-v4.mp4` 抽 3 时点 PSNR（早/中/晚）；advent 无原片跳过
 *
 * 输出：JSON 结果表（.runtime/videos/_qa-all-pilots.json）+ 控制台 markdown 总表。
 * 只读验收——不改任何成片；抽帧中间产物写入各 pilot 的 _qa/ 子目录。
 */
import { spawnSync } from 'node:child_process';
import { mkdirSync, readFileSync, writeFileSync, existsSync, statSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const VIDEOS = path.join(ROOT, '.runtime', 'videos');

// pilot 名 → 成片文件名 + 原片 v4 路径 + 三个抽帧时点（秒，早/中/晚）
const PILOTS = {
  advent:    { final: 'advent-pilot-final.mp4',            orig: null,                                      times: null },
  day:       { final: 'studio-ir-final-v2.mp4',            orig: 'day/day-v4.mp4',                          times: [2.0, 7.7, 13.5] },
  disaster:  { final: 'disaster-studio-final.mp4',         orig: 'disaster/disaster-v4.mp4',                times: [1.5, 6.5, 11.5] },
  lightsout: { final: 'lightsout-pilot-final.mp4',         orig: 'lightsout/lightsout-v4.mp4',              times: [2.0, 8.0, 14.9] },
  polished:  { final: 'polished-pilot-final-v2.mp4',       orig: 'polished/polished-v4.mp4',                times: [1.0, 5.0, 9.4] },
  rain:      { final: 'rain-studio-final.mp4',             orig: 'rain/rain-v4.mp4',                        times: [1.5, 5.5, 9.8] },
  speedrun:  { final: 'speedrun-studio-final-v2.mp4',      orig: 'speedrun/speedrun-v4.mp4',                times: [1.0, 4.2, 7.5] },
  spotdiff:  { final: 'studio-ir-final-v2.mp4',            orig: 'spotdiff/spotdiff-v4.mp4',                times: [1.0, 8.0, 14.5] },
  studio:    { final: 'studio-ir-final.mp4',               orig: null, /* studio 是「编辑器本体」演示，无 v4 原片 */ times: null },
  turn:      { final: 'studio-ir-final.mp4',               orig: 'turn/turn-v4.mp4',                        times: [1.0, 6.0, 10.5] },
  versus:    { final: 'studio-ir-final-v2.mp4',            orig: 'versus/versus-v4.mp4',                    times: [0.5, 5.5, 10.2] },
};

function probe(file) {
  const r = spawnSync('ffprobe', ['-v', 'error', '-show_streams', '-show_format', '-of', 'json', file], { encoding: 'utf8' });
  if (r.status !== 0) return { error: r.stderr.slice(0, 300) };
  const d = JSON.parse(r.stdout);
  const v = (d.streams || []).find(s => s.codec_type === 'video');
  const a = (d.streams || []).find(s => s.codec_type === 'audio');
  return {
    width: v?.width, height: v?.height, fps: v?.r_frame_rate,
    duration: parseFloat(d.format?.duration ?? v?.duration ?? '0'),
    audio: a ? `${a.codec_name}/${a.sample_rate}Hz/${a.channels}ch` : 'NONE',
    bytes: statSync(file).size,
  };
}

function grab(mp4, t, out) {
  const r = spawnSync('ffmpeg', ['-y', '-loglevel', 'error', '-ss', String(t), '-i', mp4, '-frames:v', '1', out], { encoding: 'utf8' });
  if (r.status !== 0) throw new Error(`grab failed ${mp4}@${t}: ${r.stderr.slice(0, 200)}`);
  return out;
}

function psnr(aPng, bPng) {
  const r = spawnSync('ffmpeg', ['-i', aPng, '-i', bPng, '-lavfi', 'psnr', '-f', 'null', '-'], { encoding: 'utf8' });
  const m = (r.stderr || '').match(/average:([\d.]+|inf)/);
  return m ? m[1] : 'ERR';
}

const results = [];
for (const [name, cfg] of Object.entries(PILOTS)) {
  const pilotDir = path.join(VIDEOS, `${name}-pilot`);
  const finalPath = path.join(pilotDir, cfg.final);
  const row = { name, final: cfg.final };

  // 1. 成片 probe
  if (!existsSync(finalPath)) {
    row.error = 'FINAL MISSING';
    results.push(row);
    console.error(`!! ${name}: final missing: ${cfg.final}`);
    continue;
  }
  const pr = probe(finalPath);
  Object.assign(row, pr);

  // 2. ir.json
  const irPath = path.join(pilotDir, 'ir.json');
  if (!existsSync(irPath)) {
    row.ir = 'MISSING';
  } else {
    try {
      const ir = JSON.parse(readFileSync(irPath, 'utf8'));
      const meta = ir.meta || {};
      row.ir = {
        elements: (ir.elements || []).length,
        effects: (ir.effects || []).length,
        fps: meta.fps,
        durationSec: meta.durationSec,
        durMatch: Math.abs((meta.durationSec || 0) - pr.duration) < 0.15,
      };
    } catch (e) {
      row.ir = `PARSE FAIL: ${e.message}`;
    }
  }

  // 3. PSNR 三时点（对原片 v4）
  if (cfg.orig && cfg.times) {
    const origPath = path.join(VIDEOS, cfg.orig);
    if (!existsSync(origPath)) {
      row.psnr = `ORIG MISSING: ${cfg.orig}`;
    } else {
      const qaDir = path.join(pilotDir, '_qa');
      mkdirSync(qaDir, { recursive: true });
      row.psnr = {};
      for (const t of cfg.times) {
        const o = grab(origPath, t, path.join(qaDir, `psnr-o-${t}.png`));
        const m = grab(finalPath, t, path.join(qaDir, `psnr-m-${t}.png`));
        row.psnr[t] = psnr(o, m);
      }
    }
  } else {
    row.psnr = 'SKIP (no v4 orig)';
  }

  results.push(row);
  const psnrStr = typeof row.psnr === 'object'
    ? Object.entries(row.psnr).map(([t, v]) => `${t}s=${v}`).join(' ')
    : row.psnr;
  console.log(`== ${name}: ${cfg.final} ${pr.width}x${pr.height} ${pr.fps}fps ${pr.duration.toFixed(2)}s audio=${pr.audio} | els=${row.ir?.elements} effs=${row.ir?.effects} durMatch=${row.ir?.durMatch} | PSNR: ${psnrStr}`);
}

writeFileSync(path.join(VIDEOS, '_qa-all-pilots.json'), JSON.stringify(results, null, 2));
console.log(`\nwritten: .runtime/videos/_qa-all-pilots.json`);

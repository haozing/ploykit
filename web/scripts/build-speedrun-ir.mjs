#!/usr/bin/env node
/**
 * build-speedrun-ir.mjs —— 从 export-speedrun-assets.mjs 的 manifest.json 生成
 * ploykit Video Studio IR（speedrun「贴纸房间速通 any%」复刻）。
 *
 * 映射设计：
 *   base.jpg        → 常驻底图（v2：计时器数字行已擦除——盒+标签重画在底图里）
 *   placed-NN ×30   → 0.17s 间隔极速 pop：scaleIn(0.06→1, back.out, 4f) + move(46px 下落, 4f)
 *                     同锚同窗 atFrame=间隔帧
 *   tmr_host + counter 链（v2 原生重写）
 *                   → 1 个 text 宿主 + N 段 counter 效果（v0.33.1 format/
 *                     decimals/Effect.AtFrame），替代 v1 的 11 张 timer-k.png
 *                     0.5s 步进窗口；段终值 = set 落点真值，罚时 +2s 与 v=10
 *                     格式交叉对齐段边界，定格段 from=to=23.87
 *   still-k ×7      → RUN_END 后整帧快照序列（礼花飞行/WR 分层 stagger/CTA 全部 stepped）
 *   text hook/go/penalty → 字效 PNG 窗口元素
 *   fontAssets      → Baloo 2 Variable（计时器数字品牌字体，family 遮蔽消费）
 *
 * 近似声明（v2 更新）：
 *   - 计时器连续毫秒跳字 → 原生 counter 离散链 2 帧网格（0.067s/步，与原片
 *     20fps 的 0.05s 计时粒度同量级）；罚时 +2s 与 v=10 格式交叉对齐段边界
 *   - 字重：原片数字 Baloo 800，原生 .el-text 锁 400 → 偏细（如实记录）
 *   - 计时器整秒 pop 缩放、罚时 shake、白闪等微动效仍不表达
 *   - 礼花粒子 → still 快照阶梯（无粒子系统）
 *   - 运镜轻推（z 1.0→1.06）省略
 *
 * 用法：node web/scripts/build-speedrun-ir.mjs → .runtime/videos/speedrun-pilot/ir.json
 */
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(SCRIPT_DIR, '..', '..');
const PILOT_DIR = path.join(ROOT, '.runtime', 'videos', 'speedrun-pilot');
const manifest = JSON.parse(readFileSync(path.join(PILOT_DIR, 'manifest.json'), 'utf8'));

const FPS = 30;
const F = (t) => Math.ceil(t * FPS - 1e-9);
const DUR_FRAMES = Math.ceil(manifest.total * FPS);

const el = (o) => o;
const words = [];
const addWord = (text, t) => words.push({ index: words.length, text, start: t, end: t + 0.03, source: 'manual' });
addWord('t_go', manifest.goAt);
addWord('t_hook', 0.1);
addWord('t_penalty', manifest.penaltyAt);
addWord('t_wr', manifest.runEnd);
words.sort((a, b) => a.start - b.start);
words.forEach((w, i) => { w.index = i; });

const elements = [];
let idn = 0;
const nid = (p) => `${p}_${String(++idn).padStart(2, '0')}`;

/* 1) 底图（常驻，t=0） */
elements.push(el({
  id: 'el_bg', type: 'image', src: 'video/toolsite/base.jpg',
  x: 0, y: 0, w: 1080, h: 1920, z: 0,
  endFrame: F(manifest.runEnd + 0.10) - 1, // RUN_END 后让位给 still 快照
}));

/* 2) 贴纸 ×30 极速 pop（scaleIn + move 短下落，间隔 stagger 帧锚） */
for (const it of manifest.items) {
  const startF = F(it.start);
  const popFr = Math.max(2, Math.round(manifest.dur * FPS)); // 0.12s → 4f
  elements.push(el({
    id: `st_${it.idx}`, type: 'image', src: `video/toolsite/${it.file}`,
    x: it.rect.x, y: it.rect.y, w: it.rect.w, h: it.rect.h,
    z: 10 + it.idx,
    startFrame: startF, endFrame: DUR_FRAMES - 1,
    animations: [
      {
        id: nid('mv'), type: 'move',
        from: { x: it.rect.x, y: it.rect.y - 52 }, // DROP=46px × k≈1.13 → 52 composite px
        to: { x: it.rect.x, y: it.rect.y },
        durationFrames: popFr, easing: 'power2.out', atFrame: startF,
      },
      {
        id: nid('sc'), type: 'scaleIn',
        fromValue: 0.06, toValue: 1,
        durationFrames: popFr + 2, easing: 'back.out', atFrame: startF,
      },
    ],
  }));
}

/* 3) 计时器（v2 原生重写，v0.33.1 能力首战组合）：
 *    11 张 0.5s 步进 timer-k.png 退役 → 1 个 text 宿主 + counter 离散链。
 *
 *    语义复刻（原片 drawComposite 的 timerVal）：
 *      v(t) = t>=runEnd ? 23.87 : (t-itemStart)*timerScale + (t>=penaltyAt ? 2 : 0)
 *    显示 "0:SS.cc"（分钟恒 0：run 5.9s × 4.33 倍率封顶 23.87）。
 *
 *    链构造（探针实证的 capx seek 语义，见 FRICTION v2 记录）：
 *    - capx 逐帧 tl.pause(t, false) → 覆盖中的段 onUpdate 每帧触发，最后
 *      插入的段赢；段的 tl.set 兜底在 at+dur（dur 钳制 [0.3,1.2]s）落地。
 *    - 连续段（from=上段 to）在段起帧显示未来 set 落点值（progress 0 的
 *      onUpdate 写 from，而 from 链接的是未来值）→ 弃用；改离散段
 *      from=to=该帧真值：onUpdate/set 写常量，显示恒等于段帧真值。
 *    - 定格段 from=to=23.87 @runEnd（still 快照接管前也保真）。
 */
const effects = [];
{
  const TS = manifest.timerShell;
  const FZ = TS.digitFontPx; // 58
  // 原生宿主：text 元素（v0.33.1 counter 直挂 textContent）。.el-text 无
  // textAlign 字段 → 文本在 div 内左对齐；Baloo 是比例字（原片 drawMonoDigits
  // 是 tabular 等宽格，'0'advance×7≈233px vs 比例 149-187px 随数位漂移）。
  // 定位取全段串宽的最优固定左边 x=780（探针实测 80 个段串 149-187px，
  // 居中漂移 ≤9.5px）；行高 1.35 → 行盒高 78.3，数字行中心 y≈352-354。
  const lh = FZ * 1.35;
  elements.push(el({
    id: 'tmr_host', type: 'text', text: '0:00.00',
    color: '#5dff9b', fontSize: FZ,
    x: 780, y: 313,
    w: 220, h: Math.round(lh),
    z: 201,
    startFrame: 0, endFrame: F(manifest.runEnd + 0.10) - 1,
  }));

  // 计时真值（照抄原片 timerVal）
  const timerVal = (t) => {
    if (t >= TS.runEnd) return TS.wrFinal;
    const pen = t >= TS.penaltyAt ? TS.penalty : 0;
    return Math.max(0, (t - TS.itemStart) * TS.timerScale + pen);
  };
  // 显示格式：toFixed(2) 不补整数十位 → "0:0{v}"（v<10："0:09.89"）/
  // "0:{v}"（v≥10："0:10.18"）。
  const fmtOf = (v) => (v < 9.995 ? '0:0{v}' : '0:{v}');

  // 段链：2 帧网格（与原片 20fps 的 0.05s 计时粒度同量级），**离散段**
  // from=to=该帧真值（探针实证修正：链式 from=prev-to 的连续段在段起帧
  // 会显示未来 1.2s 的值——最后插入的 tween 在 progress 0 写 from，而
  // from 链接的是上段 set 落点值；离散段 from=to 时 onUpdate/set 写常量，
  // 显示恒等于段帧真值，零前导零滞后）。罚时刻与 v=10 交叉对齐段边界
  // （跳变/格式切换正好落在段帧）。定格段 23.87 @runEnd。
  const GRID_F = 2;
  const SET_LAG_F = Math.round(1.2 * FPS); // counter dur 钳制上限 1.2s = set 落点滞后 36 帧
  const runStartF = F(TS.itemStart);          // 26
  const runEndF = F(TS.runEnd);               // 177
  const penaltyF = F(TS.penaltyAt);           // 125
  const crossRawF = F(TS.itemStart + 10 / TS.timerScale); // v=10 时刻 ≈ f95
  const crossF = Math.ceil((crossRawF - runStartF) / GRID_F) * GRID_F + runStartF;

  const bounds = new Set();
  for (let f = runStartF; f <= runEndF; f += GRID_F) bounds.add(f);
  bounds.add(penaltyF);
  bounds.add(crossF);
  // 定格收尾三连（探针实证的 set 落点竞争：段 at+1.2s 处落地的 tl.set 在
  // 该帧是最后写入者——若无段钉住，会显示 1.2s 前的旧值）。runEnd=5.9s 是
  // 奇数帧（177，不在 2 帧网格上）必须显式加；f178（5.933s）是早段 set 的
  // 落点帧，也是 base+host 可见的最后一帧（still-0 从 f179 起整帧接管）。
  bounds.add(runEndF);            // 177：定格 23.87
  bounds.add(runEndF + 1);        // 178：set 落点帧钉住（仍可见）
  // 奇数边界段的 set 落点帧（odd at + 36 = odd landing，无网格段竞争）也要
  // 钉住：penaltyF=125 的 set 落在 f161（5.367s，仍可见），不钉会闪回 16.36。
  // crossF=96 偶数 → 落点 f132 偶数在网格上（段后插入自然赢），无需处理。
  bounds.add(penaltyF + SET_LAG_F); // 125+36=161
  const frames = [...bounds].sort((a, b) => a - b);

  // pre-run 段：0 → 0（t<itemStart 显示 0:00.00，原片 max(0,…) 钳制）
  effects.push({ id: 'cf_00', type: 'counter', atFrame: 0, targetElementId: 'tmr_host',
    params: { from: 0, to: 0, format: '0:0{v}', decimals: 2, color: '#5dff9b' } });
  let seg = 1;
  for (const atF of frames) {
    const frozen = atF >= runEndF;
    const v = frozen ? TS.wrFinal : timerVal(atF / FPS);
    const rv = Number(v.toFixed(2));
    // color param 留 '#5dff9b'（运行态绿）：text 宿主直挂路径不消费
    // params.color（v0.33.1 counterHost 只在 legacy div 路径设色）→
    // 定格变金（原片 frozen #ffd66a）不表达，如实记录。
    effects.push({ id: `cf_${String(seg).padStart(2, '0')}`, type: 'counter',
      atFrame: atF, targetElementId: 'tmr_host',
      params: { from: rv, to: rv, format: fmtOf(rv), decimals: 2, color: '#5dff9b' },
    });
    seg++;
  }
  console.log(`[timer] native chain: ${effects.length} effects (1 pre-run + ${frames.length} discrete steps), grid=${GRID_F}f, penaltyF=${penaltyF}, crossF=${crossF} (raw ${crossRawF}), freeze=${runEndF}+${runEndF + 1}`);
}

/* 4) WR 定格整帧快照 ×7（阶梯窗口，首个覆盖 RUN_END 边界） */
for (const [k, s] of manifest.stills.entries()) {
  const startF = k === 0 ? F(manifest.runEnd + 0.05) : F(s.at);
  const endF = k === manifest.stills.length - 1 ? DUR_FRAMES - 1 : F(manifest.stills[k + 1].at) - 1;
  if (startF >= endF) continue;
  elements.push(el({
    id: `still_${k}`, type: 'image', src: `video/toolsite/${s.file}`,
    x: 0, y: 0, w: 1080, h: 1920, z: 500,
    startFrame: startF, endFrame: endF,
  }));
}

/* 5) 字效三件 */
{
  const t = manifest.texts.hook;
  elements.push(el({
    id: 'el_hook', type: 'image', src: `video/toolsite/${t.file}`,
    x: t.rect.x, y: t.rect.y, w: t.rect.w, h: t.rect.h, z: 300,
    startFrame: F(t.inAt), endFrame: F(t.outAt),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 4, easing: 'power2.out', atFrame: F(t.inAt) },
      { id: nid('sc'), type: 'scaleIn', fromValue: 0.86, toValue: 1, durationFrames: 6, easing: 'back.out', atFrame: F(t.inAt) },
    ],
  }));
}
{
  const t = manifest.texts.go;
  elements.push(el({
    id: 'el_go', type: 'image', src: `video/toolsite/${t.file}`,
    x: t.rect.x, y: t.rect.y, w: t.rect.w, h: t.rect.h, z: 300,
    startFrame: F(t.inAt), endFrame: F(t.outAt) - 1,
    animations: [
      { id: nid('sc'), type: 'scaleIn', fromValue: 0.8, toValue: 1, durationFrames: 5, easing: 'back.out', atFrame: F(t.inAt) },
      { id: nid('fo'), type: 'fadeOut', durationFrames: 2, easing: 'power2.out', atFrame: F(t.outAt) - 3 },
    ],
  }));
}
{
  const t = manifest.texts.penalty;
  elements.push(el({
    id: 'el_penalty', type: 'image', src: `video/toolsite/${t.file}`,
    x: t.rect.x, y: t.rect.y, w: t.rect.w, h: t.rect.h, z: 300,
    startFrame: F(t.inAt), endFrame: F(t.outAt),
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 3, easing: 'power2.out', atFrame: F(t.inAt) },
      { id: nid('sc'), type: 'scaleIn', fromValue: 0.7, toValue: 1, durationFrames: 4, easing: 'back.out', atFrame: F(t.inAt) },
      { id: nid('fo'), type: 'fadeOut', durationFrames: 9, easing: 'power2.out', atFrame: F(t.outAt) - 9 },
    ],
  }));
}

/* 6) split 弹窗 ×4：堆栈窗口元素（每条出现后保持到片尾——原片语义） */
for (const [k, sp] of (manifest.splitsBake || []).entries()) {
  const startF = F(sp.at);
  elements.push(el({
    id: `split_${k}`, type: 'image', src: `video/toolsite/${sp.file}`,
    x: sp.rect.x, y: sp.rect.y, w: sp.rect.w, h: sp.rect.h, z: 250,
    startFrame: startF, endFrame: F(manifest.runEnd + 0.10) - 1,
    animations: [
      { id: nid('fi'), type: 'fadeIn', durationFrames: 3, easing: 'power2.out', atFrame: startF },
      { id: nid('sc'), type: 'scaleIn', fromValue: 0.7, toValue: 1, durationFrames: 6, easing: 'back.out', atFrame: startF },
    ],
  }));
}

/* 7) fontAssets（首战）：Baloo 2 Variable 挂为品牌字体。
 *    消费机制＝family 遮蔽：.el-text 的字体栈第一名是 "Noto Sans SC Sub"，
 *    品牌字体同名注册（weight "1 1000" 全区间）→ 同 weight 候选两条规则，
 *    后声明者（brand 块在 subset 块之后注入）赢——探针实证 Noto 子集保持
 *    unloaded、measureText 宽度 -20px（字形确实换成 Baloo）。
 *    限制如实记录：IR text 元素无 fontFamily/fontWeight 字段（.el-text 锁
 *    400）→ 只能渲染 Baloo 400（原片数字是 800，字重偏细）。 */
const fontAssets = manifest.fontAsset
  ? [{ key: manifest.fontAsset.key, family: manifest.fontAsset.family, weight: manifest.fontAsset.weight }]
  : [];

const ir = {
  schemaVersion: 1,
  meta: { fps: FPS, width: 1080, height: 1920, durationSec: manifest.total },
  script: 'sticker room speedrun any percent. new world record.',
  words, effects, elements, fontAssets,
};

writeFileSync(path.join(PILOT_DIR, 'ir.json'), JSON.stringify(ir));
console.log(`[ir] elements=${elements.length} effects=${effects.length} fonts=${fontAssets.length} words=${words.length} frames=${DUR_FRAMES} → ${path.join(PILOT_DIR, 'ir.json')}`);

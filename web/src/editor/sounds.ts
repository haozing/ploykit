/**
 * 贴纸点击音效（Web Audio 运行时合成，零二进制资产）。
 *
 * 为什么零资产：项目纪律是"壳不自造几何/位姿"——音效同理属于纯 UI 反馈，
 * 不进引擎、不携带业务语义，因此用振荡器/噪声在运行时合成即可，不给
 * 仓库塞任何二进制音频文件（public/ 只保留 sprite 与房间壳图）。
 * 合成参数集中在下表，改听感只动本文件。
 *
 * 「啵～」pop 合成参数（用户口述"洞箫的声音"，取其轻柔悦耳感）：
 *  1. 主体：正弦波短促上滑 chirp——420Hz → 880Hz（约一个八度）、滑程 ~90ms、
 *     快速衰减 envelope（~12ms 冲到峰值、~130ms 衰到静音）；
 *  2. 气声点缀（可选成分）：极短白噪声（~60ms）经 bandpass（中心 ~3.2kHz、
 *     Q≈1）以低音量混入，给"啵"一点柔和的吹气感（对应洞箫的气声成分）；
 *  3. 克制约束：总时长 ≤140ms、峰值 gain ≤0.16——物品库是高频点击操作，
 *     音效只能是"轻拍"不能是"锣鼓"。
 *
 * AudioContext 惰性单例（首次点击才创建；state==='suspended' 先 resume()——
 * 点击是合法手势，符合浏览器 autoplay 策略）。playStickerPop 全程 try/catch：
 * 任何失败静默吞掉，音效播放绝不影响交互。
 * E2E 可测性钩子：每次成功调度发声后写 (window as any).__lsSoundAt = Date.now()。
 */

/** 惰性单例（模块级；首次成功创建后全程复用） */
let audioCtx: AudioContext | null = null;

/** 取/建 AudioContext；环境不支持（极旧浏览器）返回 null 由调用方静默跳过 */
function getAudioCtx(): AudioContext | null {
  if (audioCtx !== null) return audioCtx;
  const Ctor =
    window.AudioContext ??
    (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
  if (typeof Ctor !== 'function') return null;
  audioCtx = new Ctor();
  return audioCtx;
}

/** 贴纸"啵～"：正弦 chirp 420→880Hz（~90ms，快速衰减）+ 极短带通气声。
 *  任何异常静默吞掉（音效失败绝不抛错影响交互）。 */
export function playStickerPop(): void {
  try {
    const ctx = getAudioCtx();
    if (ctx === null) return;
    if (ctx.state === 'suspended') {
      void ctx.resume().catch(() => undefined); // 点击是合法手势，resume 一般即时成功
    }
    const t0 = ctx.currentTime;

    // 1) 主体：正弦上滑 chirp（420→880Hz、~90ms；attack 12ms → 峰值 0.16 → 130ms 衰净）
    const osc = ctx.createOscillator();
    osc.type = 'sine';
    osc.frequency.setValueAtTime(420, t0);
    osc.frequency.exponentialRampToValueAtTime(880, t0 + 0.09);
    const gain = ctx.createGain();
    gain.gain.setValueAtTime(0.0001, t0);
    gain.gain.exponentialRampToValueAtTime(0.16, t0 + 0.012);
    gain.gain.exponentialRampToValueAtTime(0.0001, t0 + 0.13);
    osc.connect(gain);
    gain.connect(ctx.destination);
    osc.start(t0);
    osc.stop(t0 + 0.14);

    // 2) 气声点缀：60ms 白噪声 → bandpass 3.2kHz → 峰值 0.05（洞箫吹气感）
    const samples = Math.max(1, Math.floor(ctx.sampleRate * 0.06));
    const noise = ctx.createBuffer(1, samples, ctx.sampleRate);
    const data = noise.getChannelData(0);
    for (let i = 0; i < samples; i++) data[i] = Math.random() * 2 - 1;
    const src = ctx.createBufferSource();
    src.buffer = noise;
    const bp = ctx.createBiquadFilter();
    bp.type = 'bandpass';
    bp.frequency.value = 3200;
    bp.Q.value = 1;
    const noiseGain = ctx.createGain();
    noiseGain.gain.setValueAtTime(0.0001, t0);
    noiseGain.gain.exponentialRampToValueAtTime(0.05, t0 + 0.01);
    noiseGain.gain.exponentialRampToValueAtTime(0.0001, t0 + 0.06);
    src.connect(bp);
    bp.connect(noiseGain);
    noiseGain.connect(ctx.destination);
    src.start(t0);
    src.stop(t0 + 0.07);

    // E2E 钩子：全部节点调度成功即视为本次发声成功
    (window as unknown as { __lsSoundAt?: number }).__lsSoundAt = Date.now();
  } catch {
    // 静默：音效是纯反馈，失败不影响任何交互路径
  }
}

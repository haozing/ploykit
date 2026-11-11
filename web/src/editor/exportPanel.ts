/**
 * 导出素材包右侧坞（Export Dock）——编辑器的「出货」侧边栏。
 *
 * 左侧物品库是「进料」（从货架挑家具摆进房间），右侧导出坞是「出货」（把摆好
 * 的场景打包成工厂可打印裁剪的素材包 ZIP）——左右心智对称。素材包是多内容物
 * （成品套图预览 / 导出参数 / 下载反馈），故做成货架式滑入面板，而非单个按钮。
 *
 * 纪律：本组件只做 UI 编排，**绝不 import 导出引擎**（export.ts / export-zip.ts）
 * 也绝不触碰引擎状态——所有能力经由 createExportDock 注入的 api 契约
 * （ExportDockApi，由 main.ts 用引擎真实实现组装）。
 *
 * 倍率回调协议（【2026-11-06 波次2】与 main.ts 的约定，取代旧 'ls-export-scale'
 *   window 事件广播——消除 window 全局副作用，事件总线改创建时注入回调）：
 *   面板不持有导出参数的真源。用户切换导出倍率时调 api.onChangeScale(scale)；
 *   main.ts 在回调里更新导出倍率，后续调 api.generateAndDownload 时把该 scale
 *   传给 export.buildStickerExportBundle（当前文档画布 × scale）。面板挂载
 *   完成时立即回调一次当前默认值（2×），保证 main 侧在用户操作前就拿到确定
 *   初值；此后每次单选切换都会再回调。
 *
 * 打印参数回调协议（【2026-11-08 print-pack 波次2】docs/11 §3.8，与倍率回调同款；
 *   【2026-11-08 v2 用户裁决】白边档与板宽**不对用户暴露**——从纸张选择自动推导：
 *   工厂素材包→工厂标准窄白边；选纸→家用 4mm 白边+裁剪线、板宽=纸张横放可印区宽
 *   （背景自动 fit 单页）。UI 只留「打印纸张」一个交互面。面板仍是推导的执行者：
 *   纸张切换时按推导值调 api.onChangeBorderTier / api.onChangePaper /
 *   api.onChangeBoardWidth 三回调，main 侧真源与生成透传协议零改动。挂载完成时
 *   三个回调先各推一次默认推导值（'factory' / '' / 300）。切换**不**触发套图预览
 *   重算——预览是 scale=1 的装饰语义，与导出参数解耦（避免无谓的昂贵重算与竞态）。
 *
 * 贴纸数直调（【2026-11-06 波次2】常开配套，取代旧 'ls-sticker-count' 事件监听）：
 *   面板常开后"展开时刷新"只在挂载发生一次——main.renderFrame 在分件签名变化
 *   时调 handle.updateCounts(count) 直推 billboard 数，面板驱动主按钮禁用态
 *   （真源仍在壳；详见返回的 ExportDockHandle）。
 *
 * 预览自动刷新协议（【2026-11-11 素材包预览自动刷新】ExportDockHandle.notifySceneChanged）：
 *   预览是纯本地渲染（api.renderProductSheet → renderProductSheetPreview，无网络
 *   无登录门），自动刷新不受登录态影响。壳侧（main.renderFrame →
 *   notifyStickerCountChanged 的分件签名变化分支）在场景变化时调
 *   handle.notifySceneChanged()，坞内消化四件事：
 *     1. 防抖 700ms——连续编辑只刷最后一次（AUTO_REFRESH_DEBOUNCE_MS，尾沿触发）；
 *     2. 仅展开时真刷——关闭中只记脏标记（previewDirty），下次展开立即补刷
 *        （不走防抖，flushPreviewDirty）；
 *     3. 生成中跳过——busy 防重入，自动刷新绝不与手动生成并发：在途时记脏，
 *        生成结束（handleGenerate finally）再补一刷；
 *     4. 陈旧结果丢弃——双层令牌：坞级 loadGeneration 只认最新一次 load 恢复
 *        刷新钮态，slot 级 slotToken 只认每格最新一次请求（慢渲染返回时若已有
 *        更新请求，旧结果静默丢弃）。
 *   手动「刷新」钮语义不变：立即、绕过防抖（顺带取消挂起的自动刷）。
 *
 * E2E 钩子（与 export-dock.css 头注释一致）：
 *   - 抽屉拉手          id="btn-export-dock"（❮/❯ 尖角随开合换向）
 *   - 面板容器          id="export-dock-panel"，data-open="true|false"
 *     （【2026-11-06 常开改版】挂载即 setOpen(true)；【2026-11-09 触屏 P0】
 *      默认值按视口分档：桌面 ≥900px 常开，窄屏模态态默认收起）
 *   - 主按钮            id="btn-export-pack"
 *   - 刷新钮            id="btn-export-refresh"
 *   - 套图预览          .exdock-preview-item（白卡 .exdock-preview；
 *                       【2026-11-06 用户裁决】节标题与卡下图注已删）
 *   - 文件清单容器      id="export-file-list"
 *   - 倍率选项（label） data-scale="2|3|4"（内含 name=exdock-scale 的 radio input）
 *   - 纸张选项（label）  data-paper="''|a4|a3|letter|tabloid"（name=exdock-paper；
 *                       '' = 工厂素材包模式。白边档/板宽已随 2026-11-08 v2
 *                       从纸张自动推导，不再有独立选项）
 */
// 【2026-11-08 v2】排版几何真源（paper.ts 纯函数、无 IO 无状态）——板宽自动推导
// 消费其可印区计算；与"绝不 import 导出引擎"纪律不冲突（paper.ts 不是引擎）。
import { designCanvas } from './constraints';
import { printableMm, resolvePrintLayout } from './paper';
import './export-dock.css';

/** 导出坞消费的能力契约（main.ts 按引擎真实实现组装后注入） */
export interface ExportDockApi {
  /** 当前贴纸（billboard 物品）数量 */
  getStickerCount(): number;
  /** 生成素材包 ZIP 并触发浏览器下载；返回文件清单供展示 */
  generateAndDownload(): Promise<{ files: { name: string; bytes: number }[]; zipName: string }>;
  /** 成品套图预览（单张排版图 + 每张贴纸 dataURL/格位——划过放大热区层用；
   *  scale=1，实现较慢可接受——挂载时调一次 + 手动刷新钮 + 场景变化自动刷新
   *  （notifySceneChanged，坞内防抖 700ms），见文件头「预览自动刷新协议」） */
  renderProductSheet(): Promise<{
    url: string;
    h: number;
    stickers: { url: string; x: number; y: number; w: number; h: number }[];
  }>;
  /** 走主状态栏的 notify */
  notify(msg: string): void;
  /** 导出前置门（2026-11-08 导出登录软门）：主按钮点击时最先调用，返回 false
   *  中止本次导出——不弹任何 UI（登录弹层由宿主 React 壳负责，vanilla 层零
   *  auth 依赖）。缺省（不注入）= 无门，现行为零回归。 */
  onExportGate?(): boolean | Promise<boolean>;
  /** 导出倍率变化回调（【波次2】取代 'ls-export-scale' 事件广播）：挂载时先调
   *  一次默认值，此后每次单选切换再调——main 侧在此更新导出倍率真源 */
  onChangeScale(scale: number): void;
  /** 纸张选择变化回调：'' = 工厂素材包模式（不选纸张）；'a4'|'a3'|'letter'|'tabloid' = 纸张载体模式。
   *  挂载时先调一次推默认 ''（main 在用户操作前拿到确定初值）。 */
  onChangePaper(paperId: string): void;
  /** 白边档位变化回调：'factory'=工厂标准（默认）；'home'=家用加宽+裁剪线。挂载先推默认。 */
  onChangeBorderTier(tier: 'home' | 'factory'): void;
  /** 板宽档变化回调（mm）：300|420|500|600，默认 300——纸张模式的 fit/白边换算真源。挂载先推默认。 */
  onChangeBoardWidth(mm: number): void;
}

/** 导出坞对外句柄（【波次2】createExportDock 返回值，取代事件监听式对接） */
export interface ExportDockHandle {
  /** 贴纸数变化直推（取代 'ls-sticker-count' 事件监听）：main.renderFrame 在
   *  billboard 数变化时调用，驱动主按钮禁用态。内部逻辑照旧——0 张禁用引导、
   *  生成中（busy）不抢按钮态；数据也可随时经 api.getStickerCount 复核。 */
  updateCounts(count: number): void;
  /** 场景变化通知（【2026-11-11 素材包预览自动刷新】）：壳侧在场景编辑后调用
   *  （推荐接线：main.renderFrame → notifyStickerCountChanged 的 lastStickerSig
   *  变化分支，紧邻 dockHandle.updateCounts）。坞内防抖 700ms 自动刷新套图
   *  预览；关闭中/生成中只记脏标记（下次展开 / 生成结束补刷）；陈旧结果由
   *  双层令牌丢弃。手动「刷新」钮语义不变（立即、绕过防抖）。 */
  notifySceneChanged(): void;
}

/* ==================== 常量 ==================== */

/** 默认导出倍率：2×（当前文档画布 × 2） */
const DEFAULT_SCALE = 2;

/** 自动刷新防抖窗口：连续编辑合并为最后一次刷新（尾沿触发，见文件头「预览自动刷新协议」） */
const AUTO_REFRESH_DEBOUNCE_MS = 700;

/** 倍率档位：当前文档画布 × scale（与引擎 StickerExportOptions.scale 同语义）。
 *  【2026-11-10 画布参数化】res 小字随当前文档画布现算（designCanvas()）——
 *  画布=每文档属性后写死 1280×720 档位表必漂；档位值（2/3/4）不变。 */
function scaleOptions(): ReadonlyArray<{ scale: number; res: string }> {
  const cv = designCanvas();
  return [2, 3, 4].map((scale) => ({ scale, res: `${cv.width * scale}×${cv.height * scale}` }));
}

/** 默认纸张：'' = 工厂素材包模式（不选纸张，现行为零回归） */
const DEFAULT_PAPER = '';

/** 纸张选项：'' + 四种纸张（id 与 paper.ts PAPER_SIZES 对齐，docs/11 §2.1；
 *  尺寸小字仅供选购不干胶纸参考——排版几何真源在 paper.ts） */
const PAPER_OPTIONS: ReadonlyArray<{
  id: '' | 'a4' | 'a3' | 'letter' | 'tabloid';
  name: string;
  desc: string;
}> = [
  { id: '', name: 'Factory pack', desc: 'No sheet' },
  { id: 'a4', name: 'A4', desc: '210×297mm' },
  { id: 'a3', name: 'A3', desc: '297×420mm' },
  { id: 'letter', name: 'US Letter', desc: '215.9×279.4mm' },
  { id: 'tabloid', name: 'US Tabloid', desc: '279.4×431.8mm' },
];

/* ==================== 小工具 ==================== */

/** DOM 快手：建元素 + 可选类名/文本（text 为空则不设 textContent） */
function el<K extends keyof HTMLElementTagNameMap>(
  tag: K,
  className = '',
  text = '',
): HTMLElementTagNameMap[K] {
  const node = document.createElement(tag);
  if (className !== '') node.className = className;
  if (text !== '') node.textContent = text;
  return node;
}

/** 文件大小展示：KB 一位小数，≥1MB 换 MB，异常值给占位符 */
function formatSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '—';
  if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
  if (bytes >= 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${Math.round(bytes)} B`;
}

/* ==================== 组件 ==================== */

/**
 * 在 root 下构建导出坞 UI（右缘图标按钮 + 滑入面板）并绑定交互。
 * 幂等建议：root 应是专用空容器（index.html 的 #export-dock-root）。
 * 返回 ExportDockHandle（updateCounts 直推入口）。
 */
export function createExportDock(root: HTMLElement, api: ExportDockApi): ExportDockHandle {
  /* ---- 组件状态（全部局部，不碰引擎） ---- */
  let open = false; // 面板展开中（挂载后按视口定默认：桌面常开、窄屏收起）
  let busy = false; // 素材包生成进行中（防重入）
  let scale = DEFAULT_SCALE; // 当前倍率（经 api.onChangeScale 回调推给 main）
  // 【2026-11-08 print-pack 波次2】三个新控件的本地镜像（真源仍在 main——面板
  // 只在 radio 切换时同步镜像并经 api.onChange* 推给 main；见文件头「打印参数
  // 回调协议」）。均不触发套图预览重算（预览是装饰语义，与导出参数解耦）。
  let borderTier: 'home' | 'factory' = 'factory'; // 当前白边档（由纸张推导，挂载时 pushDerivedFromPaper 统一推）
  let paper = DEFAULT_PAPER; // 当前纸张，''=工厂素材包（api.onChangePaper）
  let boardMm = 300; // 当前板宽 mm（由纸张推导；工厂默认 300=manifest mm 桶）
  let previewRequested = false; // 预览是否已请求过（挂载时调一次，之后靠「刷新」）
  // 【2026-11-11 素材包预览自动刷新】运行时态（见文件头「预览自动刷新协议」）：
  let previewDirty = false; // 收到场景变化但还没刷成（关闭中/生成中挂起——补刷依据）
  let autoRefreshTimer: number | undefined; // 防抖定时器 id（尾沿触发；undefined=无挂起）
  let loadGeneration = 0; // 坞级请求世代号：只认最新一次 load 恢复刷新钮态（陈旧收尾不动钮）

  /* ---- 右缘抽屉拉手（2026-11-06 用户裁决：竖排文字 → 贴边拉手 + 方向尖角；
   *  收起时 ❮＝点开、展开时 ❯＝点收，语义走 title/aria-label） ---- */
  const tab = el('button', 'exdock-tab', '❮');
  tab.type = 'button';
  tab.id = 'btn-export-dock';
  tab.title = 'Toggle the Export Sticker Pack panel';
  tab.setAttribute('aria-label', 'Export Sticker Pack');
  tab.setAttribute('aria-controls', 'export-dock-panel');
  tab.setAttribute('aria-expanded', 'false');

  /* ---- 滑入面板骨架 ---- */
  const panel = el('aside', 'exdock-panel');
  panel.id = 'export-dock-panel';
  panel.setAttribute('role', 'dialog');
  panel.setAttribute('aria-label', 'Export Sticker Pack');
  panel.setAttribute('data-open', 'false');

  const head = el('header', 'exdock-head');
  const title = el('h2', 'exdock-title', 'Export Sticker Pack');
  const closeBtn = el('button', 'exdock-close', '×');
  closeBtn.type = 'button';
  closeBtn.title = 'Collapse panel';
  closeBtn.setAttribute('aria-label', 'Collapse export panel');
  head.append(title, closeBtn);

  const body = el('div', 'exdock-body');

  /* ---- 套图预览（挂载即调一次 + 手动刷新 + 场景变化自动刷新）：单张「成品套图」
   *  ＝基准成品式三段排版（上成品大图 / 中尺寸标注 / 下贴纸切割总览），两张竖排
   *  并一张。【2026-11-06 用户裁决】节标题「🖨 套图预览」与卡下图注已删——只留
   *  图 + 刷新。【2026-11-11】自动刷新见文件头「预览自动刷新协议」 ---- */
  const previewSec = el('section', 'exdock-sec');
  const previewHead = el('div', 'exdock-sec-head');
  const refreshBtn = el('button', 'exdock-refresh', '↻ Refresh');
  refreshBtn.type = 'button';
  refreshBtn.id = 'btn-export-refresh'; // E2E 钩子（2026-11-06 补）
  refreshBtn.title = 'Regenerate preview';

  /** 套图预览数据（url + 画布高 + 每贴纸 dataURL/格位——悬浮放大热区层用） */
  interface SheetPreview {
    url: string;
    h: number;
    stickers: { url: string; x: number; y: number; w: number; h: number }[];
  }
  /** 单张预览图（白卡；slot 级令牌防竞态——连点「刷新」只认最新一次请求）。
   *  【2026-11-06 用户验收⑤】划过贴纸放大：套图数据带每贴纸格位（sheet 坐标
   *  系，画布高动态），img 加载后在卡内铺一层透明热区（contain-fit 换算定位，
   *  尺寸变化时 ResizeObserver 重铺）；划过时浮出该贴纸的放大版（exdock-zoom
   *  浮层，位置钳在卡内防裁切），移出即隐。 */
  interface PreviewSlot {
    /** 外层条目（白卡），挂载用 */
    item: HTMLDivElement;
    load(): Promise<void>;
  }
  function makePreviewSlot(alt: string, fetchPreview: () => Promise<SheetPreview>): PreviewSlot {
    const box = el('div', 'exdock-preview');
    const skeleton = el('div', 'exdock-skeleton');
    const img = document.createElement('img');
    img.className = 'exdock-preview-img';
    img.alt = alt;
    img.hidden = true;
    const msg = el('div', 'exdock-preview-msg');
    msg.hidden = true;
    const hotspots = el('div', 'exdock-hotspots'); // 透明热区层（img 加载后铺）
    hotspots.hidden = true;
    const zoom = document.createElement('img');
    zoom.className = 'exdock-zoom';
    zoom.hidden = true;
    zoom.alt = '';
    box.append(skeleton, img, msg, hotspots, zoom);
    const item = el('div', 'exdock-preview-item');
    item.append(box);
    let slotToken = 0; // slot 级令牌：连点「刷新」只认每格最新一次请求
    let sheet: SheetPreview | null = null; // 当前预览数据（重铺热区用）
    /** 热区铺排：sheet 坐标 → img 内容盒 contain-fit 像素坐标（画布高动态，
     *  高≠宽时 img 有 letterbox 留白——映射必须含偏移） */
    function layoutHotspots(): void {
      if (sheet === null || img.hidden) return;
      const rect = img.getBoundingClientRect();
      if (rect.width < 1 || rect.height < 1) return;
      const k = Math.min(rect.width / 900, rect.height / sheet.h);
      const offX = (rect.width - 900 * k) / 2;
      const offY = (rect.height - sheet.h * k) / 2;
      hotspots.replaceChildren(
        ...sheet.stickers.map((st) => {
          const spot = el('div', 'exdock-hotspot');
          spot.style.left = `${offX + st.x * k}px`;
          spot.style.top = `${offY + st.y * k}px`;
          spot.style.width = `${st.w * k}px`;
          spot.style.height = `${st.h * k}px`;
          spot.title = 'Zoom preview';
          let raf = 0;
          const placeZoom = (): void => {
            cancelAnimationFrame(raf);
            raf = requestAnimationFrame(() => {
              // 浮层目标：固定目标宽 170px（源为 scale=2 光栅——小贴纸也够
              // 清晰），高度随比例；超卡高则整比缩小，位置钳在卡内防裁切
              const boxRect = box.getBoundingClientRect();
              const cellRect = spot.getBoundingClientRect();
              let zw = 170;
              let zh = (cellRect.height / Math.max(1, cellRect.width)) * zw;
              const maxH = boxRect.height - 8;
              if (zh > maxH) {
                zw *= maxH / zh;
                zh = maxH;
              }
              const cx = cellRect.left + cellRect.width / 2 - boxRect.left;
              const cy = cellRect.top + cellRect.height / 2 - boxRect.top;
              const zx = Math.min(Math.max(4, cx - zw / 2), Math.max(4, boxRect.width - zw - 4));
              const zy = Math.min(Math.max(4, cy - zh / 2), Math.max(4, boxRect.height - zh - 4));
              zoom.style.left = `${zx}px`;
              zoom.style.top = `${zy}px`;
              zoom.style.width = `${Math.round(zw)}px`;
              zoom.src = st.url;
              zoom.hidden = false;
            });
          };
          spot.addEventListener('mouseenter', placeZoom);
          spot.addEventListener('mouseleave', () => {
            cancelAnimationFrame(raf);
            zoom.hidden = true;
          });
          return spot;
        }),
      );
      hotspots.hidden = sheet.stickers.length === 0;
    }
    new ResizeObserver(() => layoutHotspots()).observe(box); // 卡尺寸变化（坞开合/窗口）重铺
    const slot: PreviewSlot = {
      item,
      async load() {
        const token = ++slotToken;
        skeleton.hidden = false;
        img.hidden = true;
        msg.hidden = true;
        hotspots.hidden = true;
        hotspots.replaceChildren();
        zoom.hidden = true;
        try {
          const preview = await fetchPreview();
          if (token !== slotToken) return;
          sheet = preview;
          // 卡片比例跟随套图实际比例（【2026-11-06 用户验收⑫】白底套图宽 900，
          // 高随件数动态——固定 1:1 会让竖长套图左右出大留白；卡包住内容即无留白）
          box.style.aspectRatio = `900 / ${Math.max(1, preview.h)}`;
          img.src = preview.url;
          skeleton.hidden = true;
          img.hidden = false;
          layoutHotspots(); // src 已缓存时 load 事件可能不再触发——直接铺一次
        } catch {
          if (token !== slotToken) return;
          skeleton.hidden = true;
          msg.hidden = false;
          msg.textContent = 'Generation failed — click Refresh to retry';
        }
      },
    };
    return slot;
  }
  const productSlot = makePreviewSlot(
    'Product sheet (top: room render · middle: size annotations · bottom: sticker cut overview)',
    () => api.renderProductSheet(),
  );
  previewHead.append(refreshBtn);
  previewSec.append(previewHead, productSlot.item);

  /** 拉取预览（竞态由坞级世代号 + slot 独立令牌双层兜底；挂载即调一次，之后靠
   *  「刷新」钮与场景变化自动刷新）。发起即视为追平脏标记——加载途中若又有场景
   *  变化，壳会再走 notifySceneChanged → 防抖补刷。 */
  async function loadPreview(): Promise<void> {
    previewRequested = true;
    previewDirty = false;
    const gen = ++loadGeneration;
    refreshBtn.disabled = true;
    try {
      await productSlot.load();
    } finally {
      if (gen === loadGeneration) refreshBtn.disabled = false; // 旧请求收尾不抢新请求的钮态
    }
  }

  /* ---- 预览自动刷新（【2026-11-11】notifySceneChanged 的坞内消化，见文件头协议）---- */
  /** 取消挂起的自动刷（手动刷新/重新调度/收起前调用，防旧定时器空放） */
  function cancelAutoRefresh(): void {
    if (autoRefreshTimer !== undefined) {
      window.clearTimeout(autoRefreshTimer);
      autoRefreshTimer = undefined;
    }
  }
  /** 场景变化入口：只记脏 + 展开且空闲时才排防抖刷；触发瞬间再复核（窗口期内
   *  可能翻转为关闭/生成中——此时不动，退回脏标记路径等补刷） */
  function scheduleAutoRefresh(): void {
    previewDirty = true;
    if (!open || busy) return;
    cancelAutoRefresh();
    autoRefreshTimer = window.setTimeout(() => {
      autoRefreshTimer = undefined;
      if (!open || busy) return;
      void loadPreview();
    }, AUTO_REFRESH_DEBOUNCE_MS);
  }
  /** 脏标记补刷（展开 / 生成结束时调用）：打开且空闲才真刷，否则留脏等下次 */
  function flushPreviewDirty(): void {
    if (!previewDirty || !open || busy) return;
    void loadPreview(); // loadPreview 内清脏
  }
  refreshBtn.addEventListener('click', () => {
    cancelAutoRefresh(); // 手动语义不变：立即刷、绕过防抖，顺带取消挂起的自动刷
    void loadPreview();
  });

  /* ---- 主按钮可用态（【2026-11-06 用户裁决】计数条 UI 已删——数量随预览图自见；
   *  0 张时禁用引导的逻辑保留，真源仍在壳） ---- */
  function applyCountState(n: number): void {
    if (n <= 0) {
      mainBtn.disabled = true;
      mainBtn.title = 'Add stickers from the shelf first';
    } else if (!busy) {
      mainBtn.disabled = false;
      mainBtn.title = 'Generate sticker pack ZIP and download';
    }
  }
  function refreshCount(): void {
    applyCountState(api.getStickerCount());
  }

  /* 【波次2】常开坞的主按钮态实时刷新：壳（main.renderFrame）在 billboard 数
   * 变化时经返回句柄的 updateCounts 直推（取代旧 'ls-sticker-count' 事件监听
   * ——window 全局副作用拆除，数据流点对点可追溯）。
   * 【2026-11-11】自动刷新入口同句柄：notifySceneChanged → scheduleAutoRefresh。 */
  const handle: ExportDockHandle = {
    updateCounts(count: number): void {
      applyCountState(count);
    },
    notifySceneChanged(): void {
      scheduleAutoRefresh();
    },
  };

  /* ---- 导出倍率（回调桥：见文件头「倍率回调协议」） ---- */
  const scaleSec = el('section', 'exdock-sec');
  const scaleHead = el('div', 'exdock-sec-head');
  const scaleLabel = el('span', 'exdock-label', '📐 Export scale');
  scaleHead.append(scaleLabel);
  const scaleRow = el('div', 'exdock-scales');
  const scalePairs: { input: HTMLInputElement; optEl: HTMLLabelElement; scale: number }[] = [];

  function syncScaleChecked(): void {
    for (const pair of scalePairs) {
      pair.optEl.classList.toggle('is-on', pair.scale === scale);
    }
  }
  function pushScale(): void {
    api.onChangeScale(scale);
  }

  for (const opt of scaleOptions()) {
    const optEl = document.createElement('label');
    optEl.className = 'exdock-scale-opt';
    optEl.setAttribute('data-scale', String(opt.scale)); // E2E 钩子
    const input = document.createElement('input');
    input.type = 'radio';
    input.name = 'exdock-scale';
    input.value = String(opt.scale);
    input.checked = opt.scale === scale;
    input.addEventListener('change', () => {
      if (!input.checked) return;
      scale = opt.scale;
      syncScaleChecked();
      pushScale();
    });
    optEl.append(input, el('span', 'exdock-scale-x', `${opt.scale}×`), el('span', 'exdock-scale-res', opt.res));
    scaleRow.appendChild(optEl);
    scalePairs.push({ input, optEl, scale: opt.scale });
  }
  scaleSec.append(scaleHead, scaleRow);

  /* ---- 白边档位 / 打印纸张 / 板宽（【2026-11-08 print-pack 波次2】docs/11 §3.8） ----
   *  三节全部照 scaleSec 的 DOM 结构与 E2E 钩子模式（radio 卡片 + data-* 属性 +
   *  is-on 选中态），复用同一套样式类——不新增 CSS。切换即推回调（同 pushScale
   *  模式：镜像变量 + syncChecked + push）；挂载尾部三个回调各推一次默认值。 */

  /**
   * 单选卡行构建器（scaleSec 同款 DOM：label[data-*] > 视觉隐藏 radio + 主文案
   * [+.exdock-scale-res 小字]，选中态 JS 同步 .is-on）。三个新控件共用，避免
   * 三份逐字复制；E2E 钩子 = label 上的 data-<dataAttr> 属性。getSelected 取
   * 闭包外的镜像变量（面板不持真源——值变化由调用方 onPick 写回镜像后手动
   * 调 syncChecked，与 scaleSec 完全同构）。
   */
  function buildRadioCards(opts: {
    /** radio 组名（表单语义 + E2E 可按 name 查询） */
    groupName: string;
    /** label 上的 data-* 属性名（不含 'data-' 前缀，如 'tier'） */
    dataAttr: string;
    /** 选项清单（value 是 data-xx 属性 / radio.value 的字符串形态） */
    options: ReadonlyArray<{ value: string; name: string; desc?: string }>;
    /** 读当前选中值（闭包读面板镜像变量，syncChecked 时取最新） */
    getSelected(): string;
    /** 选中变化回调（调用方写镜像 + syncChecked + push 回调） */
    onPick(value: string): void;
  }): { row: HTMLDivElement; syncChecked(): void } {
    const row = el('div', 'exdock-scales');
    const pairs: { input: HTMLInputElement; optEl: HTMLLabelElement; value: string }[] = [];
    for (const opt of opts.options) {
      const optEl = document.createElement('label');
      optEl.className = 'exdock-scale-opt';
      optEl.setAttribute(`data-${opts.dataAttr}`, opt.value); // E2E 钩子
      const input = document.createElement('input');
      input.type = 'radio';
      input.name = opts.groupName;
      input.value = opt.value;
      input.checked = opt.value === opts.getSelected();
      input.addEventListener('change', () => {
        if (!input.checked) return;
        opts.onPick(opt.value);
      });
      optEl.append(input, el('span', 'exdock-scale-x', opt.name));
      if (opt.desc !== undefined) optEl.append(el('span', 'exdock-scale-res', opt.desc));
      row.appendChild(optEl);
      pairs.push({ input, optEl, value: opt.value });
    }
    return {
      row,
      syncChecked(): void {
        for (const pair of pairs) {
          pair.optEl.classList.toggle('is-on', pair.value === opts.getSelected());
        }
      },
    };
  }

  /* ---- 📄 打印纸张（''=工厂素材包；四种纸张=纸张载体模式，docs/11 §2.1）----
   *  【2026-11-08 v2 用户裁决】唯一交互面：白边档与板宽从纸张自动推导（见文件头
   *  「打印参数回调协议」）——工厂素材包→工厂标准窄白边；选纸→家用 4mm 白边+
   *  裁剪线、板宽=纸张横放可印区宽（resolvePrintLayout 真源，背景自动 fit 单页）。 */
  const paperSec = el('section', 'exdock-sec');
  const paperHead = el('div', 'exdock-sec-head');
  paperHead.append(el('span', 'exdock-label', '📄 Paper'));
  const paperPick = buildRadioCards({
    groupName: 'exdock-paper',
    dataAttr: 'paper',
    options: PAPER_OPTIONS.map((o) => ({ value: o.id, name: o.name, desc: o.desc })),
    getSelected: () => paper,
    onPick: (v) => {
      paper = v;
      paperPick.syncChecked();
      pushDerivedFromPaper();
      refreshPaperHint(); // 主按钮提示带纸张页（纯文案微调，不改导出协议）
    },
  });
  paperPick.row.style.gridTemplateColumns = 'repeat(2, 1fr)'; // 5 项两列（工厂项文案较长）
  paperSec.append(paperHead, paperPick.row);

  /* ---- 白边档/板宽自动推导（v2）：纸张 → (tier, boardMm)。工厂=窄白边+300 档
   *  （manifest mm 桶）；选纸=家用档+纸张横放可印区宽（fitScaleForBackground 的
   *  输入，背景恒单页 fit——板宽概念对用户隐藏后 tiling 分支自然不可达）。 ---- */
  function deriveFromPaper(paperId: string): { tier: 'home' | 'factory'; boardMm: number } {
    if (paperId === '') return { tier: 'factory', boardMm: 300 };
    const printable = printableMm(resolvePrintLayout(paperId), 'landscape');
    return { tier: 'home', boardMm: Math.round(printable.widthMm * 10) / 10 };
  }

  /* ---- 推导结果三连推（与 pushScale 同款；tier/board 不再有自己的交互面） ---- */
  function pushDerivedFromPaper(): void {
    const d = deriveFromPaper(paper);
    borderTier = d.tier;
    boardMm = d.boardMm;
    api.onChangeBorderTier(borderTier);
    api.onChangePaper(paper);
    api.onChangeBoardWidth(boardMm);
  }

  /* ---- 主按钮 + 文件清单 ---- */
  const foot = el('div', 'exdock-foot');
  const mainBtn = el('button', 'exdock-main', '📦 Download Sticker Pack');
  mainBtn.type = 'button';
  mainBtn.id = 'btn-export-pack';
  mainBtn.title = 'Generate sticker pack ZIP and download';
  const fileList = el('div', 'exdock-files');
  fileList.id = 'export-file-list';
  fileList.setAttribute('aria-live', 'polite');
  foot.append(mainBtn, fileList);

  /** 主按钮提示按当前纸张微调（【2026-11-08 print-pack 波次2】纯文案——按钮
   *  行为/导出协议不变；选中非空纸张时提示 ZIP 会含该纸张的打印排版页） */
  function refreshPaperHint(): void {
    if (paper === '') {
      mainBtn.title = 'Generate sticker pack ZIP and download';
      return;
    }
    const picked = PAPER_OPTIONS.find((o) => o.id === paper);
    mainBtn.title = `Generate sticker pack ZIP and download (includes ${picked?.name ?? paper} print sheet)`;
  }

  /** 文件清单分组小标题（【2026-11-08 print-pack 波次2】纸张模式 ZIP 按
   *  docs/11 §3.7 分文件夹——home-print/ 纸张页族 + factory/ 工厂对接件；键为
   *  ZIP 内顶层目录名，值是展示文案。纯展示分组，文件名/协议零改动） */
  const FILE_GROUP_CAPTIONS: Record<string, string> = {
    'home-print': '🏠 Home print sheets',
    factory: '🏭 Factory files',
  };
  /** 文件的顶层目录名（'home-print/page-1.png' → 'home-print'；根级文件 → null） */
  function topFolderOf(name: string): string | null {
    const slash = name.indexOf('/');
    return slash > 0 ? name.slice(0, slash) : null;
  }

  /** 生成成功后列文件清单：ZIP 首行加粗（名称 + 汇总），逐行 名称 + KB；
   *  纸张模式的子目录文件按顶层目录插分组小标题行（工厂模式扁平清单无标题，
   *  与现行为一致） */
  function renderFileList(
    files: ReadonlyArray<{ name: string; bytes: number }>,
    zipName: string,
  ): void {
    fileList.replaceChildren();
    let total = 0;
    for (const f of files) total += f.bytes;
    const zipRow = el('div', 'exdock-file exdock-file-zip');
    zipRow.title = `${zipName} (${files.length} files · ${formatSize(total)})`;
    zipRow.append(
      el('span', 'exdock-file-name', zipName),
      el('span', 'exdock-file-size', `${files.length} files · ${formatSize(total)}`),
    );
    fileList.appendChild(zipRow);
    let lastGroup: string | null = null;
    for (const f of files) {
      const group = topFolderOf(f.name);
      if (group !== lastGroup) {
        lastGroup = group;
        if (group !== null) {
          const caption = el('div', 'exdock-file-group', FILE_GROUP_CAPTIONS[group] ?? `${group}/`);
          // 借清单行的小字语气（10px 灰字），不新增 CSS 类
          caption.style.cssText = 'font-size:10px;font-weight:800;color:var(--ink-soft);letter-spacing:1px;padding-top:2px;';
          fileList.appendChild(caption);
        }
      }
      const row = el('div', 'exdock-file');
      row.title = f.name;
      row.append(
        el('span', 'exdock-file-name', f.name),
        el('span', 'exdock-file-size', formatSize(f.bytes)),
      );
      fileList.appendChild(row);
    }
  }

  async function handleGenerate(): Promise<void> {
    if (busy) return; // 防重入
    // 导出前置门：进 busy 态之前先裁决——被拦下时按钮保持原样（不清文件
    // 清单、不进「正在生成…」），面板自身零反馈（弹层由宿主负责，可再点重试）
    if (api.onExportGate !== undefined && !(await api.onExportGate())) return;
    busy = true;
    mainBtn.disabled = true;
    mainBtn.classList.add('is-loading');
    mainBtn.textContent = 'Generating…';
    fileList.replaceChildren();
    try {
      const result = await api.generateAndDownload();
      renderFileList(result.files, result.zipName);
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      api.notify(`Sticker pack generation failed: ${msg}`);
    } finally {
      busy = false;
      mainBtn.classList.remove('is-loading');
      mainBtn.textContent = '📦 Download Sticker Pack';
      refreshCount(); // 恢复与贴纸数一致的禁用态
      flushPreviewDirty(); // 生成中若记了脏（自动刷新被 busy 挡下）——补一刷
    }
  }
  mainBtn.addEventListener('click', () => {
    void handleGenerate();
  });

  /* ---- 展开 / 收起（挂载即展开＝常开侧边栏；开合同步让 #main 让位） ---- */
  function setOpen(next: boolean): void {
    if (open === next) return;
    open = next;
    panel.setAttribute('data-open', String(next));
    tab.setAttribute('aria-expanded', String(next));
    tab.classList.toggle('is-parked', next); // 展开时拉手停靠到面板左缘
    tab.textContent = next ? '❯' : '❮'; // 尖角指示开合方向：收起 ❮＝点开、展开 ❯＝点收
    // 画布让位：body 钩子让 #main 右缩进（export-dock.css），再广播 resize
    // 使壳的 letterbox 视图按新宽度重算（canvas 绝对定位随 #stage 缩放）
    document.body.classList.toggle('exdock-open', next);
    window.dispatchEvent(new Event('resize'));
    if (next) {
      refreshCount(); // 展开时实时刷新贴纸数
      if (!previewRequested) void loadPreview(); // 预览只在首次展开调一次
      else flushPreviewDirty(); // 关闭期间记的脏——下次打开即刷（立即，不走防抖）
    } else {
      cancelAutoRefresh(); // 收起即取消挂起的自动刷（脏标记保留，展开时补刷）
      tab.focus();
    }
  }
  tab.addEventListener('click', () => setOpen(!open));
  closeBtn.addEventListener('click', () => setOpen(false));
  /* 【2026-11-06 视觉走查 WARN 修复】Esc 收起提升到 window（原挂 panel——焦点
   * 不在面板内（如刚点过画布）时 Esc 无反应）；open 守卫避免误伤其它 Esc 消费方 */
  window.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape' && open) setOpen(false);
  });

  /* ---- 挂载 ---- */
  /* 版式顺序（【2026-11-08 v2 简化后】）：套图预览 → 纸张（白边/板宽已并入其
   * 自动推导）→ 倍率 → 主按钮（foot）——倍率作生成前的最后一档。 */
  body.append(previewSec, paperSec, scaleSec);
  panel.append(head, body, foot);
  root.append(tab, panel);

  syncScaleChecked();
  paperPick.syncChecked();
  refreshCount();
  pushScale(); // 挂载即回调默认倍率（main 侧 onChangeScale 取初值）
  /* 【2026-11-08 print-pack 波次2】三个新回调同协议：挂载即推默认推导值
   * （'factory' / '' / 300——main 侧在用户操作前拿到确定初值） */
  pushDerivedFromPaper();
  refreshPaperHint(); // 主按钮提示按默认纸张（''=无纸张页字样）
  /* 【2026-11-09 触屏 P0】默认开合按视口分档：桌面（≥900px）保持常开
   * （2026-11-06 用户裁决）；窄屏导出坞改满屏模态（export-dock.css），默认
   * 收起——否则挂载即糊住整个画布。窄屏初始 DOM 本就是收起态（data-open=
   * "false" / ❮ / body 无 exdock-open），setOpen(false) 早退无副作用
   * （refreshCount 已在上方独立调用过）。阈值 900px 与 export-dock.css 的
   * 模态化媒体查询同款，勿单边挪动。 */
  setOpen(window.matchMedia('(min-width: 900px)').matches);
  return handle;
}

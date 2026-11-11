/**
 * 左侧面板 UI：贴纸货架（物品库）+ 摆放操作区（置顶/置底/翻转/删除）。
 * 【精简 2026-11-06】回收站 UI 已整体移除（用户裁决：贴纸项目删除即走，撤销
 * Ctrl+Z 兜底；引擎 Scene.recycleBin 数据域保留，仅不再有面板入口）。
 * 面板只发意图回调，不接触引擎状态——所有变更经 main.ts 状态机走引擎
 * 管线/引擎 API（铁律 2：引擎是唯一状态源）。
 * 【2026-11-06 拖放+角标】货架新增两件事：① 卡片可拖进画布落件（Pointer
 * Events 自实现，不用 HTML5 DnD——触屏没有 DnD，为将来铺路）；② 每卡一张
 * "用量角标"（×N），main 经 updateCounts 直刷，真源在壳。
 * 【2026-11-06 参数化】货架吃注入清单（计划 08「编辑器/引擎参数化」§3 步骤 4）：
 * PANEL_ITEMS 44 条写死清单已删，卡片由 createPanel opts.assets / api.setAssets
 * 注入生成（label/src 全由清单给，assetOf import 随之退场）——"换一份 JSON 就
 * 换一个货架"。缩略图先显素材原图、textures.getThumbUrl 烘好即换（白边常驻、
 * CSS 零滤镜）；拖拽幽灵同源（优先烘焙版，未烘好退原图）。×N 角标由
 * updateCounts 直调驱动（ls-sticker-count 全局事件桥随计划 §5"事件总线改
 * 直接回调"退役）。
 * 【2026-11-09 P2.2 连放放置态（tap-to-place，触屏专属）】触屏卡片点击不再
 * 立即落件：改发 cb.onCardTap 意图（进/切/退放置态由 main 裁决，placeMode
 * 真源在壳），落件挪到画布 touch tap（连点连放）。面板只收 handle.setPlacing
 * 直刷 .is-placing 高亮 + 顶部提示条显隐。桌面鼠标/键盘 click 照旧立即落件
 * （零变化）；卡片拖入画布通道原样保留（suppressClick 协作不变）。
 */
import { designCanvas, type Vec2 } from './constraints';
import { cuteIcon, type CuteIconName } from './cute-icons';
import { getThumbUrl, texturesReady } from './textures';
import { playStickerPop } from './sounds';
import './sticker-ui.css';

export interface PanelCallbacks {
  /** 物品库点击：按预设新增一件（main 决定落点/合法性） */
  onAddAsset(assetId: string): void;
  /** 物品库拖入画布（2026-11-06）：p=落手点 design 坐标（纯数据，面板只做
   *  letterbox 逆变换；main 实现为 addItemAt——clamp/定面/管线提交/undo 全在那边） */
  onAddAssetAt(assetId: string, p: Vec2): void;
  /** 触屏卡片点击（【P2.2 连放】）：不落件，改发"进/切/退放置态"意图——同卡
   *  再点=退出、异卡=切换，main 裁决后经 handle.setPlacing 回刷高亮；落件由
   *  画布 touch tap 完成（桌面鼠标/键盘 click 不走此路，照旧 onAddAsset） */
  onCardTap(assetId: string): void;
  /** 层级一键置顶/置底（单选物品；zBias ±64） */
  onLayerRequest(back: boolean): void;
  /** 「⇋ 翻转」（【K 2026-11-05 镜像翻转】：单选 billboard flipX 取反，main 裁决） */
  onFlipRequest(): void;
  /** 「🗑 删除」（2026-11-05 贴纸化操作区新增：Delete 键同入口，main.onDelete） */
  onDelete(): void;
}

/** 货架条目（注入清单形状）：main 从项目文档的 ResolvedAsset 投影出这三项——
 *  面板不认识 AssetPreset 全貌，只消费 id/label/src。 */
export interface PanelAsset {
  readonly assetId: string;
  readonly label: string;
  readonly src: string;
}

/** createPanel 可选项（计划 §3 步骤 4：opts.assets 注入初始货架） */
export interface PanelOptions {
  /** 初始货架清单（顺序即货架顺序；项目热切换经 api.setAssets 换） */
  readonly assets: readonly PanelAsset[];
}

export interface PanelHandle {
  /** 状态提示（io-area 与状态栏 st-notify 均已删——只落 console；接口保留兼容调用方） */
  notify(msg: string): void;
  /** 层级一键置顶/置底入口（转发 cb.onLayerRequest） */
  onLayerRequest(back: boolean): void;
  /** 「⇋ 翻转」入口（转发 cb.onFlipRequest；快捷键 F 由 main 直连同一回调） */
  onFlipRequest(): void;
  /** 项目热切换：清空 #asset-grid 按新清单重建卡片（接线/角标/烘焙全重来） */
  setAssets(assets: readonly PanelAsset[]): void;
  /** 用量角标直刷（取代 ls-sticker-count 全局事件桥）：counts 为全量分件计数，
   *  面板只点亮自己卡上的 id。 */
  updateCounts(counts: Record<string, number>): void;
  /** 连放放置态高亮直刷（【P2.2】）：assetId 卡挂 .is-placing（描边高亮+脉冲）
   *  并点亮顶部提示条；null=退出（清高亮、藏提示）。placeMode 真源在 main，
   *  面板无状态只渲染——退出通道（pinch/cancel/panDrag/applyProject）都在
   *  main 侧，由它统一通知。 */
  setPlacing(assetId: string | null): void;
}

/** 创建面板并绑定 DOM（index.html 中的静态骨架在此填充动态内容） */
export function createPanel(cb: PanelCallbacks, opts: PanelOptions): PanelHandle {
  let notifyTimer = 0;
  const assetGrid = document.getElementById('asset-grid') as HTMLDivElement;
  const btnLayerTop = document.getElementById('btn-layer-top') as HTMLButtonElement;
  const btnLayerBottom = document.getElementById('btn-layer-bottom') as HTMLButtonElement;
  // 「⇋ 翻转」按钮（【K 2026-11-05 镜像翻转】：摆放组第三钮；快捷键 F 走 main）
  const btnFlip = document.getElementById('btn-flip') as HTMLButtonElement;
  // 「🗑 删除」按钮（2026-11-05 贴纸化操作区第四钮；快捷键 Delete 走 main 同入口）
  const btnDelete = document.getElementById('btn-delete') as HTMLButtonElement;
  /* 摆放区图标（【2026-11-08 可爱图标库】：emoji（📌📉⇋🗑🗂）平台渲染不可控
   * 且与画布按钮的胖填充风脱节——统一换成 cute-icons 的手绘胖图形，图标定义
   * 收在 cute-icons.ts 单一来源（画布四钮共用同一套）。静态骨架里的 emoji
   * 文本在此原位替换（insertAdjacentHTML 前插图标、emoji 留在原位会重复，
   * 故首个文本节点同步清洗）。#btn-library 归 libraryDrawer 域，仅动图标。 */
  const ACTION_ICONS = ([
    btnLayerTop ? [btnLayerTop, 'pin-top'] : null,
    btnLayerBottom ? [btnLayerBottom, 'pin-bottom'] : null,
    btnFlip ? [btnFlip, 'flip'] : null,
    btnDelete ? [btnDelete, 'trash'] : null,
    document.getElementById('btn-library') ? [document.getElementById('btn-library') as HTMLButtonElement, 'library'] : null,
  ] as ReadonlyArray<readonly [HTMLButtonElement, CuteIconName] | null>).filter(
    (e): e is readonly [HTMLButtonElement, CuteIconName] => e !== null,
  );
  for (const [btn, name] of ACTION_ICONS) {
    if (btn === null) continue; // 骨架缺钮（并行改动）防御
    btn.classList.add('has-icon');
    btn.insertAdjacentHTML('afterbegin', cuteIcon(name, 'pa-ic'));
    // 清掉骨架里的 emoji 文本（图标已替代表意）：只留中文标签
    const label = (btn.textContent ?? '').replace(/[\u2300-\u27BF\u{1F000}-\u{1FAFF}\u2190-\u21FF\u2900-\u297F]/gu, '').trim();
    const textNode = Array.from(btn.childNodes).find((n) => n.nodeType === Node.TEXT_NODE && n.textContent?.trim());
    if (textNode) textNode.textContent = label ? ` ${label}` : '';
  }

  // 用量角标（2026-11-06）：assetId → 卡上 <b.asset-count>，updateCounts 直调驱动
  const countBadges = new Map<string, HTMLElement>();
  // 连放放置态（【P2.2】）：assetId → 卡片元素，setPlacing 直刷 .is-placing 用；
  // 顶部提示条由面板自建（st-notify 已删、notify 只落 console——连放需要可见
  // 反馈；本元素面板自管，不碰 React 骨架，main 经 setPlacing 驱动显隐）
  const cards = new Map<string, HTMLButtonElement>();
  const placeHint = document.createElement('div');
  placeHint.className = 'place-hint';
  placeHint.textContent = '连放模式：点画布连续放置，再点卡片取消';
  document.getElementById('panel')?.prepend(placeHint);
  let placingId: string | null = null;
  /** 放置态直刷：清旧卡高亮 → 挂新卡高亮 → 提示条显隐（幂等可重入） */
  const applyPlacing = (assetId: string | null): void => {
    if (placingId !== null) cards.get(placingId)?.classList.remove('is-placing');
    placingId = assetId;
    if (assetId !== null) cards.get(assetId)?.classList.add('is-placing');
    placeHint.classList.toggle('on', assetId !== null);
  };
  // 已烘焙缩略图登记：assetId → dataURL（getThumbUrl 成功后写入）——拖拽幽灵
  // 与卡片同源取图：优先烘焙版（白边常驻），未烘好退回素材原图
  const thumbUrls = new Map<string, string>();

  /**
   * 重建货架：清空 #asset-grid 按注入清单重生成卡片。启动与项目热切换共用
   * 同一条路径（热切换 = setAssets 再跑一遍），不设第二种卡片生成分支。
   */
  const renderAssets = (assets: readonly PanelAsset[]): void => {
    // 热切换：上一份项目的卡片与全部引用（角标/幽灵取图）整体作废——旧项目的
    // 缩略图不能顶替新项目同 id 的图（不同数据可能同 id）
    assetGrid.replaceChildren();
    countBadges.clear();
    thumbUrls.clear();
    cards.clear();
    placingId = null; // 卡组重建=放置态高亮自然清零（main 在 applyProject 侧同帧退出 placeMode）
    for (const asset of assets) {
      const card = document.createElement('button');
      card.type = 'button';
      card.className = 'asset-card';
      const img = document.createElement('img');
      // 渐进显示：先显素材原图（烘焙是异步重活，货架第一时间可用），烘好即换。
      // 【2026-11-11 加载优化】lazy+async 解码：视口外的卡不抢首屏 decode 预算
      //（营销页 15 处同款先例；与 2.4 报告一致——省的是解码/绘制，网络字节
      // 由 initSprites 全量批决定，懒加载主菜在按需加载批）。
      img.loading = 'lazy';
      img.decoding = 'async';
      img.src = asset.src;
      img.alt = asset.label;
      const label = document.createElement('span');
      label.textContent = asset.label;
      // 用量角标：初始 0 张隐藏（CSS 默认 display:none），等 updateCounts 点亮
      const count = document.createElement('b');
      count.className = 'asset-count';
      card.append(img, label, count);
      countBadges.set(asset.assetId, count);
      cards.set(asset.assetId, card);
      wireAssetCard(card, asset, cb, () => thumbUrls.get(asset.assetId));
      assetGrid.appendChild(card);
      // 缩略图换装：先等 texturesReady（全部 sprite 落定）再烘——getThumbUrl 对
      // 未加载 id 是 reject 语义，不先等会把"还在加载"误判成"没有素材"。
      // 单件加载失败的 id 烘焙仍会 reject：catch 后保留原图展示（防御性降级，
      // 失败静默不刷 unhandledrejection）。热切换竞态天然无害：旧 promise 迟到
      // 时旧卡片已被 replaceChildren 摘除，img 脱离文档树，换 src 无副作用。
      void texturesReady()
        .then(() => getThumbUrl(asset.assetId))
        .then((url) => {
          thumbUrls.set(asset.assetId, url);
          img.src = url;
        })
        .catch(() => undefined);
    }
  };
  renderAssets(opts.assets);

  // io-row 五钮已从骨架移除（用户反馈 2026-11-10）——判空守卫，缺钮跳过监听
  //（功能承接：选中态浮动工具条 + 快捷键 F/Delete；场景库走 doc-label 药丸）
  btnLayerTop?.addEventListener('click', () => cb.onLayerRequest(false));
  btnLayerBottom?.addEventListener('click', () => cb.onLayerRequest(true));
  btnFlip?.addEventListener('click', () => cb.onFlipRequest());
  btnDelete?.addEventListener('click', () => cb.onDelete());

  return {
    notify(msg) {
      // 【精简 2026-11-05】io-area 已随"场景 JSON"面板删除；【2026-11-06 用户裁决】
      // 状态栏 st-notify 也已删——getElementById 判空兜底，通知只落 console
      const el = document.getElementById('st-notify');
      if (el !== null) {
        el.textContent = msg;
        window.clearTimeout(notifyTimer);
        notifyTimer = window.setTimeout(() => { el.textContent = ''; }, 4000);
      }
      console.info(`[editor] ${msg}`);
    },
    onLayerRequest(back) {
      cb.onLayerRequest(back);
    },
    onFlipRequest() {
      cb.onFlipRequest();
    },
    setAssets(assets) {
      renderAssets(assets);
    },
    updateCounts(counts) {
      // 角标更新（原 ls-sticker-count 监听体原样平移）：全量计数里只取自己卡上
      // 那几项；0 张不显示
      for (const [assetId, badge] of countBadges) {
        const n = counts[assetId] ?? 0;
        badge.textContent = `×${n}`;
        badge.classList.toggle('on', n > 0); // 0 张不显示
      }
    },
    setPlacing(assetId) {
      applyPlacing(assetId);
    },
  };
}

/* ==================== 物品库卡片：点击 + 拖放进画布（2026-11-06） ==================== */

/** 拖拽判定阈值（px）：位移小于它算"按击"，保持原 click 语义——防手抖误入拖拽态 */
const DRAG_THRESHOLD_PX = 6;

/**
 * 指针 client 坐标 → 设计坐标（当前文档画布 letterbox 逆变换；与 main/
 * eventToDesign 同一换算）。画布元素恒按 fit 比例设置 CSS 尺寸（main.resize），
 * rect 原点即设计原点；此处仍写全 min 取 scale + 居中偏移（与
 * renderer.computeView 精确互逆）：壳的 view 变换不外泄给面板，面板只拿
 * DOM rect 这一份纯几何数据。
 * 【2026-11-10 画布参数化】设计画布 = designCanvas() 当前文档画布
 * （normalizeProject 注入，随项目热切换跟手）——不再引用写死画布。
 */
function clientToDesign(x: number, y: number, r: DOMRect): Vec2 {
  const cv = designCanvas();
  const scale = Math.min(r.width / cv.width, r.height / cv.height);
  const ox = (r.width - cv.width * scale) / 2;
  const oy = (r.height - cv.height * scale) / 2;
  return { x: (x - r.left - ox) / scale, y: (y - r.top - oy) / scale };
}

/**
 * 单卡接线：原 click（最近指针处新增）+ Pointer Events 拖放（落手点新增）。
 * 面板拖放是独立会话，不进画布手势状态机（store.state/gesture）——只在落手
 * 成功时调 cb.onAddAssetAt，main 里 addItemAt 自己走管线提交 + undo。
 *
 * 时序要点：button 的 click 在 pointerup 之后派发，所以"进过拖拽态"的会话
 * 要在 up 后吞掉第一次 click（suppressClick）；每个 gesture 从 pointerdown
 * 重新判定，pointercancel 打断后不会误吞下一次真点击。
 */
function wireAssetCard(
  card: HTMLButtonElement,
  asset: PanelAsset,
  cb: PanelCallbacks,
  getThumbSrc: () => string | undefined,
): void {
  /* 【2026-11-06 拖拽失效修复】卡片缩略图 <img> 默认 draggable=true——真实拖拽
   * 移动几 px 后浏览器接管为原生图片拖拽（dragstart），指针会话被打断收
   * pointercancel（finish 按取消处理不落件），click 也被原生拖拽吞掉——
   * 表现为"拖拽静默失效、只能点击"。禁掉原生拖拽，Pointer Events 会话才完整
   * （E2E 用 JS 合成事件不会触发原生拖拽，故此前未暴露；实机 cua.drag 复现）。 */
  for (const img of card.querySelectorAll('img')) img.draggable = false;
  card.addEventListener('dragstart', (e) => e.preventDefault());
  let activePointerId: number | null = null; // 本会话指针（多点触控首指优先）
  let startX = 0;
  let startY = 0;
  /** 本会话指针类型（【P2.2】click 事件无 pointerType 字段，从同会话
   *  pointerdown 带过来；初值 mouse=键盘触发 click（无指针会话）走桌面语义 */
  let lastPointerType = 'mouse';
  let dragging = false; // 是否已过阈值进入拖拽态
  let suppressClick = false; // 刚拖拽过→吞掉 up 后派发的 click
  let ghost: HTMLDivElement | null = null; // 幽灵预览（结束幂等移除，防泄漏）

  /** 会话收尾：清光标/卡片态/幽灵。幂等可重入（up/cancel 都走这里） */
  const endSession = (): void => {
    dragging = false;
    activePointerId = null;
    if (ghost !== null) {
      ghost.remove();
      ghost = null;
    }
    document.body.classList.remove('asset-dragging');
    card.classList.remove('dragging-out');
  };

  card.addEventListener('pointerdown', (e) => {
    if (!e.isPrimary || e.button !== 0) return; // 仅主指针主键（触屏/笔 button=0）
    activePointerId = e.pointerId;
    lastPointerType = e.pointerType; // 【P2.2】记录指针类型，click 时分流触屏
    startX = e.clientX;
    startY = e.clientY;
    suppressClick = false; // 每个 gesture 重判（上次 pointercancel 不残留吞点击）
    // capture 挂在卡片上收齐后续 move/up——拖到画布/面板外也不丢事件，
    // 面板拖放完全不依赖 canvas 的监听（浏览器在 up/cancel 后隐式释放）
    try {
      card.setPointerCapture(e.pointerId);
    } catch { /* 指针已失效（如触屏被系统打断）：退化为"指针留在卡上才跟踪" */ }
  });

  card.addEventListener('pointermove', (e) => {
    if (e.pointerId !== activePointerId) return;
    if (!dragging) {
      // 阈值防误触：位移超阈值才进拖拽态，否则留给 click 语义
      if (Math.hypot(e.clientX - startX, e.clientY - startY) < DRAG_THRESHOLD_PX) return;
      dragging = true;
      suppressClick = true; // 进过拖拽态：up 后的 click 一律吞掉
      card.classList.add('dragging-out'); // 卡片半透明="拖出中"
      document.body.classList.add('asset-dragging'); // 全局 grabbing 光标
      // 幽灵预览：fixed 定位 + pointer-events:none，跟随指针且不拦任何事件。
      // 与卡片同源取图：优先已烘焙 thumb（白边常驻），未烘好退回素材原图——
      // 拖的永远是"货架上看得到的那一张"
      ghost = document.createElement('div');
      ghost.className = 'asset-drag-ghost';
      const gimg = document.createElement('img');
      gimg.src = getThumbSrc() ?? asset.src;
      gimg.alt = '';
      ghost.append(gimg);
      document.body.appendChild(ghost);
    }
    if (ghost !== null) {
      // 左上角基准 + CSS transform 居中微抬：贴纸"捏在指尖"的观感
      ghost.style.left = `${e.clientX}px`;
      ghost.style.top = `${e.clientY}px`;
    }
  });

  const finish = (e: PointerEvent): void => {
    if (e.pointerId !== activePointerId) return;
    const wasDragging = dragging;
    endSession();
    if (!wasDragging) return; // 纯按击：交给 click 处理
    try {
      card.releasePointerCapture(e.pointerId);
    } catch { /* up 时捕获可已被浏览器隐式释放 */ }
    if (e.type === 'pointercancel') return; // 系统打断一律按取消：不落件
    const canvas = document.getElementById('cv');
    if (canvas === null) return;
    const r = canvas.getBoundingClientRect();
    // 画布外松手=取消（不落件，贴纸"放回货架"）
    if (e.clientX < r.left || e.clientX >= r.right || e.clientY < r.top || e.clientY >= r.bottom) return;
    // 贴纸"啵～"：与点击同款先响后贴（playStickerPop 内部全 try/catch）
    playStickerPop();
    cb.onAddAssetAt(asset.assetId, clientToDesign(e.clientX, e.clientY, r));
  };
  card.addEventListener('pointerup', finish);
  card.addEventListener('pointercancel', finish);

  card.addEventListener('click', () => {
    if (suppressClick) {
      suppressClick = false; // 刚拖拽过：吞掉本次 click（只吞一次）
      return;
    }
    // 【P2.2 连放】触屏卡片点击不落件：改走放置态意图（进/切/退由 main 裁决，
    // 落件挪到画布 touch tap 连放）。与拖拽通道协作不变：拖拽过的会话已被上面
    // suppressClick 吞掉，只有纯按击（位移 < DRAG_THRESHOLD_PX）才到这里。
    if (lastPointerType === 'touch') {
      cb.onCardTap(asset.assetId);
      return;
    }
    // 桌面鼠标/键盘 click 照旧：点卡即落一件于最近指针位（零变化）
    // 贴纸"啵～"：先响后贴（playStickerPop 内部全 try/catch，失败不影响交互）
    playStickerPop();
    cb.onAddAsset(asset.assetId);
  });
}

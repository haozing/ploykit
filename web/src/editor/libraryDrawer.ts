/**
 * 「我的场景」抽屉 UI——多文档库的用户入口（2026-11-08 多文档库设计 §四）。
 *
 * 职责边界（仿 panel.ts）：本模块只做 DOM 渲染与意图回调，不接触引擎状态、
 * 不直接调 persistence——打开/改名/删除全部经 LibraryDrawerCallbacks 由
 * main.ts 裁决（铁律 2：引擎是唯一状态源；存储语义归 main）。回调 reject
 * 时本层捕获并给行内/浮层提示，绝不静默。
 *
 * 【实现 2026-11-08】形态：右侧滑入面板（transform 过渡 240ms ease，规格）+
 * 半透明遮罩（点击关）+ Esc 关（打开期间才挂 window keydown，关闭即解绑——
 * 不常驻监听，不给导出坞/画布快捷键等其它 Esc 消费方添堵）。渲染全部
 * createElement 直建、textContent 塞文本，不用 innerHTML 拼任何记录数据
 * （title/origin.label 是用户输入，天然防注入），仿 panel.ts 卡片生成手法。
 *
 * 回调失败协议：listDocs/openDoc/renameDoc/deleteDoc 任一 reject → 抽屉底部
 * 消息行显示「<动作>失败：<原因>」+ 3s 自动淡出 + console 落痕。"绝不静默"
 * 是双向的：既不只吞进 console，也不无痕吞掉——界面必须有反馈。
 *
 * 列表数据流：抽屉持一份 listDocs 快照（docs），每次 open 重渲；refresh()
 * 开着→立即重拉重渲、关着→只置脏（不给看不见的抽屉打存储）。拉取用令牌
 * 防竞态（exportPanel slotToken 同款）：连发重拉只认最新一次，迟到的旧响应
 * 整包作废。拉取失败不渲染成"空列表"（那是"还没存过场景"，语义必须分开）。
 *
 * 挂点（index.html 由 UI agent 增加）：#btn-library（io-row 入口钮）、
 * #library-drawer-root（挂载根）、#doc-label（状态栏当前文档名——点击同
 * open()，用户必须随时知道"我在编辑哪一个"）。任一元素缺失时防御性降级：
 * 入口钮/标签缺失 → 跳过绑定（E2E 可直调 handle.open()）；根缺失 → 自建
 * fixed 定位根追加到 body（panel/export 同款容错）。
 *
 * E2E 钩子（与 library-drawer.css 头注释一致）：
 *   - 入口钮      id="btn-library"；状态栏文档名 id="doc-label"
 *   - 根/面板      id="library-drawer-root" / id="library-drawer-panel"
 *                 （面板 data-open="true|false"）
 *   - 消息行      id="library-drawer-msg"
 *   - 列表卡片    .ls-lib-card[data-doc-id="<id>"]（当前文档附加 .is-current）
 *   - 卡片操作    .ls-lib-btn-open / .ls-lib-btn-rename / .ls-lib-btn-del
 *                 波 2 追加：.ls-lib-btn-copy / .ls-lib-btn-export
 *                 云保存（2026-11-08）：头部 .ls-lib-cloud（仅注入 cloudSaveDoc 时渲染）
 *   - 重命名输入  .ls-lib-rename（行内编辑态）
 *   - 波 2：头部导入 .ls-lib-import（内含隐藏 <input type=file> 同类
 *                 .ls-lib-import-input）；脚注重置 .ls-lib-reset（仅当前档
 *                 template 来源且 origin.url 存在时渲染）
 *
 * 【实现 2026-11-08 波 2】四个新回调（copyDoc/exportDoc/importDoc/
 * resetToTemplate）的 UI 全量接入，协议与波 1 完全同构：
 *  ①头部「⬆ 导入」：btn 代触发隐藏 file input（accept .json），change 取到
 *    File 后**先清 input.value 再发意图**（成败皆然——同一文件可重选，浏览器
 *    只在 value 变化时才发 change）；importDoc 在途锁 = 按钮 disabled（视觉）
 *    + importing 布尔（行为双保险，防程序化点击），在途不重开文件选择器；
 *    resolve 后 reload 刷新列表、**不关抽屉**（新档立即可见；main 侧按契约
 *    还会直接打开该档并 refresh——双保险，reload 令牌天然幂等）。
 *  ②卡片操作行扩为「打开（主钮）+ 复制⧉/导出⬇/重命名✎/删除🗑 四枚 30px
 *    方形图标钮」（380px 行宽的视觉层级规格）：重命名/删除由文字钮改图标钮
 *    但**类名不变**（E2E 钩子不破），图标钮一律 title+aria-label 双标注；
 *    复制/导出与既有三钮同走 runCardOp 在途锁（锁全卡按钮防连点）。
 *  ③脚注「↺ 重置为模板」：每次 renderList 按最近列表快照判定——当前档记录
 *    存在且 origin.kind==='template' 且 origin.url 非空才渲染（未入库草稿/
 *    blank/import 来源一律无此钮）；点击走 window.confirm（覆盖不可撤销，
 *    用户反悔不算错误）→ resetToTemplate → reload（main 也会刷，双保险），
 *    在途锁照用 runCardOp（锁 foot 内全部钮）。
 *  ④错误协议：四个新回调 reject 一律 reportFail——「复制/导出/导入/重置
 *    失败：<原因>」走底部消息行 3s 淡出 + console 落痕，绝不静默。
 */
import type { SceneDocRecord } from './persistence';
import './library-drawer.css';

/** 回调注入（main.ts 实现；全部异步——失败 reject，本层展示） */
export interface LibraryDrawerCallbacks {
  /** 全量列表（已按 updatedAt 降序——排序归存储层） */
  listDocs(): Promise<readonly SceneDocRecord[]>;
  /** 打开该文档（main：flush 当前 → 读记录 → normalizeProject → applyProject） */
  openDoc(id: string): Promise<void>;
  /** 重命名（main：putDoc + 若为当前文档同步状态栏标题） */
  renameDoc(id: string, title: string): Promise<void>;
  /** 删除（main：persistence.deleteDoc + 若为当前文档转未保存草稿并 notify） */
  deleteDoc(id: string): Promise<void>;
  /** 复制副本（波 2）：main flush 当前 → readDoc → createDoc（title + ' 副本'，
   *  doc/origin/thumb 原样继承）→ refresh。复制当前档前先 flush 保证副本=所见。 */
  copyDoc(id: string): Promise<void>;
  /** 导出单档为 JSON 信封（波 2）：main readDoc（当前档先 flush）→ 信封
   *  { kind:'layerscape-scene-export', envelopeVersion:1, title, exportedAt, doc }
   *  → 触发浏览器下载 <title>.scene.json。 */
  exportDoc(id: string): Promise<void>;
  /** 导入 JSON（波 2）：main 解析（兼容信封与裸 ProjectDoc 两种形状）→
   *  normalizeProject + loadScene 试载 → 新建记录（origin.kind='import'，
   *  title 取信封 title 或文件名去 .json）→ 直接打开该记录。失败 reject 带中文原因。 */
  importDoc(file: File): Promise<void>;
  /** 重置为模板（波 2）：仅当前档 origin.kind==='template' 且 origin.url 存在时
   *  有意义——main fetch origin.url → loadProjectDoc → **就地覆盖当前记录**
   *  （id 保留、title/origin/doc 全部换成模板新值）→ applyProject。抽屉侧负责
   *  confirm 警示（覆盖不可撤销）。 */
  resetToTemplate(): Promise<void>;
  /** 云端保存当前文档（2026-11-08 云保存接线）：可选——宿主注入云保存能力时
   *  才渲染「☁ 云端保存」按钮。main 侧：flushNow + 草稿门建档拿 docId → 快照
   *  交宿主 onCloudSave（网络/鉴权全归壳层）。Promise 协议：resolve = 成功
   *  （消息行「已保存到云端」），reject = 失败（含「请先登录」类软失败——
   *  中文原因交 reportFail 行内展示）。 */
  cloudSaveDoc?(): Promise<void>;
  /** 当前编辑中的文档 id（null = 未入库草稿）——卡片高亮「当前」用 */
  getCurrentDocId(): string | null;
}

export interface LibraryDrawerHandle {
  open(): void;
  close(): void;
  /** 重拉列表重渲染（main 在增删改后可调；抽屉没开时只标记脏，打开时再拉） */
  refresh(): void;
  /** 当前文档名直刷（null = 未入库草稿 → 显示「未命名场景」） */
  setDocTitle(title: string | null): void;
}

/* ==================== 常量 ==================== */

/** 相对时间阶梯基数（ms）：分钟 / 小时 / 天 */
const MINUTE_MS = 60_000;
const HOUR_MS = 3_600_000;
const DAY_MS = 86_400_000;

/** 消息行淡出参数（规格：显示 3s 后自动淡出；0.4s 与 CSS 过渡时长一致） */
const MSG_HOLD_MS = 3000;
const MSG_FADE_MS = 400;

/** 空列表文案（规格原文）：引导"先贴第一件贴纸"，不教育存储概念 */
const EMPTY_TEXT = 'No saved scenes yet — place your first sticker on the canvas and it will appear here automatically';

/* ==================== 小工具 ==================== */

/** DOM 快手（exportPanel 同款；那份未导出，就地复制一份——不为 9 行工具
 *  建跨组件公共依赖，两个面板各自独立演化） */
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

/** title 前 2 字（占位色块用）：Array.from 按码点切——中文/emoji 不会被
 *  surrogate pair 劈成乱码；全空标题回退一张"目录"脸，占位块不显空白 */
function titleInitials(title: string): string {
  return Array.from(title.trim()).slice(0, 2).join('') || '🗂';
}

/** 当日零点时间戳（本地时区）——「昨天」按日历日算，不按 24h 差算 */
function startOfDayMs(d: Date): number {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
}

/**
 * 相对时间（纯函数：now 由调用方注入，不偷读 Date.now——可测、可复现）。
 * 阶梯（规格顺序）：<60s「刚刚」/ <60m「N 分钟前」/ <24h「N 小时前」/
 * 昨天（前一日历日）/ 同年「M月D日」/ 跨年「YYYY年M月D日」。
 * 日界用本地时区零点差（DST 日 23/25h 的毛刺用 Math.round 吸收）；
 * "N 小时前"优先于"昨天"（<24h 的昨日项仍显小时数，与规格阶梯顺序一致）。
 */
function formatRelativeTime(ts: number, now: number): string {
  const diff = now - ts;
  if (!(diff >= 0)) return 'Just now'; // 时钟偏移出现"未来时间戳"：按刚刚，绝不显示负数
  if (diff < MINUTE_MS) return 'Just now';
  if (diff < HOUR_MS) return `${Math.floor(diff / MINUTE_MS)} min ago`;
  if (diff < DAY_MS) return `${Math.floor(diff / HOUR_MS)} h ago`;
  const d = new Date(ts);
  const n = new Date(now);
  const dayDiff = Math.round((startOfDayMs(n) - startOfDayMs(d)) / DAY_MS);
  if (dayDiff === 1) return 'Yesterday';
  if (d.getFullYear() === n.getFullYear()) return `${d.getMonth() + 1}/${d.getDate()}`;
  return `${d.getFullYear()}/${d.getMonth() + 1}/${d.getDate()}`;
}

/* ==================== 组件 ==================== */

/**
 * 创建抽屉并绑定 DOM：入口钮 #btn-library（缺失则跳过绑定——E2E 可直调
 * handle.open()）+ 状态栏 #doc-label 点击开抽屉。样式语言复用
 * sticker-ui.css / export-dock.css（奶油卡片 + 暖棕墨色）。
 */
export function createLibraryDrawer(cb: LibraryDrawerCallbacks): LibraryDrawerHandle {
  /* ---- 挂点（全部防御性：E2E/精简 DOM 下缺失不致命） ---- */
  const btnEntry = document.getElementById('btn-library');
  const docLabel = document.getElementById('doc-label');
  // 挂载根：index.html 提供专用空容器；缺失自建 fixed 根追加 body（panel/export
  // 同款容错——组件在缺骨架的宿主（测试页/其它壳）里也能起来）。id 必须带上，
  // library-drawer.css 的选择器全靠 #library-drawer-root 前缀提特异性。
  let rootCandidate = document.getElementById('library-drawer-root');
  if (rootCandidate === null) {
    rootCandidate = document.createElement('div');
    rootCandidate.id = 'library-drawer-root';
    document.body.appendChild(rootCandidate);
  }
  // 收敛成 const：下面 setOpen 等闭包里用——TS 对闭包捕获的 let 不保窄化
  const root: HTMLElement = rootCandidate;

  /* ---- 组件状态（全部局部闭包，不碰引擎/存储） ---- */
  let open = false; // 抽屉展开中
  let dirty = true; // 列表脏标记：关着时 refresh 只置脏，下次 open() 重拉
  let loading = false; // listDocs 在途（列表区显"加载中…"）
  let loadError = false; // 最近一次拉取是否失败（区分"真空列表"与"拉取失败"两种空态）
  let docs: readonly SceneDocRecord[] = []; // 最近一次列表快照（开着不重拉也够渲染）
  let fetchToken = 0; // 拉取令牌：并发重拉只认最新一次（refresh/open 连发不串台）
  let msgTimer = 0; // 消息行淡出定时器（双层：3s 后淡出、再 0.4s 收 hidden）
  let importing = false; // 导入在途锁：importDoc resolve 前不重开文件选择器
  let cloudSaving = false; // 云保存在途锁（2026-11-08）：cloudSaveDoc resolve 前防连点
  // （重置/复制/导出在途锁不设布尔：一律复用 runCardOp 的 disabled 锁，见下）

  /* ---- 骨架：遮罩 + 面板（头部/列表区/消息行） ---- */
  const mask = el('div', 'ls-lib-mask');
  mask.setAttribute('aria-hidden', 'true'); // 纯视觉遮罩，读屏不消费

  const panel = el('aside', 'ls-lib-panel');
  panel.id = 'library-drawer-panel'; // E2E 钩子
  panel.setAttribute('role', 'dialog');
  panel.setAttribute('aria-label', 'My Scenes');
  panel.setAttribute('data-open', 'false');

  const head = el('header', 'ls-lib-head');
  const headTitle = el('h2', 'ls-lib-head-title', '🗂 My Scenes');
  // 波 2「⬆ 导入」：btn 只当代触发器，真文件选择器是同行的隐藏 input——
  // 分离是因为 button 里塞 input 会有点击冒泡死循环（点 input 又触发 btn）
  // ☁ 云端保存（2026-11-08 云保存接线）：仅宿主注入 cloudSaveDoc 能力时渲染
  // （未注入 = 无此按钮，走查/E2E 旧快照零变化）；视觉复用导入钮的类。
  const btnCloud = el('button', 'ls-lib-import ls-lib-cloud', '☁ Save to Cloud');
  btnCloud.type = 'button';
  btnCloud.title = 'Save the current scene to the cloud (requires sign-in)';
  btnCloud.setAttribute('aria-label', 'Save the current scene to the cloud');
  btnCloud.addEventListener('click', () => void runCloudSave());
  const btnImport = el('button', 'ls-lib-import', '⬆ Import');
  btnImport.type = 'button';
  btnImport.title = 'Import scene JSON';
  btnImport.setAttribute('aria-label', 'Import scene JSON');
  const importInput = document.createElement('input');
  importInput.type = 'file';
  importInput.accept = '.json,application/json'; // 规格双 accept：扩展名 + MIME
  importInput.className = 'ls-lib-import-input';
  importInput.hidden = true; // 纯程序触发（btnImport.click() 代点），无需可见
  const closeBtn = el('button', 'ls-lib-close', '×');
  closeBtn.type = 'button';
  closeBtn.title = 'Close';
  closeBtn.setAttribute('aria-label', 'Close My Scenes');
  head.append(headTitle, ...(cb.cloudSaveDoc !== undefined ? [btnCloud] : []), btnImport, importInput, closeBtn);

  const listBody = el('div', 'ls-lib-body');

  // 波 2 脚注（「↺ 重置为模板」的宿主行）：常驻 DOM、hidden 切换——display:none
  // 不参与父级 flex gap，空脚注不留 10px 空档；渲染判定见 renderResetFoot
  const foot = el('div', 'ls-lib-foot');
  foot.hidden = true;

  const msg = el('div', 'ls-lib-msg');
  msg.id = 'library-drawer-msg'; // E2E 钩子
  msg.setAttribute('role', 'status'); // aria-live 语义：读屏也能听到失败提示
  msg.hidden = true;

  panel.append(head, listBody, foot, msg);
  root.append(mask, panel);
  // data-open 挂在根上、遮罩与面板都从根派生——开关只改一个属性，两块同步
  root.setAttribute('data-open', 'false');

  /* ---- 消息行（回调失败展示，绝不静默） ---- */

  /** 显示一条消息：立即出现，3s 后开始淡出、淡完彻底隐藏。双层定时器而非
   *  只切 out 类——避免"隐藏中的元素还挂着 out 类"，下次显示瞬间就透明 */
  function showMsg(text: string): void {
    msg.textContent = text;
    msg.hidden = false;
    msg.classList.remove('ls-lib-msg-out');
    window.clearTimeout(msgTimer);
    msgTimer = window.setTimeout(() => {
      msg.classList.add('ls-lib-msg-out'); // CSS opacity .4s 过渡
      msgTimer = window.setTimeout(() => {
        msg.hidden = true;
        msg.classList.remove('ls-lib-msg-out');
      }, MSG_FADE_MS);
    }, MSG_HOLD_MS);
  }

  /** 统一失败出口：行内消息 + console 落痕（"绝不 console 之外无反馈"
   *  反过来也成立：绝不只落 console 不给界面反馈） */
  function reportFail(label: string, err: unknown): void {
    const reason = err instanceof Error ? err.message : String(err);
    showMsg(`${label}：${reason}`);
    console.error(`[libraryDrawer] ${label}：`, err);
  }

  /** ☁ 云端保存（2026-11-08 云保存接线）：在途锁（按钮 disabled 防连点）→
   *  cloudSaveDoc → resolve 消息行「已保存到云端」；reject（含「请先登录」
   *  软失败——壳层已弹登录层）交 reportFail 行内展示。 */
  async function runCloudSave(): Promise<void> {
    if (cb.cloudSaveDoc === undefined || cloudSaving) return;
    cloudSaving = true;
    btnCloud.disabled = true;
    try {
      await cb.cloudSaveDoc();
      showMsg('Saved to cloud');
    } catch (e) {
      reportFail('Cloud save failed', e);
    } finally {
      cloudSaving = false;
      btnCloud.disabled = false;
    }
  }

  /* ---- 列表渲染 ---- */

  function renderList(): void {
    // 每次渲染现取 currentId：开文档/删文档后高亮跟随 main 真源，不吃本地旧值
    const currentId = cb.getCurrentDocId();
    renderResetFoot(currentId); // 脚注重置钮与列表同拍刷新（判定吃同一份快照）
    listBody.replaceChildren();
    if (loading) {
      listBody.append(el('div', 'ls-lib-hint ls-lib-loading', '⏳ Loading…'));
      return;
    }
    if (docs.length === 0 && loadError) {
      // 拉取失败 ≠ 空库：文案明示"失败了会自动重试"，绝不把故障渲染成"没存过"
      listBody.append(el('div', 'ls-lib-hint ls-lib-load-error', '⚠️ Failed to load the list — reopening the drawer will retry automatically'));
      return;
    }
    if (docs.length === 0) {
      const empty = el('div', 'ls-lib-hint ls-lib-empty');
      empty.append(el('div', 'ls-lib-empty-icon', '🗂'), el('p', 'ls-lib-empty-text', EMPTY_TEXT));
      listBody.append(empty);
      return;
    }
    for (const rec of docs) listBody.append(buildCard(rec, currentId));
  }

  /**
   * 重拉列表重渲。令牌防竞态：refresh/open 连发时只有最新一次的结果落渲染，
   * 迟到的旧响应整包作废（exportPanel slotToken 同款手法）。失败不清空旧
   * 快照——有旧数据继续展示旧数据 + 报错，绝不白屏。
   */
  async function reload(): Promise<void> {
    const token = ++fetchToken;
    loading = true;
    renderList(); // 在途即显"加载中"（旧列表先让位，避免"点了刷新没反应"）
    try {
      const list = await cb.listDocs();
      if (token !== fetchToken) return; // 已有更新的重拉在途/完成：本次作废
      docs = list;
      dirty = false;
      loadError = false;
      // 拉成功即清错误提示：上一条失败消息不该在数据已好的时候还挂着
      window.clearTimeout(msgTimer);
      msg.hidden = true;
    } catch (err) {
      if (token !== fetchToken) return;
      loadError = true;
      reportFail('Failed to load scene list', err);
    } finally {
      if (token === fetchToken) loading = false;
    }
    if (token === fetchToken) renderList();
  }

  /* ---- 脚注「↺ 重置为模板」（波 2） ---- */

  /**
   * 重置钮渲染判定：只认最近一次列表快照——当前档（currentId）在 docs 里
   * 存在，且 origin.kind==='template' 且 origin.url 非空（重置 = fetch 该
   * URL 就地覆盖，没有 url 就无从重置）。未入库草稿 / blank / import 来源
   * 一律不渲染（规格）。钮体每次现建（renderList 本就整体重渲，监听器随
   * 旧节点一起废弃，不吃陈旧闭包）；foot 本体常驻，hidden 切换省 gap。
   */
  function renderResetFoot(currentId: string | null): void {
    const rec = currentId === null ? undefined : docs.find((d) => d.id === currentId);
    const canReset =
      rec !== undefined &&
      rec.origin.kind === 'template' &&
      rec.origin.url !== undefined &&
      rec.origin.url !== '';
    if (!canReset || rec === undefined) {
      foot.hidden = true;
      foot.replaceChildren();
      return;
    }
    foot.replaceChildren();
    const btnReset = el('button', 'ls-lib-btn ls-lib-reset', '↺ Reset to Template');
    btnReset.type = 'button';
    btnReset.title = 'Re-fetch the site template and overwrite the current scene';
    btnReset.setAttribute('aria-label', 'Reset to Template');
    btnReset.addEventListener('click', () => {
      // window.confirm：覆盖不可撤销，原生弹窗零依赖；用户反悔取消不算错误，
      // 静默返回（删除钮同款裁决——取消是决策不是失败）
      if (!window.confirm(`Reset "${rec.title}" to the latest site template? The current content will be overwritten and cannot be undone.`)) return;
      // 在途锁照用 runCardOp（声明提升，见卡片节）：锁 foot 内全部钮（就这
      // 一枚）防连点，失败走统一消息行；成功 reload 让模板新 title/doc 落列表
      //（main 侧 applyProject 后也会 refresh——双保险，reload 令牌幂等）
      void runCardOp(foot, 'Reset failed', () => cb.resetToTemplate(), () => void reload());
    });
    foot.append(btnReset);
    foot.hidden = false;
  }

  /* ---- 卡片 ---- */

  /** 单卡操作执行器：在途锁本卡全部按钮（防连点重复发意图），成功走 onOk，
   *  失败走 reportFail（行内消息 + console），任何路径都在 finally 解锁 */
  async function runCardOp(
    card: HTMLElement,
    failLabel: string,
    op: () => Promise<void>,
    onOk?: () => void,
  ): Promise<void> {
    const buttons = card.querySelectorAll<HTMLButtonElement>('button');
    for (const b of buttons) b.disabled = true;
    try {
      await op();
      onOk?.();
    } catch (err) {
      reportFail(failLabel, err);
    } finally {
      for (const b of buttons) b.disabled = false;
    }
  }

  /**
   * 行内重命名：标题 span 换成 input。Enter/blur 提交（trim 后），空串放弃
   * （规格），原样不提交（省一次回调与无谓重渲），Esc 取消还原。
   * input 的 keydown 一律 stopPropagation：①Esc 只取消重命名、不连带关抽屉
   * （window 的 Esc 监听收不到）；②打字不触发全局快捷键（如 Delete 删贴纸）。
   */
  function beginRename(
    rec: SceneDocRecord,
    card: HTMLElement,
    titleRow: HTMLElement,
    titleSpan: HTMLElement,
  ): void {
    if (titleRow.querySelector('.ls-lib-rename') !== null) return; // 已在编辑：防重入
    const input = document.createElement('input');
    input.type = 'text';
    input.className = 'ls-lib-rename';
    input.value = rec.title;
    input.setAttribute('aria-label', 'Rename scene');
    titleSpan.hidden = true;
    titleRow.insertBefore(input, titleSpan); // 原位替换：布局不跳
    input.focus();
    input.select(); // 全选初值：改名的常见动作是"整个换名"，可直接打字覆盖
    let settled = false; // 提交/取消只走一次（Enter 提交后的 blur 不再重复提交）
    const restore = (): void => {
      input.remove();
      titleSpan.hidden = false;
    };
    const commit = (): void => {
      if (settled) return;
      settled = true;
      const next = input.value.trim();
      restore();
      if (next === '') return; // 空串放弃（规格：空名不是合法标题）
      if (next === rec.title) return; // 原样：不发回调
      // 成功后 reload 而非本地改 title：存储是唯一真源，重拉防本地快照漂移
      void runCardOp(card, 'Rename failed', () => cb.renameDoc(rec.id, next), () => void reload());
    };
    input.addEventListener('keydown', (ev) => {
      ev.stopPropagation(); // 见函数头注释
      if (ev.key === 'Enter') {
        ev.preventDefault();
        commit();
      } else if (ev.key === 'Escape') {
        settled = true; // 取消：后续 blur 不再提交
        restore();
      }
    });
    input.addEventListener('blur', () => {
      if (!settled) commit(); // 点别处失焦 = 确认（Esc 已 settled → 自然跳过）
    });
  }

  function buildCard(rec: SceneDocRecord, currentId: string | null): HTMLElement {
    const isCurrent = rec.id === currentId;
    const card = el('article', isCurrent ? 'ls-lib-card is-current' : 'ls-lib-card');
    card.dataset.docId = rec.id; // E2E 钩子

    // 缩略图位：有 thumb 显图，无则占位色块显 title 前 2 字（波次 1 可缺省）
    const thumb = el('div', 'ls-lib-thumb');
    if (rec.thumb !== undefined && rec.thumb !== '') {
      const img = document.createElement('img');
      img.src = rec.thumb;
      img.alt = rec.title;
      img.loading = 'lazy'; // 波 2 补：库可能变长，视口外缩略图不急解码
      img.draggable = false; // 禁原生图片拖拽（panel.ts 同因：别让浏览器接管手势）
      thumb.append(img);
    } else {
      thumb.append(el('div', 'ls-lib-thumb-ph', titleInitials(rec.title)));
    }

    // 主信息列：标题（超长省略）+ 来源徽标 + 「当前」小牌 + 相对时间
    const main = el('div', 'ls-lib-main');
    const titleRow = el('div', 'ls-lib-title-row');
    const titleSpan = el('span', 'ls-lib-title', rec.title);
    titleRow.append(titleSpan);
    if (rec.origin.label !== undefined && rec.origin.label !== '') {
      titleRow.append(el('span', 'ls-lib-origin', rec.origin.label)); // 来源小徽标（如「demo」）
    }
    if (isCurrent) {
      titleRow.append(el('span', 'ls-lib-current-tag', 'Current')); // 当前编辑中：一眼定位
    }
    main.append(
      titleRow,
      el('div', 'ls-lib-time', formatRelativeTime(rec.updatedAt, Date.now())),
    );

    // 操作行（波 2 扩容）：打开（主钮占余宽）+ 复制⧉/导出⬇/重命名✎/删除🗑
    // 四枚 30px 方形图标钮（380px 行宽的视觉层级规格）。重命名/删除由文字钮
    // 改图标钮但类名原样保留（E2E 钩子不破）；图标钮一律 title + aria-label
    // 双标注（鼠标 hover 提示与读屏各吃一份）。只发意图回调，成败由 main 决定。
    const ops = el('div', 'ls-lib-ops');
    const btnOpen = el('button', 'ls-lib-btn ls-lib-btn-open', 'Open');
    const btnCopy = el('button', 'ls-lib-btn ls-lib-icon-btn ls-lib-btn-copy', '⧉');
    const btnExport = el('button', 'ls-lib-btn ls-lib-icon-btn ls-lib-btn-export', '⬇');
    const btnRename = el('button', 'ls-lib-btn ls-lib-icon-btn ls-lib-btn-rename', '✎');
    const btnDel = el('button', 'ls-lib-btn ls-lib-icon-btn ls-lib-btn-del', '🗑');
    for (const b of [btnOpen, btnCopy, btnExport, btnRename, btnDel]) b.type = 'button';
    btnCopy.title = 'Duplicate';
    btnExport.title = 'Export JSON';
    btnRename.title = 'Rename';
    btnDel.title = 'Delete';
    btnCopy.setAttribute('aria-label', 'Duplicate');
    btnExport.setAttribute('aria-label', 'Export JSON');
    btnRename.setAttribute('aria-label', 'Rename');
    btnDel.setAttribute('aria-label', 'Delete');
    ops.append(btnOpen, btnCopy, btnExport, btnRename, btnDel);

    btnOpen.addEventListener('click', () => {
      // 打开成功后只关自己：场景替换由 main 裁决（flush→load→apply），
      // 抽屉不越权碰引擎状态（文件头职责边界）
      void runCardOp(card, 'Open failed', () => cb.openDoc(rec.id), () => setOpen(false));
    });
    btnCopy.addEventListener('click', () => {
      // 复制 = 库里多一条记录：成功即 reload 让副本立即可见（main 侧也会
      // refresh，双保险幂等）；抽屉不关（复制本就是列表语境里的操作）
      void runCardOp(card, 'Duplicate failed', () => cb.copyDoc(rec.id), () => void reload());
    });
    btnExport.addEventListener('click', () => {
      // 导出 = 触发下载，列表零变化：不 reload（免无谓的列表闪一下）；
      // 用户可见反馈就是浏览器下载条 + main 侧如有 notify
      void runCardOp(card, 'Export failed', () => cb.exportDoc(rec.id));
    });
    btnDel.addEventListener('click', () => {
      // window.confirm：删除不可恢复，原生弹窗零依赖；用户反悔取消不算错误，静默返回
      if (!window.confirm(`Delete "${rec.title}"? This cannot be undone.`)) return;
      void runCardOp(card, 'Delete failed', () => cb.deleteDoc(rec.id), () => void reload());
    });
    btnRename.addEventListener('click', () => beginRename(rec, card, titleRow, titleSpan));

    const top = el('div', 'ls-lib-top');
    top.append(thumb, main);
    card.append(top, ops);
    return card;
  }

  /* ---- 开合 ---- */

  const onWindowKeydown = (ev: KeyboardEvent): void => {
    // 只在开着时消费 Esc（监听器本就只在开着时挂——双保险防解绑时序缝隙）
    if (ev.key === 'Escape' && open) setOpen(false);
  };

  function setOpen(next: boolean): void {
    if (open === next) return;
    open = next;
    root.setAttribute('data-open', String(next));
    panel.setAttribute('data-open', String(next));
    if (next) {
      // 打开期间才监听 Esc、关闭即解绑（规格）——不常驻 window
      window.addEventListener('keydown', onWindowKeydown);
      msg.hidden = true; // 上次的错误提示不跨开关会话残留
      if (dirty) {
        void reload();
      } else {
        // 缓存快照重渲：列表内容没变，但「当前」高亮要跟 getCurrentDocId 现值
        // （开文档成功后 main 切了当前文档，下次打开不能还高亮旧的那张）
        renderList();
      }
      // 聚焦首个可交互元素（best-effort：键盘/读屏用户进抽屉即有落点；缺失不致命）
      panel
        .querySelector<HTMLElement>('button, input, [href], [tabindex]:not([tabindex="-1"])')
        ?.focus({ preventScroll: true });
    } else {
      window.removeEventListener('keydown', onWindowKeydown);
      // 焦点还给入口钮（best-effort）：别让键盘焦点悬在刚隐藏的面板里
      btnEntry?.focus({ preventScroll: true });
    }
  }

  /* ---- 挂点接线 ---- */

  btnEntry?.addEventListener('click', () => setOpen(true));
  docLabel?.addEventListener('click', () => setOpen(true));
  closeBtn.addEventListener('click', () => setOpen(false));
  mask.addEventListener('click', () => setOpen(false)); // 点遮罩关（模态抽屉惯例）

  // 波 2 导入：btn 代点隐藏 input 弹系统选择器；在途锁双保险（disabled 挡
  // 鼠标、importing 布尔挡一切）。resolve 后不关抽屉（规格）——reload 让
  // 新档立即可见，main 侧按契约还会打开该档并 refresh，双保险幂等。
  btnImport.addEventListener('click', () => {
    if (importing) return; // 在途：不重开文件选择器
    importInput.click();
  });
  importInput.addEventListener('change', async () => {
    const file = importInput.files?.[0];
    // 取到 File 就先清 value（规格"无论成败 input.value=''"——此刻已成败
    // 无关）：不清的话下次选同一个文件浏览器不发 change，文件等于选不了
    importInput.value = '';
    if (file === undefined) return; // 用户取消（没选文件）：无事发生
    importing = true;
    btnImport.disabled = true;
    // try/catch/finally 包全程（runCardOp 同款骨架）：importDoc 即便违约同步
    // 抛错也走 reportFail 且锁必解，绝不半死。成功 reload 让新档立即可见，
    // 不关抽屉（规格；main 侧按契约还会打开该档并 refresh，双保险幂等）
    try {
      await cb.importDoc(file);
      void reload();
    } catch (err) {
      reportFail('Import failed', err);
    } finally {
      importing = false;
      btnImport.disabled = false;
    }
  });

  // 初始药丸按"未入库草稿"显示：空药丸在状态栏是视觉 bug，先给默认值，
  // main 启动恢复文档后 setDocTitle 纠正（null 态同样落回这句）
  if (docLabel !== null) {
    docLabel.textContent = 'Untitled scene';
    docLabel.classList.add('is-draft');
  }

  const handle: LibraryDrawerHandle = {
    open() {
      setOpen(true);
    },
    close() {
      setOpen(false);
    },
    refresh() {
      // 开着→立即重拉重渲；关着→只置脏，下次 open() 重拉（规格）
      if (open) void reload();
      else dirty = true;
    },
    setDocTitle(title) {
      // 元素缺失防御跳过（规格）；null = 未入库草稿 → 「未命名场景」
      if (docLabel === null) return;
      docLabel.textContent = title ?? 'Untitled scene';
      docLabel.classList.toggle('is-draft', title === null);
    },
  };
  return handle;
}

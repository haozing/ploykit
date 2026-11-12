/**
 * 编辑器启动入口（计划 08「编辑器/引擎参数化」§3 步骤 5 + 2026-11-10 启动协议
 * id 化：URL 语义上移 React 壳，boot 参数化）。
 *
 * 为什么独立 boot：main.ts 工厂化后模块加载零副作用——启动时序收口于此模块：
 * 拉取并规范化项目文档 → createEditor(resolved, session)。
 * 【2026-11-08 并入 tool-site web】独立页的模块尾自执行改为导出函数，由
 * React 壳（pages/EditorPage.tsx）在注入属主骨架后调用；isAlive 护栏挡
 * StrictMode 双挂载/路由切换下的异步竞态（两个 boot 抢同一副活节点 →
 * 事件双绑定）。
 *
 * 【2026-11-10 不再读 location.search】URL 解析全部上移 pages/EditorPage.tsx
 * ——全站编辑器入口 id 化（?template=<模板id> / ?task=<生成任务id> /
 * ?doc=<本地库id>；?project= 与 ?shell= 随之退役，旧壳的 ?shell= 兼容分支
 * 一并删除不背兼容；ADR：docs/adr-themes-db-2026-11-10.md）。boot 改吃显式
 * 入参 initialDoc：内核对「文档从哪来」（URL / 场景库 / 缺省 demo）零 URL
 * 感知，任何宿主（React 壳 / 测试 / 未来入口）同构可启。param → initialDoc
 * 映射表是 EditorPage 的职责，见其头注。
 *
 * 恢复语义（多文档库设计 §五，原样保留）：initialDoc 显式给参时**跳过**
 * lastDocId 恢复（显式意图优先——用户点名了文档就别"好心"打开旧文档）；
 * 无参启动才读 META_LAST_DOC_ID 尝试恢复最近在编文档。
 *
 * 失败路径分层（链接腐烂是常态，错误卡只留给最终失败）：
 *  - initialDoc library / lastDocId 恢复失败（记录不存在 / 记录损坏 / IDB
 *    unavailable）：console.error 后**静默回落**模板路径（缺省 demo）——不弹
 *    红色错误卡；
 *  - 模板路径（含回落后的缺省 demo）仍失败：往 #stage（缺失回落 body）写中文
 *    错误提示并停——宁可大声失败也不白屏（错误含字段路径/HTTP 状态与 url，
 *    可直接定位）。
 */
import { loadProjectDoc, normalizeProject } from './project';
// precheckSceneDoc 与 createEditor 同向 import（./main 模块层导出，无环）——
// P1-3：恢复路径深层预检升级为 applyProject 同款全链深检，与导入入库共用
import { createEditor, precheckSceneDoc, type EditorApi, type EditorOptions } from './main';
import { META_LAST_DOC_ID, openPersistence, type SceneDocRecord } from './persistence';

/** 缺省项目文档：demo 即现役数据 + 契约样例（计划 08 §3 步骤 7） */
export const DEFAULT_PROJECT_URL = '/projects/demo.json';

/**
 * 启动文档（2026-11-10 参数化：URL 语义归 React 壳，boot 只认这一联合类型）。
 * kind:'url'       —— 项目文档 URL 直开（模板会话：未入库草稿，首编辑才建档）。
 * kind:'library'   —— 场景库（IndexedDB persistence）显式按 docId 打开。
 */
export type InitialDoc =
  | { kind: 'url'; url: string }
  | { kind: 'library'; docId: string };

/**
 * 模板路径启动：loadProjectDoc → createEditor（模板会话）。模板加载 = 未入库
 * 草稿（草稿门：首次提交型操作才建档），但 origin 档案（kind:'template' + 绝对
 * URL + label）随草稿记录——将来「重置为模板」/列表徽标从这里取。
 * 返回编辑器句柄（React 壳的任务进度热切换要用）；null = 已卸载（护栏放弃，
 * 不动 DOM）或加载失败（错误卡已进 #stage）。
 */
async function bootTemplate(
  projectUrl: string,
  isAlive?: () => boolean,
  editorOpts?: EditorOptions,
): Promise<EditorApi | null> {
  try {
    const { raw, resolved } = await loadProjectDoc(projectUrl);
    // 卸载护栏：异步边界后骨架可能已被后一次挂载重建——本轮启动必须放弃，
    // 否则两个异步 boot 会绑到同一副活节点上（指针/键盘事件双响应）。
    if (isAlive && !isAlive()) return null;
    // label：URL 路径去 .json 的 basename + decodeURIComponent
    // （/projects/demo.json → 「demo」）；origin.url 归一化为绝对 URL——库记录
    // 里的来源要能跨会话/跨页面重开，相对路径做不到。
    const label = labelFromProjectUrl(projectUrl);
    return createEditor(resolved, {
      docId: null,
      rawDoc: raw, // 直通方案基底：作者 JSON 原样保留（快照时带回 crop/keyout）
      origin: { kind: 'template', url: new URL(projectUrl, location.href).href, label },
      title: label,
    }, editorOpts);
  } catch (e) {
    const msg = e instanceof Error ? e.message : String(e);
    console.error('[boot] 项目加载失败', e);
    const host = document.getElementById('stage') ?? document.body;
    const box = document.createElement('div');
    // 与 index.html 设计语言同族（白卡片 + 炭灰墨色）的轻量错误卡
    box.style.cssText =
      'max-width:560px;margin:48px auto;padding:20px 24px;background:#FFFFFF;' +
      'border:2px solid #E8E8E8;border-radius:16px;color:#333333;' +
      'font:700 14px/1.7 "Baloo 2 Variable","Nunito Variable","PingFang SC","Microsoft YaHei",sans-serif;';
    box.textContent = `Failed to load template: ${msg} (${projectUrl}). Please check that the document behind this link exists, or that the project JSON is valid.`;
    host.appendChild(box);
    return null;
  }
}

/**
 * 尝试从文档库恢复一条记录并启动编辑器；成功返回编辑器句柄，失败（记录不存在
 * / IDB 不可用 / normalizeProject 抛错 / 记录深层损坏 / 已卸载护栏放弃）
 * console.error 后返回 null——调用方静默回落模板路径。
 */
async function tryOpenStoredDoc(
  id: string,
  isAlive?: () => boolean,
  editorOpts?: EditorOptions,
): Promise<EditorApi | null> {
  let rec: SceneDocRecord | null = null;
  try {
    // 启动期一次性读写，不值复用连接——openPersistence 每调一个独立实例
    rec = await openPersistence().readDoc(id);
  } catch (e) {
    // IDB unavailable（隐私模式/被禁）等：恢复不可能，回落模板
    console.error('[boot] 场景库不可用，无法恢复文档', e);
    return null;
  }
  if (rec === null) {
    // 链接腐烂是常态（记录被删/换浏览器/清了站点数据）
    console.error(`[boot] 文档不存在（id: ${id}）`);
    return null;
  }
  // 卸载护栏（同 bootTemplate：异步边界后骨架可能已换血）
  if (isAlive && !isAlive()) return null;
  try {
    const resolved = normalizeProject(rec.doc);
    // 深层预检（precheckSceneDoc：applyProject 同款全链 loadScene→deriveFaces
    // →validateRequired，纯函数幂等）：把"坏记录"拦在 createEditor 之前——
    // createEditor 一旦跑起来就绑了事件，半初始化实例叠加回落重建会造成双
    // 编辑器（指针事件双响应）；只 loadScene 不够（放过 required 违例的
    // 僵尸档，P1-3）。预检放行的记录在工厂尾部 applyProject 再跑一次全链：
    // 幂等、ms 级，重复执行是可接受的代价（取舍见 precheckSceneDoc 头注）。
    // 恢复与模板启动同链路：normalizeProject → createEditor（尾部
    // applyProject）；session 全套透传，编辑器从此归属这条记录（保活/标题/
    // lastDocId 都跟它走）。
    return createEditor(resolved, {
      docId: rec.id,
      rawDoc: rec.doc,
      origin: rec.origin,
      title: rec.title,
      createdAt: rec.createdAt,
      thumb: rec.thumb, // 缩略图随记录透传（P2 修复）：缺了它，tainted 画布场景
      // 恢复后的首次保活 putDoc 会以「无 thumb」覆盖整条记录，抹掉已有缩略图
    }, editorOpts);
  } catch (e) {
    // 坏记录拒载好过白屏（persistence 模块头：业务层拒载在 loadScene）
    console.error('[boot] 恢复文档失败（记录损坏？）', e);
    return null;
  }
}

/** URL 路径去 .json 的 basename（decodeURIComponent 对坏百分号序列退回原样）。
 * 导出：React 壳的任务产物 session（origin.label）用同一套命名规则。 */
export function labelFromProjectUrl(projectUrl: string): string {
  let label = '';
  try {
    const base = new URL(projectUrl, location.href).pathname.split('/').pop() ?? '';
    const withoutExt = base.replace(/\.json$/i, '');
    label = decodeURIComponent(withoutExt);
  } catch {
    // URIError（畸形百分号编码）：退回未解码名——可读性小损，好过启动失败
  }
  return label !== '' ? label : projectUrl; // 极端（路径为 /）：退回 URL 本身可辨认
}

/** boot 启动选项（2026-11-08 React 壳接线；2026-11-10 initialDoc 参数化）：
 * isAlive 卸载护栏见模块头。 */
export interface BootOptions {
  /** 返回 false = 本轮挂载已被拆除/替换，放弃启动（不绑事件、不动 DOM）。 */
  isAlive?: () => boolean;
  /** 显式启动文档（param → initialDoc 映射在 EditorPage）：url=模板直开 /
   * library=库内点名；undefined=无显式意图 → lastDocId 恢复，不成落 demo。
   * 显式给参（两种 kind 都是）一律跳过 lastDocId 恢复——见模块头恢复语义。 */
  initialDoc?: InitialDoc;
  /** 导出前置门（2026-11-08 导出登录软门）：透传给 createEditor → 导出坞
   *  主按钮点击时最先调用，返回 false 中止本次导出。门只做裁决，登录 UI
   *  （SignInModal）由 React 壳负责——vanilla 编辑器层零 auth 依赖。 */
  onExportGate?: () => boolean | Promise<boolean>;
  /** 云端保存（2026-11-08 云保存接线）：透传给 createEditor → 抽屉「☁ 云端
   *  保存」按钮（注入时才渲染）。Promise 协议：reject 中文原因交抽屉行内展示。 */
  onCloudSave?: EditorOptions['onCloudSave'];
}

/**
 * 启动编辑器，返回句柄（React 壳的任务进度热切换要用）；null = 已卸载（护栏
 * 放弃）或模板路径加载失败（错误卡已进 #stage，调用方无需再报）。
 */
export async function boot(opts: BootOptions = {}): Promise<EditorApi | null> {
  const { isAlive } = opts;
  // 宿主能力回调打包：启动分支统一经 editorOpts 透传给 createEditor
  // （2026-11-08 云保存接线起从单字段参数升级为整包——字段再增不再动签名）。
  const editorOpts: EditorOptions = {
    ...(opts.onExportGate !== undefined ? { onExportGate: opts.onExportGate } : {}),
    ...(opts.onCloudSave !== undefined ? { onCloudSave: opts.onCloudSave } : {}),
  };

  /* —— 1. initialDoc 显式给参：按 kind 分派（跳过 lastDocId 恢复） —— */
  const initialDoc = opts.initialDoc;
  if (initialDoc !== undefined) {
    if (initialDoc.kind === 'url') {
      return bootTemplate(initialDoc.url, isAlive, editorOpts);
    }
    // library：显式点名库内文档。恢复失败静默回落缺省 demo（不弹错误卡）；
    // 显式点名失败**不**尝试 lastDocId——用户点名的是这一份，回落"另一份旧
    // 文档"比回落 demo 更吓人（原 ?doc= 语义原样保留）。
    const restored = await tryOpenStoredDoc(initialDoc.docId, isAlive, editorOpts);
    if (restored) return restored;
    return bootTemplate(DEFAULT_PROJECT_URL, isAlive, editorOpts);
  }

  /* —— 2. 无显式意图：尝试 lastDocId 恢复最近在编文档 —— */
  let lastId: string | null = null;
  try {
    const raw = await openPersistence().getMeta(META_LAST_DOC_ID);
    // meta 值类型归存储层 unknown：非字符串（脏数据）按"没有"处理
    lastId = typeof raw === 'string' ? raw : null;
  } catch (e) {
    // 库不可用：恢复不可能，直接走模板路径（unavailable 降级契约同款）
    console.warn('[boot] 场景库不可用，跳过上次文档恢复', e);
  }
  if (lastId !== null) {
    const restored = await tryOpenStoredDoc(lastId, isAlive, editorOpts);
    if (restored) return restored;
  }
  // lastDocId 指向的记录没了/坏了：静默落缺省 demo（同 library 腐烂语义）

  /* —— 3. 缺省 demo —— */
  return bootTemplate(DEFAULT_PROJECT_URL, isAlive, editorOpts);
}

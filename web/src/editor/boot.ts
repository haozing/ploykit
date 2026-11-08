/**
 * 编辑器启动入口（计划 08「编辑器/引擎参数化」§3 步骤 5 + 2026-11-08 多文档库
 * 启动路由）。
 *
 * 为什么独立 boot：main.ts 工厂化后模块加载零副作用——入口时序收口于此模块：
 * 读 URL 参数 → 拉取并规范化项目文档 → createEditor(resolved, session)。
 * 【2026-11-08 并入 tool-site web】独立页的模块尾自执行改为导出函数，由
 * React 壳（pages/EditorPage.tsx）在注入属主骨架后调用；isAlive 护栏挡
 * StrictMode 双挂载/路由切换下的异步竞态（两个 boot 抢同一副活节点 →
 * 事件双绑定）。
 *
 * URL 参数约定与优先级（多文档库设计定稿）：
 *  - ?doc=<id>            最高优先级：打开库内文档（persistence 记录）。恢复走
 *                         与 ?project= 完全同链路（normalizeProject → 工厂尾部
 *                         applyProject），session 全套透传（归属/标题/建档时间）。
 *  - ?project=<url>       项目文档 URL（缺省 /projects/demo.json——demo 兼作
 *                         契约样例，见计划 §3 步骤 7）；
 *  - ?shell=<name>（兼容）旧壳参数别名 → /shells/<name>.json。【2026-11-06
 *                         grep 确认】E2E 回归脚本（tmp/sticker_verify、
 *                         tmp/gesture_verify）均未使用该参数，保留只为不破坏
 *                         可能存在的历史书签/外链——成本仅一行映射，删之无益。
 *
 * 恢复语义（多文档库设计 §五）：?project= / ?shell= 显式给参时**跳过** lastDocId
 * 恢复（显式意图优先——用户点名了模板就别"好心"打开旧文档）；无参启动才读
 * META_LAST_DOC_ID 尝试恢复最近在编文档。
 *
 * 失败路径分层（链接腐烂是常态，错误卡只留给最终失败）：
 *  - ?doc= / lastDocId 恢复失败（记录不存在 / 记录损坏 / IDB unavailable）：
 *    console.error 后**静默回落**模板路径（缺省 demo）——不弹红色错误卡；
 *  - 模板路径（含回落后的缺省 demo）仍失败：往 #stage（缺失回落 body）写中文
 *    错误提示并停——宁可大声失败也不白屏（错误含字段路径/HTTP 状态与 url，
 *    可直接定位）。
 */
import { loadProjectDoc, normalizeProject, resolveProjectUrl } from './project';
// precheckSceneDoc 与 createEditor 同向 import（./main 模块层导出，无环）——
// P1-3：恢复路径深层预检升级为 applyProject 同款全链深检，与导入入库共用
import { createEditor, precheckSceneDoc, type EditorApi, type EditorOptions } from './main';
import { META_LAST_DOC_ID, openPersistence, type SceneDocRecord } from './persistence';

/** 缺省项目文档：demo 即现役数据 + 契约样例（计划 08 §3 步骤 7） */
export const DEFAULT_PROJECT_URL = '/projects/demo.json';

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
      'font:700 14px/1.7 "Baloo 2","Nunito","PingFang SC","Microsoft YaHei",sans-serif;';
    box.textContent = `项目加载失败：${msg}（${projectUrl}）。请检查 ?project= 参数或项目 JSON 是否有效。`;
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
    // 恢复走与 ?project= 完全同链路：normalizeProject → createEditor（尾部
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

/** boot 启动选项（2026-11-08 React 壳接线）：isAlive 卸载护栏见模块头。 */
export interface BootOptions {
  /** 返回 false = 本轮挂载已被拆除/替换，放弃启动（不绑事件、不动 DOM）。 */
  isAlive?: () => boolean;
  /** 跳过 ?doc=/lastDocId 恢复，强制按此模板 URL 启动（?task= 生成等待页：
   *  旧壳行为对齐——生成期间展示缺省 demo，产物终态后 applyProject 热切换，
   *  不让"上次编到一半的旧文档"在等待页里诈尸）。 */
  forceTemplateUrl?: string;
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
  // 宿主能力回调打包：boot 五个启动分支统一经 editorOpts 透传给 createEditor
  // （2026-11-08 云保存接线起从单字段参数升级为整包——字段再增不再动签名）。
  const editorOpts: EditorOptions = {
    ...(opts.onExportGate !== undefined ? { onExportGate: opts.onExportGate } : {}),
    ...(opts.onCloudSave !== undefined ? { onCloudSave: opts.onCloudSave } : {}),
  };
  if (opts.forceTemplateUrl !== undefined) {
    return bootTemplate(opts.forceTemplateUrl, isAlive, editorOpts);
  }
  const params = new URLSearchParams(location.search);
  const docParam = params.get('doc');
  const projectParam = params.get('project');
  const shellParam = params.get('shell');
  // 空串视同未填（?doc= 写了但没值 → 不做半截恢复；与完全不带 ?doc= 一样落到
  // 下面第 2 步的 lastDocId 恢复、不成再走模板——行为如此且合理，注释与之一致）
  const hasDocParam = docParam !== null && docParam !== '';
  const hasProjectParam = projectParam !== null && projectParam !== '';
  const hasShellParam = shellParam !== null && shellParam !== '';

  /* —— 1. ?doc=<id>：显式打开库内文档（最高优先级） —— */
  if (hasDocParam) {
    const restored = await tryOpenStoredDoc(docParam, isAlive, editorOpts);
    if (restored) return restored;
    // 恢复失败静默回落缺省 demo（不弹错误卡）；显式 ?doc= 失败**不**尝试
    // lastDocId——用户点名的是这一份，回落"另一份旧文档"比回落 demo 更吓人
    return bootTemplate(DEFAULT_PROJECT_URL, isAlive, editorOpts);
  }

  /* —— 2. 无显式模板参数：尝试 lastDocId 恢复（?project=/?shell= 显式给参时
   *    跳过——显式意图优先，见模块头恢复语义） —— */
  if (!hasProjectParam && !hasShellParam) {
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
    // lastDocId 指向的记录没了/坏了：静默落缺省 demo（同 ?doc= 腐烂语义）
  }

  /* —— 3. 模板路径（?project= > ?shell= > 缺省 demo） ——
   * shell 名 encodeURIComponent 防路径注入（原 loadShellParam 同款处理）；
   * 空串视同未填。模板加载仍失败才见错误卡（bootTemplate 内）。
   * project 裸文件名（不含 /）经 resolveProjectUrl 补 /projects/ 前缀——
   * `?project=mini.json` 这类最自然的外链写法此前会 fetch 到 SPA fallback。 */
  const projectUrl = hasProjectParam
    ? resolveProjectUrl(projectParam)
    : hasShellParam
      ? `/shells/${encodeURIComponent(shellParam)}.json`
      : DEFAULT_PROJECT_URL;
  return bootTemplate(projectUrl, isAlive, editorOpts);
}

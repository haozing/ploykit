/**
 * 用户自定义主题 DTO 与 API client（docs/09 生成管线 + internal/theme 契约）。
 *
 * 与 Go 侧 DTO 逐字段一致（照 templates.ts 的锚点风格，改一侧必改另一侧）：
 *   - ThemeDTO     ← internal/theme/routes.go themeDTO（camelCase 对齐
 *                    sticker/works DTO 风格；CreatedAt/UpdatedAt 为 RFC3339）
 *   - ThemeSpec    ← internal/theme/spec.go ThemeSpec（v1：scene_domain 恒
 *                    "indoor_room"；sheets 恒 5×6 = 五张固定布局图纸 × 每张
 *                    6 件，布局字段 id/label/class/orientation 由 Go 侧
 *                    sheetLayout 钉死，LLM 与用户输入都不可触碰；fallback=true
 *                    = LLM 失败走词表兜底的产物，UI 要提示按推荐模板生成）
 *   - ThemePrompts ← internal/theme/assemble.go AssemblePrompts（背景 prompt +
 *                    五张图纸 prompt；纯函数装配，详情接口返回）
 *
 * 【错误信封真相锚点】线上错误体是 ploykit webx.ErrorBody 的扁平形
 *   {"error":"<code>","message":"...","details":...}
 * —— error 是 string code（webx/respond.go WriteError；theme 路由的
 * E_INVALID_INPUT / E_THEME_LIMIT / QUOTA_EXCEEDED 与 401 E_UNAUTHENTICATED
 * 均经它写出）。早期 brief 写的 {"error":{"code":...}} 嵌套形与实现不符，
 * 以线上扁平信封为准。@ploykit/client 的 apiFetch 原生解析该形（body.error
 * 为 string → ApiError{status,code,message,details}），故本模块直接以
 * apiFetch 为传输层——自动携带 CSRF（写方法自举 /config）与 X-Workspace-Id
 * （全局 provider 注册，PloykitProvider 挂载后生效；EditorPage 的 projects
 * 调用同款通道），本模块不自造 fetch。
 *
 * 登录/workspace 态（三条事实，面板消费时照做）：
 *   1. 四个端点全部要求登录 + workspace 头（wsMW：头缺失 → 400 E_VALIDATION
 *      "X-Workspace-Id header required"；未登录 → 401 E_UNAUTHENTICATED）。
 *   2. 未登录判定以服务端错误为唯一真相（BlogPost 同款：不做 /auth/me 预
 *      探测，公开页首帧拿 useAuth 判定有匿名/已登录竞态）。
 *   3. 已登录用户在公开页冷启动时，全局 workspace provider 可能还没解析出
 *      current（PloykitProvider 异步取 workspaces）——此刻请求会撞上 2 的
 *      400 形；waitWorkspaceRace 内对这一特定形状做限时退避重试（纯等待，
 *      不 mock），超次才把错误交给面板。
 *
 * 生成管线联动（关键）：POST /api/v1/generations 支持
 *   {"templateId":"room_shell_B","styleId":"custom","styleBrief":...,"brief":...}
 * （internal/sticker/sticker.go create + stylecards.go validateStyleInputs；
 * 两段文本 ≤200 是按 rune 计数，MaxStyleBriefLen=200）。2026-11-10 Phase 2/3
 * 契约增补：body 再增可选 themeId（internal/theme/model.go「generations API
 * 增补」）——后端校验该主题存在、属当前工作区且 source='user'（否则 400
 * E_INVALID_THEME），并把它写进 generations 行；管线 BuildProjectDoc 成功后
 * 经 ThemeDocSink 把编辑器文档回写到 themes.project_doc（internal/sticker/
 * orchestrator.go，best-effort 不影响任务终态），审核面
 * /admin/themes 的 Promote 才有文档可发布。主题卡发起生成必带 theme.id，
 * 让「生成 → 回写 → 晋升」闭环成立。202 响应
 * {taskId,status,events}——进度/结果消费走站点既有通道：/editor?task=<taskId>
 * 深链（EditorPage 读参启动 demo 场景 + TaskProgressCard 2s 轮询
 * GET /api/v1/generations/{id}，终态 applyProject 热切换），本模块只负责
 * 发起与拿到 taskId，不发明新进度 UI。
 *
 * truncateBrief 的截断口径：Go 按 rune（utf8Len）计数；JS 的 String.slice 按
 * UTF-16 码元切——astral 字符（emoji 等）在 JS 记 2，只会切得更短，故按码元
 * 切到 200 恒 ≤200 rune，方向安全。词边界语义：切点在空白处收刀（英文短语
 * 不拦腰断词）；无空白（中文整句）时硬切即词边界；回退下限 60% 防英文被切
 * 得过短。
 *
 * 2026-11-08 语言裁决延续（templates.ts 头注释）：区块静态文案英文；后端
 * E_INVALID_INPUT 的 message 是中文（internal/theme/banned.go 直出），面板
 * 原样直显不改写。
 */
import { apiFetch, isApiError } from '@ploykit/client';

/* ------------------------------------------------------------------ */
/* 类型（契约逐字段）                                                    */
/* ------------------------------------------------------------------ */

/** ThemeSpec.style（Go ThemeStyle；palette_text 只进背景 prompt）。 */
export interface ThemeSpecStyle {
  style_phrase: string;
  palette_text?: string;
  materials?: string[];
}

/** 一件物品（Go ThemeItem；desc_en 进 prompt、label_zh 供展示）。 */
export interface ThemeSpecItem {
  desc_en: string;
  label_zh: string;
}

/** 一张图纸（Go ThemeSheet；class/orientation 恒取 Go sheetLayout 固定值）。 */
export interface ThemeSpecSheet {
  id: string;
  label: string;
  class: string; // billboard | wall_decor | free_standing | rug_floor
  orientation: string; // wall_left | wall_right | wall_back | center | flat_top
  items: ThemeSpecItem[];
}

/** ThemeDTO.spec（Go ThemeSpec v1）。 */
export interface ThemeSpec {
  version: number;
  name: string;
  keywords?: string[];
  mood?: string;
  scene_domain: string;
  characters_policy: 'none' | 'animals' | 'stylized_human';
  style: ThemeSpecStyle;
  brief: string;
  sheets: ThemeSpecSheet[]; // 恒 5×6（五张图纸 × 每张 6 件 = 30 件集）
  /** true = LLM 暂不可用、词表兜底产物——UI 要提示「按推荐模板生成」。 */
  fallback?: boolean;
}

/** GET /api/v1/themes* 的单条主题（Go themeDTO）。 */
export interface ThemeDTO {
  id: string;
  name: string;
  sourceText: string;
  spec: ThemeSpec;
  /** RFC3339（Go time.Time JSON）。展示用 slice(0,10) 取日期，禁 Intl（§4.3）。 */
  createdAt: string;
  updatedAt: string;
}

/** 详情响应里的一张图纸 prompt（Go assemble.go SheetPrompt）。 */
export interface ThemeSheetPrompt {
  id: string;
  label: string;
  class: string;
  orientation: string;
  prompt: string;
}

/** GET /api/v1/themes/{id} 的 prompts（Go assemble.go Prompts）。 */
export interface ThemePrompts {
  background: string;
  sheets: ThemeSheetPrompt[];
}

/** GET /api/v1/themes/{id} 响应。 */
export interface ThemeDetail {
  theme: ThemeDTO;
  prompts: ThemePrompts;
}

/* ------------------------------------------------------------------ */
/* 错误解析（ApiError → 面板语义）                                        */
/* ------------------------------------------------------------------ */

/** 面板可分型处理的错误类别（kind 决定 UI 分支，message 直显）。 */
export type ThemeErrorKind =
  | 'unauthenticated' // 401：未登录 → 面板出登录引导
  | 'theme_limit' // 400 E_THEME_LIMIT：每工作区 50 个上限
  | 'quota' // 402 QUOTA_EXCEEDED：月配额耗尽
  | 'invalid_input' // 400 E_INVALID_INPUT：后端中文 message 直显
  | 'forbidden' // 403：workspace 不在凭据范围等
  | 'not_found' // 404：主题不存在/跨工作区不可见（同形不泄露存在性）
  | 'server' // 5xx
  | 'network'; // TypeError / 断网

export interface ThemeError {
  kind: ThemeErrorKind;
  /** 直显文案：后端 message 有则原样透传（含 E_INVALID_INPUT 的中文），
   *  否则给英文兜底句（页面语言裁决内的运行时反馈）。 */
  message: string;
  status: number;
}

const FALLBACK_MESSAGES: Record<ThemeErrorKind, string> = {
  unauthenticated: 'Please sign in first — themes are saved to your account.',
  theme_limit: 'Your workspace has reached the limit of 50 themes. Delete one to make room.',
  quota: 'Monthly theme quota used up — check your plan for limits.',
  invalid_input: 'This description was rejected. Try rephrasing it.',
  forbidden: 'You do not have access to this workspace.',
  not_found: 'This theme no longer exists — it may have been deleted.',
  server: 'Something went wrong on our side. Please try again later.',
  network: 'Network hiccup — check your connection and try again.',
};

/** ApiError/未知异常 → ThemeError（不抛；面板只消费这一个形状）。 */
export function parseThemeError(err: unknown): ThemeError {
  if (err instanceof TypeError) {
    return { kind: 'network', message: FALLBACK_MESSAGES.network, status: 0 };
  }
  if (isApiError(err)) {
    let kind: ThemeErrorKind;
    switch (err.code) {
      case 'E_UNAUTHENTICATED':
        kind = 'unauthenticated';
        break;
      case 'E_THEME_LIMIT':
        kind = 'theme_limit';
        break;
      case 'QUOTA_EXCEEDED':
        kind = 'quota';
        break;
      case 'E_INVALID_INPUT':
        kind = 'invalid_input';
        break;
      case 'E_FORBIDDEN':
        kind = 'forbidden';
        break;
      case 'E_NOT_FOUND':
        kind = 'not_found';
        break;
      default:
        // 状态码兜底（code 未知但 status 说话：401/402/404/5xx/其他）。
        kind =
          err.status === 401
            ? 'unauthenticated'
            : err.status === 402
              ? 'quota'
              : err.status === 403
                ? 'forbidden'
                : err.status === 404
                  ? 'not_found'
                  : err.status >= 500
                    ? 'server'
                    : 'invalid_input';
    }
    return {
      kind,
      status: err.status,
      message: err.message?.trim() !== '' ? err.message : FALLBACK_MESSAGES[kind],
    };
  }
  return {
    kind: 'server',
    status: 0,
    message: err instanceof Error && err.message ? err.message : FALLBACK_MESSAGES.server,
  };
}

/* ------------------------------------------------------------------ */
/* client（POST/GET list/GET detail/DELETE + 生成管线联动）               */
/* ------------------------------------------------------------------ */

/** 输入上限：后端 clampText(MaxSourceText=500)（internal/theme/banned.go）。 */
export const SOURCE_TEXT_MAX = 500;

/** POST /api/v1/themes → 201 {theme}。 */
export function createCustomTheme(sourceText: string): Promise<ThemeDTO> {
  return apiFetch<{ theme: ThemeDTO }>('/api/v1/themes', {
    method: 'POST',
    body: { sourceText },
    // 30 件规划是同步 DeepSeek 调用（服务端同路由超时 90s，main.go Timeouts
    // overrides）——客户端默认 15s 必掐断，这里显式放宽。
    timeoutMs: 90_000,
  }).then((res) => res.theme);
}

/** GET /api/v1/themes → {themes:[ThemeDTO]}（created_at DESC）。 */
export async function listCustomThemes(): Promise<ThemeDTO[]> {
  const res = await apiFetch<{ themes: ThemeDTO[] }>('/api/v1/themes');
  return res.themes;
}

/** GET /api/v1/themes/{id} → {theme, prompts}。 */
export async function getCustomTheme(id: string): Promise<ThemeDetail> {
  return apiFetch<ThemeDetail>(`/api/v1/themes/${encodeURIComponent(id)}`);
}

/** DELETE /api/v1/themes/{id} → 204（apiFetch 对 204 返回 undefined）。 */
export function deleteCustomTheme(id: string): Promise<void> {
  return apiFetch<void>(`/api/v1/themes/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

/* ---- 生成管线联动 ---- */

/** 生成联动固定走推荐模板壳（room_shell_B）+ custom 风格（契约钉死）。 */
export const GENERATIONS_TEMPLATE_ID = 'room_shell_B';

/** 后端两段自由文本硬限（stylecards.go MaxStyleBriefLen=200，按 rune 计）。 */
export const GENERATION_TEXT_MAX = 200;

/**
 * 词边界截断到 ≤200（口径见文件头「truncateBrief 的截断口径」）：
 * 空白处收刀 → 不够长再硬切 → 去尾部残标点。纯函数，超短输入原样返回。
 */
export function truncateBrief(s: string, max = GENERATION_TEXT_MAX): string {
  const trimmed = s.trim();
  if (trimmed.length <= max) return trimmed;
  let out = trimmed.slice(0, max);
  // 词边界回退：`(.*\S)\s+\S*$` = 丢弃切点处的残词；残词前的保留段 ≥60% 才
  // 采纳（防「一整句英文只剩前几个词」），否则维持硬切（中文无空格场景）。
  const m = /^(.*\S)\s+\S*$/.exec(out);
  if (m && m[1].length >= Math.floor(max * 0.6)) out = m[1];
  // 去掉截断后挂着的半截标点/连接符（中英文标点、破折号、连字符）。
  out = out.replace(/[\s,.;:、，。；：—-]+$/u, '');
  return out;
}

/** POST /api/v1/generations 的 202 响应（sticker.go createResponse 子集）。 */
export interface GenerationStart {
  taskId: string;
  status: string;
}

/**
 * 用自定义主题发起贴纸生成：styleBrief = spec.style.style_phrase 截 200、
 * brief = spec.brief 截 200（后端超长 400 E_INVALID_STYLE，前端先截——见
 * 文件头「生成管线联动」）。themeId 可选（Phase 2/3 联动）：传入时管线完成
 * 后把编辑器文档回写 themes.project_doc（审核面晋升的前置条件）；后端校验
 * 不属当前工作区/非 user 来源 → 400 E_INVALID_THEME。202 {taskId} 后由调用
 * 方跳 /editor?task=<taskId> 消费既有进度卡，本函数不导航。
 */
export function generateWithTheme(spec: ThemeSpec, themeId?: string): Promise<GenerationStart> {
  return apiFetch<GenerationStart>('/api/v1/generations', {
    method: 'POST',
    body: {
      templateId: GENERATIONS_TEMPLATE_ID,
      styleId: 'custom',
      styleBrief: truncateBrief(spec.style.style_phrase),
      brief: truncateBrief(spec.brief),
      // 空值不携带（后端按非空校验；省一个空字符串字段的歧义）。
      ...(themeId ? { themeId } : {}),
    },
  });
}

/* ------------------------------------------------------------------ */
/* workspace 冷启动竞态兜底                                              */
/* ------------------------------------------------------------------ */

/** workspace 竞态重试参数：约 5s 内 4 次退避（provider 解析通常 <1s）。 */
const WS_RACE_MAX_ATTEMPTS = 4;
const WS_RACE_DELAY_MS = 1200;

/**
 * 识别「workspace 头还没就绪」的特定错误形状（wsMW 400 E_VALIDATION +
 * "X-Workspace-Id header required"，见文件头登录/workspace 态第 3 条）。
 * 只有这个形状允许重试——其余错误重试无意义且可能重复扣配额。
 */
function isWorkspaceRace(err: unknown): boolean {
  return (
    isApiError(err) &&
    err.status === 400 &&
    err.code === 'E_VALIDATION' &&
    err.message.includes('X-Workspace-Id')
  );
}

function sleep(ms: number): Promise<void> {
  return new Promise((r) => setTimeout(r, ms));
}

/**
 * 包装任意 themes 请求：撞上 workspace 竞态形状时退避重试，超次原样抛出
 * （parseThemeError 归 invalid_input/server，面板显示通用错误）。所有请求
 * 走这层——GET 无副作用可放心重试；POST 只在「请求从未到达业务层」（wsMW
 * 在业务 handler 之前就 400）时重试，不存在重复建档风险（themeID 由后端在
 * 通过 wsMW 之后才生成）。
 */
export async function withWorkspaceRace<T>(fn: () => Promise<T>): Promise<T> {
  let lastErr: unknown;
  for (let attempt = 0; attempt < WS_RACE_MAX_ATTEMPTS; attempt++) {
    try {
      return await fn();
    } catch (err) {
      lastErr = err;
      if (!isWorkspaceRace(err)) throw err;
      await sleep(WS_RACE_DELAY_MS * (attempt + 1));
    }
  }
  throw lastErr;
}

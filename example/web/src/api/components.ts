/**
 * 组件工作流 REST 封装（remediation plan Task 18 / docs/openapi.yaml tag
 * `video` 的 components 面）。
 *
 * - 类型与 openapi schemas 逐字对齐（VideoComponentCatalogEntry /
 *   VideoComponentSource / VideoComponentVariant / VideoComponentBundle /
 *   VideoSceneSpec）。
 * - 错误跟随 @ploykit/client ApiError taxonomy：E_SCENE_SOURCE_CONFLICT
 *   （custom 未采纳）与 E_VIDEO_VERSION_CONFLICT 由调用方识别后给具体动作。
 * - SourceStatus 三态机是本文件的核心概念：legacy（IR-only 真值）/
 *   synced（IR 与 SceneSpec 一致）/ custom（raw IR 已偏离——recompose 拒绝，
 *   必须先 adopt）。
 */
import { api } from '@ploykit/client';

// ---------------------------------------------------------------------------
// 类型（openapi schemas 逐字）
// ---------------------------------------------------------------------------

export type SourceStatus = 'legacy' | 'synced' | 'custom';

export interface ComponentViewport {
  width: number;
  height: number;
}

export interface NodeStyleRef {
  name: string;
  version: string;
}

export interface StyleProfile {
  name: string;
  version: string;
  node: NodeStyleRef;
  visual: {
    background: string;
    text: string;
    accent: string;
    muted: string;
    surface: string;
    stroke: string;
  };
  typography: {
    family: string;
    weight: string;
    scale: number;
    lineHeight: number;
  };
  layout: {
    safeMargin: number;
    gap: number;
    blockHeight: number;
    small: number;
    medium: number;
    large: number;
  };
  motion: {
    mood: string;
    enter: string;
    exit: string;
    easing: string;
    durationFrames: number;
  };
}

export interface VariantSummary {
  /** 变体行 id（替换/评审路由的入参）；目录据此可直接选择目标变体。 */
  variantId?: string;
  variantHash: string;
  style: string;
  viewport: ComponentViewport;
  fps: number;
  available: boolean;
  reason?: string;
  /** 自动评审结论（pass/warn/fail）；published 且无视觉结论 = 评审门之前发布的行，不可用。 */
  reviewStatus?: 'pass' | 'warn' | 'fail' | '';
  /** 视觉评审结论（pass/fail）；空 = 尚无视觉结论。 */
  visualReview?: 'pass' | 'fail' | '';
  /** 被接受的警告的原因（WARN 经人工说明后放行）。 */
  reviewOverrideReason?: string;
}

/** 一张评审证据图（contact sheet / motion strip / key frame）。 */
export interface EvidenceImage {
  name: string;
  key: string;
  sha256: string;
  bytes: number;
  url: string;
}

/** 变体证据响应（GET …/review/evidence）。 */
export interface VariantEvidence {
  variantId: string;
  status: ComponentVariant['status'];
  reviewStatus: 'pass' | 'warn' | 'fail' | '';
  evidenceDigest: string;
  visualReview: 'pass' | 'fail' | '';
  images: EvidenceImage[];
}

/** 视觉评审输入（POST …/review）——变体发布的唯一通道。 */
export interface VisualReviewInput {
  decision: 'pass' | 'fail';
  note: string;
  /** 结论绑定的证据摘要：证据重采后旧结论失效（409 E_VIDEO_REVIEW_EVIDENCE_STALE）。 */
  evidenceDigest: string;
  /** 自动评审为 WARN 时放行必须给出理由。 */
  overrideReason?: string;
  reviewer?: 'human' | 'agent';
}

export interface ComponentDefinition {
  ref: string;
  kind: 'native' | 'node' | 'free-scene';
  inputSchema: unknown;
  slots?: unknown;
  variants: unknown;
  capabilities: string[];
  events: string[];
  anchors: string[];
}

export interface ComponentCatalogEntry {
  definition: ComponentDefinition;
  available: boolean;
  reason?: string;
  variants: VariantSummary[];
  previewKey?: string;
}

/** 目录 inputSchema 里本页能渲染成表单字段的子集（JSON Schema 子集，递归）。 */
export interface InputProperty {
  type?: string;
  title?: string;
  description?: string;
  enum?: unknown[];
  default?: unknown;
  /** 数组项 schema（可递归：number/string/boolean/object/array）。 */
  items?: InputProperty;
  /** 对象字段（object 类型的 properties；additionalProperties 恒为 false）。 */
  properties?: Record<string, InputProperty>;
  /** 对象/数组边界（schema 的 maxItems/minItems 等原样透传）。 */
  minItems?: number;
  maxItems?: number;
  minimum?: number;
  maximum?: number;
  maxLength?: number;
}

export function inputProperties(schema: unknown): { properties: Record<string, InputProperty>; required: string[] } {
  const s = (schema ?? {}) as { properties?: Record<string, InputProperty>; required?: string[] };
  return { properties: s.properties ?? {}, required: s.required ?? [] };
}

/** 证据图的同源授权地址（文件处理器按变体归属放行）。 */
export function evidenceFileUrl(key: string): string {
  return `/api/video/files/${key}`;
}

export interface ComponentSource {
  id?: string;
  workspaceId?: string;
  definitionRef: string;
  kind: 'native' | 'node' | 'free-scene';
  inputs: unknown;
  context: {
    algorithmSetVersion: string;
    seed: number;
    assets?: unknown;
    measurements?: unknown;
  };
  sourceHash?: string;
}

export interface ComponentVariant {
  /** 变体行 id（变体详情/证据/评审路由的入参）。 */
  id?: string;
  sourceId?: string;
  sourceHash?: string;
  workspaceId?: string;
  style: StyleProfile;
  viewport: ComponentViewport;
  fps: number;
  consumerProfile?: string;
  artifactKind: 'node-bundle' | 'go-ir';
  variantHash: string;
  manifestKey?: string;
  bundleKey?: string;
  bundleHash?: string;
  bundleBytesSha256?: string;
  events?: Record<string, { start: number; end: number }>;
  degraded?: string[];
  status: 'draft' | 'published' | 'rejected';
  review?: {
    status: 'pass' | 'warn' | 'fail';
    checks: { code: string; status: string; message: string; ref?: string }[];
    /** 证据名 → 存储键（图在 /api/video/files/<key>）。 */
    images?: Record<string, string>;
    imageHashes?: Record<string, string>;
    /** 证据摘要：视觉结论必须绑定它。 */
    evidenceDigest?: string;
    visual?: { decision: 'pass' | 'fail'; note?: string; reviewer?: string; actor?: string; at?: string };
  };
  reviewOverrideReason?: string;
}

export interface VariantArtifact {
  variantHash: string;
  manifest?: unknown;
  bundle?: unknown;
}

export interface ComponentBundle {
  bundleVersion: number;
  source: ComponentSource;
  variants: ComponentVariant[];
  /** P1-04 v2 信封：逐变体独立 artifact 文档（variantHash 寻址）。 */
  artifacts?: VariantArtifact[];
  assets?: {
    assetId: string;
    /** 导出侧文档字段（源租户 key）；导入侧一律忽略并按内容重派生。 */
    key?: string;
    mimeType: string;
    sha256: string;
    dataBase64: string;
  }[];
  fonts?: {
    artifactFamily: string;
    family: string;
    weight?: string;
    key?: string;
    sha256: string;
    dataBase64: string;
  }[];
  preview?: { kind: string; key?: string; variantHash?: string; sha256?: string; dataBase64?: string }[];
}

export interface ImportResult {
  source: ComponentSource;
  variants: ComponentVariant[];
}

// ---------------------------------------------------------------------------
// API
// ---------------------------------------------------------------------------

export const componentsApi = {
  /** 统一目录（GET /api/video/components）——可用性是变体行真值。 */
  list: () => api.get<{ items: ComponentCatalogEntry[] }>('/api/video/components'),

  /** 编译组件源为不可变变体（POST /api/video/components/compile，born draft）。 */
  compile: (body: {
    source: ComponentSource;
    style: StyleProfile;
    viewport: ComponentViewport;
    fps: number;
  }) => api.post<ComponentVariant>('/api/video/components/compile', body),

  /** 导出单包（GET /api/video/components/{variantID}/export）。 */
  exportBundle: (variantId: string) =>
    api.get<ComponentBundle>(`/api/video/components/${variantId}/export`),

  /** 导入单包（POST /api/video/components/import——一次导入完成全部绑定）。 */
  importBundle: (bundle: ComponentBundle) =>
    api.post<ImportResult>('/api/video/components/import', bundle),

  /**
   * 替换/恢复项目内嵌组件变体（PUT .../components/{elementID}/variant）。
   * restore=true 走审计回滚（video.component.restored）——后端 handleReplace
   * ComponentVariant 把请求路由到 RestoreVariant；缺省 = 正向替换
   * （video.component.replaced）。openapi：body 传 `restore: true`。
   */
  replace: (
    projectId: string,
    elementId: string,
    variantId: string,
    expectedVersion?: number,
    restore?: boolean,
  ) =>
    api.put<{ version: number; element_id: string; variant_id: string; restored?: boolean }>(
      `/api/video/projects/${projectId}/components/${elementId}/variant`,
      {
        variant_id: variantId,
        ...(expectedVersion === undefined ? {} : { expected_version: expectedVersion }),
        ...(restore ? { restore: true } : {}),
      },
    ),

  /** 读一个变体（GET /api/video/component-variants/{id}）。 */
  getVariant: (variantId: string) =>
    api.get<ComponentVariant>(`/api/video/component-variants/${variantId}`),

  /** 变体证据图（GET /api/video/component-variants/{id}/review/evidence）。 */
  evidence: (variantId: string) =>
    api.get<VariantEvidence>(`/api/video/component-variants/${variantId}/review/evidence`),

  /** 重采证据（POST …/review/evidence——跑截图桥，只对 draft 行）。 */
  refreshEvidence: (variantId: string) =>
    api.post<ComponentVariant>(`/api/video/component-variants/${variantId}/review/evidence`, {}),

  /** 提交视觉评审结论（POST …/review——编译永不发布，这是唯一发布通道）。 */
  review: (variantId: string, body: VisualReviewInput) =>
    api.post<ComponentVariant>(`/api/video/component-variants/${variantId}/review`, body),

  /** 以 SceneSpec 重编译项目（POST /api/video/projects/{id}/scene）。 */
  plan: (projectId: string, scene: unknown, expectedVersion?: number) =>
    api.post<{ ir: unknown; source_status: SourceStatus }>(`/api/video/projects/${projectId}/scene`, {
      scene,
      ...(expectedVersion === undefined ? {} : { expected_version: expectedVersion }),
    }),

  /** 采纳当前 IR 为新的作者真值（POST /api/video/projects/{id}/scene/adopt）。 */
  adopt: (projectId: string, expectedVersion?: number) =>
    api.post<{ scene: unknown }>(`/api/video/projects/${projectId}/scene/adopt`, {
      ...(expectedVersion === undefined ? {} : { expected_version: expectedVersion }),
    }),
};

// ---------------------------------------------------------------------------
// SceneSpec 编辑器工具（R-13）：分区表单与 JSON 文本双向同步用的文档形状
// ---------------------------------------------------------------------------

export interface SpecPlacement {
  mode?: string;
  slot?: string;
  x?: number;
  y?: number;
  w?: number;
  h?: number;
  z?: number;
}

export interface SpecContentBag {
  text?: string;
  src?: string;
  color?: string;
  fontSize?: number;
  [key: string]: unknown;
}

export interface SceneSpecElement {
  id: string;
  type: string;
  role?: string;
  content: SpecContentBag;
  placement: SpecPlacement;
  startFrame?: number;
  endFrame?: number;
  motion?: unknown;
  [key: string]: unknown;
}

export interface SceneSpecComponent {
  id: string;
  variantId?: string;
  x?: number;
  y?: number;
  z?: number;
  atFrame?: number;
  placement?: SpecPlacement;
  [key: string]: unknown;
}

export interface SceneSpecMeta {
  fps: number;
  width: number;
  height: number;
  durationSec: number;
}

/** 分区表单编辑的文档形状；未识别的字段原样保留（表单不丢作者手写的内容）。 */
export interface SceneSpecEditorDoc {
  schemaVersion?: number;
  meta: SceneSpecMeta;
  script?: string;
  style?: Record<string, unknown>;
  elements: SceneSpecElement[];
  components?: SceneSpecComponent[];
  [key: string]: unknown;
}

export function emptySceneSpec(): SceneSpecEditorDoc {
  return {
    schemaVersion: 1,
    meta: { fps: 30, width: 1080, height: 1920, durationSec: 5 },
    elements: [],
  };
}

/** 解析 JSON 文本为可编辑文档；不是对象、或 elements/components 不是数组时返回 null（表单保持原样）。 */
export function parseSceneSpec(text: string): SceneSpecEditorDoc | null {
  const trimmed = text.trim();
  if (!trimmed) return null;
  let parsed: unknown;
  try {
    parsed = JSON.parse(trimmed);
  } catch {
    return null;
  }
  if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) return null;
  const doc = parsed as Record<string, unknown>;
  if (doc.elements !== undefined && !Array.isArray(doc.elements)) return null;
  if (doc.components !== undefined && !Array.isArray(doc.components)) return null;
  return parsed as SceneSpecEditorDoc;
}

const INDEX_KEY = /^\d+$/u;

function keyOf(container: unknown, key: string | number): string | number {
  if (typeof key === 'number') return key;
  return Array.isArray(container) && INDEX_KEY.test(key) ? Number(key) : key;
}

export function readPath(obj: unknown, path: Array<string | number>): unknown {
  let cur: unknown = obj;
  for (const key of path) {
    if (cur === null || typeof cur !== 'object') return undefined;
    cur = (cur as Record<string | number, unknown>)[keyOf(cur, key)];
  }
  return cur;
}

/**
 * 不可变地写入一个路径；value 为 undefined 时删除该键。数字字符串在数组里
 * 当下标用（表单拿到的是字符串下标）。
 */
export function writePath<T>(obj: T, path: Array<string | number>, value: unknown): T {
  if (path.length === 0) return value as T;
  const [head, ...rest] = path;
  if (obj === undefined || obj === null) {
    // A missing intermediate is created on write; a delete along a
    // missing path has nothing to remove.
    if (value === undefined) return undefined as T;
    obj = {} as T;
  }
  if (typeof obj !== 'object') return obj;
  const key = keyOf(obj, head);
  if (Array.isArray(obj)) {
    const next = [...obj];
    if (rest.length === 0) {
      if (value === undefined) next.splice(key as number, 1);
      else next[key as number] = value;
    } else {
      next[key as number] = writePath(next[key as number], rest, value);
    }
    return next as unknown as T;
  }
  const next: Record<string | number, unknown> = { ...(obj as Record<string | number, unknown>) };
  if (rest.length === 0) {
    if (value === undefined) delete next[key];
    else next[key] = value;
    return next as T;
  }
  const child = writePath(next[key], rest, value);
  if (child === undefined) delete next[key];
  else next[key] = child;
  return next as T;
}

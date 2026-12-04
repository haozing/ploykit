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
  variantHash: string;
  style: string;
  viewport: ComponentViewport;
  fps: number;
  available: boolean;
  reason?: string;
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
    images?: Record<string, string>;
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
  preview?: { kind: string; key: string }[];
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

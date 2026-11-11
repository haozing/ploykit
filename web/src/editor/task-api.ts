/**
 * 生成任务 API 契约（docs/09-tool-site-dev-plan.md §6）+ 进度事件 payload 类型
 * （§5.6 事件表，wsx 帧 type = "sticker.task.progress"）。
 *
 * 与 Go 侧 example/internal/sticker/sticker.go 的 DTO 逐字段一致（generationDTO
 * /faceProgress/manifestSticker）。WS 只是加速器，manifest/状态机永远是真相
 * （docs/09 D2）：丢帧一律靠轮询对账。
 *
 * 【WS 帧契约（P1-2 审计修复，2026-11-07）】字段名以 Go 侧
 * example/internal/sticker/events.go recordEvent 为准，勿凭直觉改回：
 *   - wsx 帧 type 固定 "sticker.task.progress"（events.go WSEventTaskProgress），
 *     不随事件子类型变化——子类型在 payload 内部区分；
 *   - payload 事件判别字段是 `event`（Go：payload["event"] = typ），不是 `type`；
 *   - payload 另带 `taskId`（Go：payload["taskId"] = taskID）。
 * 解析时读 payload.event；读 payload.type 恒为 undefined（P1-2 事故根因）。
 *
 * 【face 字段语义（按类图纸改造，2026-11-07）】事件 payload 与 progress 记录的
 * `face` 键填**图纸 ID**（wall_left_furniture / wall_right_furniture /
 * wall_decor / free_standing / rug_floor 五类），不再是 left|right|floor 三面名；
 * 字段名 `face` 保持不变（Go 侧 recordEvent 的键不改）。事件名、payload 形状
 * 与件数计数（sticker_done 逐件累计 / face_done 汇总 ok）均不变——仍以
 * Go events.go 为准，勿凭直觉改回。
 * 注：web 无单测设施（无 vitest/jest），契约回归靠本注释锚点 + tsc 门禁；
 *   引入测试设施后请补 fixture 用例（payload={event:"face_started",...}）。
 */
import { apiFetch } from '@ploykit/client';

/** 生成任务状态机：pending → generating → cutting → done/partial/failed/canceled */
export type GenerationTaskStatus =
  | 'pending'
  | 'generating'
  | 'cutting'
  | 'done'
  | 'partial'
  | 'failed'
  | 'canceled';

/** 单张图纸进度（键 = 图纸 ID；sheetsDone/sheetsTotal = 已生成/总宫格张数，
 * ok = 已切出合格件数——sticker_done 逐件累计、face_done 汇总，计数逻辑不变）。 */
export interface FaceProgress {
  state: string; // pending|generating|done
  sheetsDone: number;
  sheetsTotal: number;
  ok: number;
}

/** GET /api/v1/generations/{id} 响应。 */
export interface GenerationStatus {
  taskId: string;
  status: GenerationTaskStatus;
  /** 键为图纸 ID（wall_left_furniture 等五类，见文件头 face 字段语义锚点）。 */
  progress: Record<string, FaceProgress | undefined>;
  manifest: ManifestDTO | null;
  projectDocUrl: string | null;
}

/** manifest（终态后写入）里的贴纸条目。 */
export interface ManifestSticker {
  id: string; // "{face}-{idx}"，face 为图纸 ID（如 wall_left_furniture-01）
  /** 图纸 ID（wall_left_furniture 等五类，不再是 left|right|floor 三面名）。 */
  face: string;
  index: number;
  status: 'ok' | 'missing';
  wpx?: number;
  anchor: [number, number];
  renderMode: string;
  mountType: string;
  file?: string;
  thumb?: string;
  missingReason: string | null;
}

/** manifest 主体。 */
export interface ManifestDTO {
  taskId: string;
  templateId: string;
  status: string;
  stickers: ManifestSticker[];
  errors: string[];
}

/**
 * "sticker.task.progress" 帧的 payload（docs/09 §5.6 事件表 + Go events.go）。
 * 判别字段是 `event`（见文件头契约锚点）；每个 payload 另带 taskId。
 * 各事件的 `face` 字段 = 图纸 ID（见文件头「face 字段语义」锚点），
 * 字段名与 payload 形状保持不变。
 * §5.6 五类之外，Go 还会补发任务级迁移事件 task_created / task_started /
 * task_cutting / task_canceled（events.go 常量注释），进度卡对其只透传不消费。
 *
 * 动态物品流水线事件（docs/10 v2 §3 七段式，I1 同步实现）：style_shell_ready
 * （S0 风格壳就绪）、sheet_planned（S1 规划落库）、stickers_named（S5 识图
 * 命名完成）——进度卡对其只做文案映射，未知类型一律静默（describeEvent
 * default 返回 null，不影响轮询真相）。
 */
export type StickerTaskEvent =
  | { event: 'face_started'; face: string; sheet: number; attempt: number }
  | { event: 'sticker_done'; face: string; index: number; stickerId: string; w: number; h: number }
  | { event: 'face_done'; face: string; ok: number; missing: number[]; regenerated: number }
  | { event: 'task_done'; status: 'done' | 'partial'; projectDocUrl: string; manifestUrl: string }
  | { event: 'task_failed'; face?: string; reason: string; retriable: boolean }
  | { event: 'task_created'; templateId: string; styleId: string }
  | { event: 'task_started'; templateId: string; styleId: string }
  | { event: 'task_cutting' }
  | { event: 'task_canceled' }
  | { event: 'style_shell_ready'; styleId?: string; cached?: boolean }
  | { event: 'sheet_planned'; total?: number }
  | { event: 'stickers_named'; total?: number };

/** 从 wsx 帧负载还原事件（payload.event 由 Go recordEvent 写入；解析失败返回 null）。 */
export function parseTaskEvent(payload: unknown): StickerTaskEvent | null {
  if (typeof payload !== 'object' || payload === null) return null;
  // 判别字段是 `event`（Go events.go recordEvent：payload["event"] = typ）。
  // 历史教训（P1-2）：读 `type` 恒为 undefined，WS 加速器全废。
  const t = (payload as { event?: unknown }).event;
  if (typeof t !== 'string') return null;
  return payload as StickerTaskEvent;
}

/** 终态判定：终态后停止轮询、不再消费 WS（幂等对账由调用方一次收口）。 */
export function isTerminalStatus(s: GenerationTaskStatus): boolean {
  return s === 'done' || s === 'partial' || s === 'failed' || s === 'canceled';
}

/** GET /api/v1/generations/{id}（apiFetch 自带 CSRF/错误分类，GET 无 CSRF 负担）。 */
export function fetchGeneration(taskId: string): Promise<GenerationStatus> {
  return apiFetch<GenerationStatus>(`/api/v1/generations/${encodeURIComponent(taskId)}`);
}

/** 图纸 ID → 中文名（进度卡展示；未知 ID 由调用方回退显示原文）。
 * 五类图纸与 Go 侧按类图纸改造一致（docs/09 §5.3）：billboard 家具占 a/b 两墙、
 * wall_decor 墙饰（flipX 镜像用于右墙）、free_standing 通用立式、rug_floor
 * 地毯（decal 正俯视贴地）。 */
export const SHEET_LABELS: Record<string, string> = {
  wall_left_furniture: 'A-wall furniture',
  wall_right_furniture: 'B-wall furniture',
  wall_decor: 'Wall decor',
  free_standing: 'Freestanding items',
  rug_floor: 'Floor rugs',
};

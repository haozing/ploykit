import { useEffect, useRef, useState } from 'react';
import { useWorkspace, useWsFrame, useWsScope } from '@ploykit/hooks';
import { isApiError } from '@ploykit/client';
import { useLocation, useNavigate } from '@tanstack/react-router';
import { wsClient } from '../ws';
import {
  SHEET_LABELS,
  fetchGeneration,
  isTerminalStatus,
  parseTaskEvent,
  type GenerationStatus,
  type StickerTaskEvent,
} from './task-api';

/**
 * 编辑器顶部任务进度卡（docs/09 §4.3「唯一新增组件」）：
 * 按类图纸清单（5 张图纸 × 6 件 = 30 件）的生成进度 + 终态回调。
 *
 * 图纸驱动（docs/09 §5.3 按类图纸改造，2026-11-07）：事件 payload 与 progress
 * 记录的 `face` 键填图纸 ID（wall_left_furniture 等五类），不再是三面名；
 * 行清单按图纸 ID 展开（SHEET_ORDER 固定序 + 未知 ID 追加尾部显示原文），
 * 件数计数逻辑不变（Go 侧 sticker_done 逐件累计 / face_done 汇总 ok，
 * 前端只读 progress[id].ok）。
 *
 * 对账规则（docs/09 D2 / §5.6）：WS（wsx "sticker.task.progress"，workspace
 * scope）只做加速——每帧触发一次立即对账；真相永远来自
 * GET /api/v1/generations/{id} 的 2s 幂等轮询，丢帧/重连/未登录 WS 均不影响
 * 最终一致。终态 done/partial → onProjectDoc(projectDocUrl)（父组件取回
 * ProjectDoc 走编辑器 applyProject 填充侧边栏）；failed/canceled → onFailed。
 *
 * 本组件是 CSR（/editor 路由）专属，可自由使用 Provider 系 hooks。
 */

const POLL_MS = 2000;

const STATUS_LABELS: Record<string, string> = {
  pending: 'Queued',
  generating: 'Generating',
  cutting: 'Cutting stickers',
  done: 'Done',
  partial: 'Partially done',
  failed: 'Failed',
  canceled: 'Canceled',
};

/** 图纸固定展示序（五类图纸 ID，与 docs/09 §5.3 / Go 侧按类图纸改造一致；
 * 运行时 progress 里出现的未知图纸 ID 会追加在尾部、显示原文）。 */
const SHEET_ORDER = [
  'wall_left_furniture',
  'wall_right_furniture',
  'wall_decor',
  'free_standing',
  'rug_floor',
] as const;

/** 图纸 ID → 行名（映射表给中文名，未知 ID 显示原文）。 */
const sheetLabel = (id: string): string => SHEET_LABELS[id] ?? id;

export interface TaskProgressCardProps {
  taskId: string;
  /** 终态 done/partial：携带 task 产出的 ProjectDoc URL（仅触发一次）。 */
  onProjectDoc: (projectDocUrl: string, status: 'done' | 'partial') => void;
  /** 终态 failed/canceled：携带状态（仅触发一次）。 */
  onFailed: (status: 'failed' | 'canceled') => void;
}

export function TaskProgressCard({ taskId, onProjectDoc, onFailed }: TaskProgressCardProps) {
  const { current } = useWorkspace();
  const wsId = current?.id;
  const navigate = useNavigate();
  const { pathname } = useLocation();

  const [status, setStatus] = useState<GenerationStatus | null>(null);
  const [lastEvent, setLastEvent] = useState<StickerTaskEvent | null>(null);
  const [pollError, setPollError] = useState<string | null>(null);
  /** 任务查无此行（连续 3 次 404）后的终态提示：轮询已停，不再自愈。 */
  const [gone, setGone] = useState(false);

  // 终态只收口一次（WS 帧与轮询都可能先到）；轮询定时器随终态拆除。
  const settledRef = useRef(false);
  const timerRef = useRef<ReturnType<typeof setInterval> | null>(null);
  /** 连续 404 计数（中间夹任何其他错误即清零）——任务行被清才连发 404。 */
  const notFoundRef = useRef(0);

  useEffect(() => {
    wsClient.connect();
    return () => wsClient.close();
  }, []);

  useEffect(() => {
    if (settledRef.current) return;

    const stop = () => {
      if (timerRef.current !== null) {
        clearInterval(timerRef.current);
        timerRef.current = null;
      }
    };

    // 幂等对账：取全量状态。终态在此处统一收口（WS 帧只是提前触发下一次对账）。
    const reconcile = async () => {
      if (settledRef.current) return;
      try {
        const s = await fetchGeneration(taskId);
        setStatus(s);
        setPollError(null);
        if (s.status === 'done' || s.status === 'partial') {
          settledRef.current = true;
          stop();
          if (s.projectDocUrl) onProjectDoc(s.projectDocUrl, s.status);
          // 终态却缺产物 URL：按失败路径提示，绝不静默（manifest 是真相，
          // 没有 ProjectDoc 就没有可填充的货架）。
          else onFailed('failed');
        } else if (s.status === 'failed' || s.status === 'canceled') {
          settledRef.current = true;
          stop();
          onFailed(s.status);
        }
      } catch (err: unknown) {
        // 会话失效：与 TemplateLandingPage.start 同款跳转（state.from 由
        // loginRedirectTarget 守卫回跳）；stop() 拆定时器，路由切换即卸载。
        if (isApiError(err, 'E_UNAUTHENTICATED')) {
          stop();
          setPollError(null);
          void navigate({ to: '/login', state: { from: pathname } as never });
          return;
        }
        // 连续 3 次 404：任务不存在/已被清理，等不来自愈——终态化提示并停止
        // 轮询（P2 审计修复）；计数被任何其他错误打断即清零。
        if (isApiError(err) && err.status === 404) {
          notFoundRef.current += 1;
          if (notFoundRef.current >= 3) {
            settledRef.current = true;
            stop();
            setPollError(null);
            setGone(true);
          }
          return;
        }
        notFoundRef.current = 0;
        // 其余（网络抖动/网关错误等）：不中断轮询，展示最近一次错误等下轮自愈。
        setPollError(isApiError(err) ? err.message : String(err));
      }
    };

    void reconcile();
    timerRef.current = setInterval(() => void reconcile(), POLL_MS);
    return stop;
    // onProjectDoc/onFailed 由父组件以稳定引用传入（useCallback），不入依赖。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [taskId]);

  // WS 加速：每帧立即触发一次对账（对账本身幂等）。wsId 未就绪时不订阅，
  // 轮询照常工作——WS 缺席不影响正确性（D2）。
  useWsScope('workspace', wsId, wsClient);
  useWsFrame('sticker.task.progress', (frame) => {
    const ev = parseTaskEvent(frame.payload);
    if (!ev) return;
    setLastEvent(ev);
    if (!settledRef.current) void fetchGeneration(taskId).then(setStatus).catch(() => {});
  }, wsClient);

  const statusLabel = status ? (STATUS_LABELS[status.status] ?? status.status) : 'Connecting';
  const settled = status !== null && isTerminalStatus(status.status);
  // 行清单 = 固定五类图纸序 + 运行时 progress 里的未知图纸 ID（追加尾部、原文展示）。
  const progress = status?.progress ?? {};
  const sheetIds = [
    ...SHEET_ORDER,
    ...Object.keys(progress).filter((id) => !(SHEET_ORDER as readonly string[]).includes(id)),
  ];
  const sheets = sheetIds.map((id) => ({ id, p: progress[id] }));

  return (
    <div className="task-card" role="status" aria-live="polite">
      <div className="task-card-head">
        <span className="task-card-title">
          {settled ? statusLabel : `${statusLabel} · ${taskId.slice(0, 8)}…`}
        </span>
        <span className="task-card-hint">{describeEvent(lastEvent) ?? '5 sheets × 6 items each, 30 stickers in total'}</span>
      </div>
      <ul className="task-card-sheets">
        {sheets.map(({ id, p }) => (
          <li key={id} className="task-sheet" data-state={p?.state ?? 'pending'}>
            <span className="task-sheet-name">{sheetLabel(id)}</span>
            <span className="task-sheet-bar" aria-hidden="true">
              <i
                style={{
                  width: `${p ? Math.round((p.sheetsDone / Math.max(1, p.sheetsTotal)) * 100) : 0}%`,
                }}
              />
            </span>
            <span className="task-sheet-count">
              {p ? `${p.sheetsDone}/${p.sheetsTotal} sheets${p.ok > 0 ? ` · ${p.ok} items` : ''}` : 'Waiting'}
            </span>
          </li>
        ))}
      </ul>
      {gone && (
        <p className="task-card-err" role="alert">
          Task not found or already cleaned up (repeated 404s). Progress polling has stopped. Please go back to the template page and start a new task.
        </p>
      )}
      {!gone && pollError && <p className="task-card-err">Status check failed, retrying: {pollError}</p>}
    </div>
  );
}

/** 把最近的 WS 事件翻译成一行人话（无事件时返回 null 走默认文案）。
 * payload.face = 图纸 ID（见 task-api.ts 头部「face 字段语义」锚点），
 * 展示名走 SHEET_LABELS 映射，未知 ID 显示原文。
 * 动态物品流水线事件（docs/10 v2 §3）只做静态文案映射；default 静默——
 * 未知类型显示不出文案但绝不影响轮询对账（真相在 GET /generations/{id}）。 */
function describeEvent(ev: StickerTaskEvent | null): string | null {
  if (!ev) return null;
  const sheetId = (ev as { face?: string }).face ?? '';
  const sheet = sheetLabel(sheetId);
  // 判别字段是 `event`（Go events.go recordEvent；见 task-api.ts 头部契约锚点）。
  switch (ev.event) {
    case 'style_shell_ready':
      return 'Style background ready';
    case 'sheet_planned':
      return 'Item list planned';
    case 'stickers_named':
      return 'AI naming done';
    case 'face_started':
      return `${sheet} generation started${ev.attempt > 1 ? ` (attempt ${ev.attempt})` : ''}`;
    case 'sticker_done':
      return `${sheet} sticker #${ev.index} done (${ev.w}×${ev.h}px)`;
    case 'face_done':
      return ev.missing.length > 0
        ? `${sheet} finished, ${ev.missing.length} missing items will be filled automatically`
        : `${sheet} finished (all items)`;
    case 'task_done':
      return ev.status === 'done' ? 'All done, filling the sidebar…' : 'Partially done, filling available stickers…';
    case 'task_failed':
      return `Task failed: ${ev.reason}`;
    default:
      return null;
  }
}

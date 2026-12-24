/**
 * 组件工作流页面（remediation plan Task 18；交付审计 P1-10 / R-13 对齐）：
 * 统一目录浏览 → 编译（draft）→ 看证据 → 视觉评审（唯一发布通道）→
 * 替换/恢复 → 单包导入导出 → SceneSpec 分区作者界面（AdoptIR 门禁）。
 *
 * 编译永不发布（交付审计 R-02）：编译产出 draft + 证据，页面把证据图直接
 * 显示出来（contact sheet / motion strip / key frames），作者看完再提交
 * 结论；自动评审为 WARN 时放行必须填写理由（overrideReason）。
 *
 * SceneSpec 不再只是一段 JSON（R-13）：内容 / 布局 / 风格 / 动效四个分区
 * 表单与底部的 JSON 文本域双向同步——表单改一处 JSON 立即更新，JSON 粘贴
 * 进来表单立即重建。plan / adopt 自动带上页面已加载的项目版本（乐观锁）。
 *
 * 错误态都有具体动作（plan 要求"不只显示失败"）：
 *   custom       → 提示先采用（AdoptIR）+ 重新编译按钮 disabled
 *   409 版本冲突 → 提示刷新版本号
 *   编译器未接线 → 提示配置 TOVIDEO_COMPILER_*（预编译导入不受影响）
 *   review fail  → 展示检查清单 + 拒绝原因
 */
import { useId, useMemo, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button } from '@ploykit/ui/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@ploykit/ui/components/ui/card';
import { Input } from '@ploykit/ui/components/ui/input';
import { Label } from '@ploykit/ui/components/ui/label';
import { Textarea } from '@ploykit/ui/components/ui/textarea';
import {
  componentsApi,
  evidenceFileUrl,
  inputProperties,
  type ComponentBundle,
  type ComponentCatalogEntry,
  type ComponentVariant,
  type EvidenceImage,
  type ImportResult,
  type SceneSpecEditorDoc,
  emptySceneSpec,
  parseSceneSpec,
  readPath,
  writePath,
  type SourceStatus,
} from '../api/components';
import { videoApi, type VideoSourceStatus } from '../api/video';
import { isApiError } from '@ploykit/client';

function errText(e: unknown): string {
  if (isApiError(e, 'E_SCENE_SOURCE_CONFLICT')) {
    return '当前 IR 已被专家模式修改，请先采用为新的 SceneSpec';
  }
  if (isApiError(e, 'E_VIDEO_VERSION_CONFLICT')) {
    return '版本号过期（他人已修改）——刷新页面拿最新版本后重试';
  }
  if (isApiError(e, 'E_COMPONENT_COMPILER_UNAVAILABLE')) {
    return '动态编译器未配置（TOVIDEO_COMPILER_*）——预编译导入路径不受影响';
  }
  if (isApiError(e, 'E_FEATURE_DISABLED')) {
    return '组件工作流未开启（VIDEO_COMPONENTS_V2）';
  }
  if (isApiError(e, 'E_VIDEO_REVIEW_EVIDENCE_STALE')) {
    return '证据已被重新采集——请看最新的证据图后重新提交结论';
  }
  if (isApiError(e, 'E_VIDEO_VARIANT_REVIEWED')) {
    return '该变体已有视觉结论；需要改判请重新编译出新变体';
  }
  return e instanceof Error ? e.message : String(e);
}

/** 三态机 → 面向作者的说明（audit 语义，逐字对应 legacy/synced/custom）。 */
const SOURCE_STATUS_LABEL: Record<SourceStatus | VideoSourceStatus, string> = {
  legacy: 'legacy（无 SceneSpec，IR-only 真值）',
  synced: 'synced（IR 与 SceneSpec 一致）',
  custom: 'custom（raw IR 已偏离 spec，需先采用）',
};

const REVIEW_STATUS_LABEL: Record<string, string> = {
  pass: '通过',
  warn: '警告',
  fail: '未通过',
  '': '—',
};

/**
 * 解析 textarea 的 JSON 输入（编译 source/style、导入包、SceneSpec 共用）。
 * 失败返回 null 并经 onError 上报——空输入与坏 JSON 都是输入问题，不发请求。
 */
function parseJSONInput(text: string, what: string): { ok: true; value: unknown } | { ok: false; message: string } {
  const trimmed = text.trim();
  if (!trimmed) return { ok: false, message: `请输入${what}` };
  try {
    return { ok: true, value: JSON.parse(trimmed) };
  } catch {
    return { ok: false, message: `${what}不是合法 JSON` };
  }
}

/** 触发浏览器下载（jsdom 无 createObjectURL 时静默跳过——预览仍在页面）。 */
function downloadJSON(filename: string, data: unknown) {
  try {
    const blob = new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' });
    const url = URL.createObjectURL?.(blob);
    if (!url) return;
    const a = document.createElement('a');
    a.href = url;
    a.download = filename;
    a.click();
    if (URL.revokeObjectURL) URL.revokeObjectURL(url);
  } catch {
    // 下载是便利功能；导出预览已把完整单包显示在页面上。
  }
}

// ---------------------------------------------------------------------------
// 证据与评审
// ---------------------------------------------------------------------------

/** 变体报告里记录的证据图 → 带授权地址的列表（名字保持稳定，供文本断言）。 */
function imagesFromReview(review: NonNullable<ComponentVariant['review']>): EvidenceImage[] {
  return Object.entries(review.images ?? {}).map(([name, key]) => ({ name, key, sha256: review.imageHashes?.[name] ?? '', bytes: 0, url: evidenceFileUrl(key) }));
}

/** 证据图墙：每张图直接显示（R-13——此前只列 key 名，作者看不到像素）。 */
function EvidenceGallery({ images, testId = 'review-images' }: { images: EvidenceImage[]; testId?: string }) {
  if (images.length === 0) return null;
  return (
    <div data-testid={testId} className="grid gap-2 sm:grid-cols-2">
      {images.map((img) => (
        <figure key={img.name} className="space-y-1">
          <img
            data-testid={`${testId}-${img.name}`}
            src={img.url}
            alt={img.name}
            loading="lazy"
            className="max-h-64 w-full rounded border border-border bg-background object-contain"
          />
          <figcaption className="text-[11px] text-muted-foreground">
            {img.name}
            {img.sha256 ? ` · sha256 ${img.sha256.slice(0, 12)}…` : ''}
          </figcaption>
        </figure>
      ))}
    </div>
  );
}

/** 评审查看（P1-10 + R-13）：checks 列表 + 证据图（contact sheet / motion strip / key frames）。 */
function ReviewBlock({ review }: { review: NonNullable<ComponentVariant['review']> }) {
  const images = useMemo(() => imagesFromReview(review), [review]);
  return (
    <div data-testid={`review-${review.status}`} className="mt-1 space-y-1 rounded border border-border bg-muted/30 p-2">
      <p>
        自动评审：
        <span className={review.status === 'pass' ? 'text-emerald-700' : review.status === 'fail' ? 'text-red-700' : 'text-amber-700'}>
          {REVIEW_STATUS_LABEL[review.status] ?? review.status}
        </span>
        {review.visual ? (
          <span className={review.visual.decision === 'pass' ? 'text-emerald-700' : 'text-red-700'}>
            {' '}
            · 视觉评审：{review.visual.decision === 'pass' ? '通过' : '未通过'}
            {review.visual.note ? `（${review.visual.note}）` : ''}
          </span>
        ) : null}
      </p>
      <ul className="space-y-0.5">
        {review.checks.map((c) => (
          <li key={c.code} data-testid="review-check">
            {c.code} · {c.status}
            {c.message ? ` — ${c.message}` : ''}
            {c.ref ? `（${c.ref}）` : ''}
          </li>
        ))}
      </ul>
      <EvidenceGallery images={images} />
    </div>
  );
}

/**
 * 视觉评审面板（R-02/R-13）：编译产出 draft 后，作者在这里看证据、写结论、
 * 提交——这是变体成为 published 的唯一通道。自动评审为 WARN 时「通过」
 * 必须填写放行理由。
 */
function VariantReviewPanel({ variant, onReviewed }: { variant: ComponentVariant; onReviewed: (v: ComponentVariant) => void }) {
  const qc = useQueryClient();
  const id = variant.id ?? '';
  const noteId = useId();
  const overrideId = useId();
  const [note, setNote] = useState('');
  const [override, setOverride] = useState('');
  const evidence = useQuery({
    queryKey: ['component-evidence', id],
    queryFn: () => componentsApi.evidence(id),
    enabled: id.length > 0,
    retry: false,
  });
  const digest = evidence.data?.evidenceDigest ?? variant.review?.evidenceDigest ?? '';
  const automated = evidence.data?.reviewStatus ?? variant.review?.status ?? '';
  const images = evidence.data?.images ?? imagesFromReview(variant.review ?? { status: 'fail', checks: [] });
  const visualDecision = variant.review?.visual?.decision ?? '';
  // pre-gate 行（published 但没有视觉结论）仍可补评审——后端专门允许；
  // rejected 与已记录结论的 published 才是终态（T3-10）。
  const final = variant.status === 'rejected' || (variant.status === 'published' && visualDecision !== '');

  const submit = useMutation({
    mutationFn: (decision: 'pass' | 'fail') =>
      componentsApi.review(id, {
        decision,
        note: note.trim(),
        evidenceDigest: digest,
        ...(decision === 'pass' && automated === 'warn' ? { overrideReason: override.trim() } : {}),
      }),
    onSuccess: (v) => {
      onReviewed(v);
      void qc.invalidateQueries({ queryKey: ['components'] });
    },
  });
  const refresh = useMutation({
    mutationFn: () => componentsApi.refreshEvidence(id),
    onSuccess: (v) => {
      onReviewed(v);
      void qc.invalidateQueries({ queryKey: ['component-evidence', id] });
    },
  });

  if (final) {
    return (
      <p data-testid="review-final" className="text-xs">
        结论已记录：
        <span className={variant.status === 'published' ? 'text-emerald-700' : 'text-red-700'}>{variant.status}</span>
        {variant.reviewOverrideReason ? ` · 放行理由：${variant.reviewOverrideReason}` : ''}
      </p>
    );
  }
  return (
    <div data-testid="variant-review-panel" className="space-y-2 rounded border border-border p-2">
      <EvidenceGallery images={images} testId="evidence-gallery" />
      {id && evidence.isError ? <p className="text-xs text-amber-700">证据暂不可读（{errText(evidence.error)}）；仍可凭已有的评审记录提交结论。</p> : null}
      <div className="space-y-1">
        <Label htmlFor={noteId}>评审说明</Label>
        <Textarea id={noteId} rows={2} value={note} onChange={(e) => setNote(e.target.value)} placeholder="看到了什么：排版、裁切、文字可读性、动画首末帧…" />
      </div>
      {automated === 'warn' ? (
        <div className="space-y-1">
          <Label htmlFor={overrideId}>放行理由（自动评审为警告时必填）</Label>
          <Input id={overrideId} value={override} onChange={(e) => setOverride(e.target.value)} placeholder="例如：警告来自装饰性空帧，已人工确认" />
        </div>
      ) : null}
      <div className="flex flex-wrap gap-2">
        <Button
          size="sm"
          disabled={!id || submit.isPending || (automated === 'warn' && !override.trim())}
          onClick={() => submit.mutate('pass')}
        >
          {submit.isPending ? '提交中…' : variant.status === 'published' ? '记录视觉结论（补评审）' : '通过并发布'}
        </Button>
        <Button size="sm" variant="outline" disabled={!id || submit.isPending} onClick={() => submit.mutate('fail')}>
          不通过
        </Button>
        <Button size="sm" variant="outline" disabled={!id || refresh.isPending} onClick={() => refresh.mutate()}>
          {refresh.isPending ? '重采中…' : '重新采集证据'}
        </Button>
      </div>
      {submit.isError ? <p className="text-xs text-red-700">{errText(submit.error)}</p> : null}
      <p className="text-[11px] text-muted-foreground">编译只产出草稿；发布只发生在这里，且结论绑定当前证据摘要。</p>
    </div>
  );
}

/** 编译/导入结果里的一行变体：hash + 状态 + 评审 + 视觉评审入口。 */
function VariantRow({ variant, onReviewed }: { variant: ComponentVariant; onReviewed?: (v: ComponentVariant) => void }) {
  return (
    <div data-testid={`variant-row-${variant.variantHash}`} className="space-y-1 rounded border border-border p-2 text-xs">
      <p className="font-mono">
        {variant.variantHash} · {variant.status} · {variant.artifactKind}
        {variant.style?.name ? ` · ${variant.style.name}` : ''}
      </p>
      {variant.review ? <ReviewBlock review={variant.review} /> : <p className="text-muted-foreground">无评审记录（born draft）</p>}
      {onReviewed ? <VariantReviewPanel variant={variant} onReviewed={onReviewed} /> : null}
    </div>
  );
}

// ---------------------------------------------------------------------------
// 表单小件
// ---------------------------------------------------------------------------

function NumberField({ label, value, onChange, min, step }: { label: string; value: unknown; onChange: (n: number | undefined) => void; min?: number; step?: number }) {
  const id = useId();
  const text = value === undefined || value === null ? '' : String(value);
  return (
    <div className="space-y-1">
      <Label htmlFor={id}>{label}</Label>
      <Input
        id={id}
        type="number"
        min={min}
        step={step}
        value={text}
        onChange={(e) => {
          const raw = e.target.value.trim();
          if (raw === '') return onChange(undefined);
          const n = Number(raw);
          onChange(Number.isFinite(n) ? n : undefined);
        }}
      />
    </div>
  );
}

function TextField({ label, value, onChange, placeholder }: { label: string; value: unknown; onChange: (s: string) => void; placeholder?: string }) {
  const id = useId();
  return (
    <div className="space-y-1">
      <Label htmlFor={id}>{label}</Label>
      <Input id={id} value={typeof value === 'string' ? value : value === undefined || value === null ? '' : String(value)} placeholder={placeholder} onChange={(e) => onChange(e.target.value)} />
    </div>
  );
}

/**
 * 对象 / 结构化数组输入的 JSON 编辑器（T3-10）：原生 `card` 是 object，
 * 数组项也可能是 object——表单必须能构造真实值，不能把它们当字符串。
 * 合法 JSON 立即写回表单状态；不合法只提示、不覆盖已有值。
 */
function JsonField({ label, value, onChange, testId }: { label: string; value: unknown; onChange: (v: unknown) => void; testId?: string }) {
  const id = useId();
  const [text, setText] = useState(value === undefined ? '' : JSON.stringify(value, null, 2));
  const [error, setError] = useState('');
  return (
    <div className="space-y-1">
      <Label htmlFor={id}>{label}</Label>
      <Textarea
        id={id}
        rows={4}
        className="font-mono text-xs"
        data-testid={testId}
        value={text}
        onChange={(e) => {
          const t = e.target.value;
          setText(t);
          if (!t.trim()) {
            setError('');
            onChange(undefined);
            return;
          }
          try {
            onChange(JSON.parse(t));
            setError('');
          } catch {
            setError('JSON 不合法（尚未写入表单）');
          }
        }}
      />
      {error ? <p className="text-[11px] text-red-700">{error}</p> : null}
    </div>
  );
}

function SelectField({ label, value, onChange, options }: { label: string; value: string; onChange: (s: string) => void; options: { value: string; label: string }[] }) {
  const id = useId();
  return (
    <div className="space-y-1">
      <Label htmlFor={id}>{label}</Label>
      <select
        id={id}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        className="h-9 w-full rounded border border-border bg-background px-2 text-sm"
      >
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
    </div>
  );
}

// ---------------------------------------------------------------------------
// SceneSpec 分区编辑器（R-13）
// ---------------------------------------------------------------------------

const ELEMENT_TYPES = ['text', 'image', 'shape', 'node'].map((t) => ({ value: t, label: t }));
const ROLES = ['', 'title', 'body', 'label', 'data', 'background', 'accent', 'muted', 'decoration'].map((r) => ({ value: r, label: r || '（无）' }));
const PLACEMENT_MODES = [{ value: '', label: 'absolute（手填 x/y）' }, { value: 'two-column', label: 'two-column（左右交替）' }];

/**
 * 四个分区表单 + JSON 文本域，全部写同一个文档对象：表单改 → 文档改 →
 * JSON 文本重排；JSON 文本改 → 能解析就重建文档。plan 提交的永远是 JSON
 * 文本（作者最后一眼看到的东西）。
 */
function SceneSpecEditor({ doc, text, onDoc, onText, catalogVariants }: {
  doc: SceneSpecEditorDoc;
  text: string;
  onDoc: (next: SceneSpecEditorDoc) => void;
  onText: (next: string) => void;
  /** 目录里「已发布且过视觉评审」的变体：嵌入不再靠手抄变体 ID。 */
  catalogVariants: { value: string; label: string }[];
}) {
  const jsonId = useId();
  const apply = (next: SceneSpecEditorDoc) => {
    onDoc(next);
    onText(JSON.stringify(next, null, 2));
  };
  const upd = (path: string[], value: unknown) => apply(writePath(doc, path, value) as SceneSpecEditorDoc);
  const meta = doc.meta ?? { fps: 30, width: 1080, height: 1920, durationSec: 5 };
  const style = (doc.style ?? {}) as Record<string, Record<string, unknown>>;
  return (
    <div className="space-y-3" data-testid="scene-spec-editor">
      {/* —— 内容 —— */}
      <fieldset className="space-y-2 rounded border border-border p-2">
        <legend className="px-1 text-sm font-medium">内容</legend>
        <div className="grid gap-2 sm:grid-cols-4">
          <NumberField label="画布 FPS" value={meta.fps} onChange={(n) => n !== undefined && upd(['meta', 'fps'], n)} min={1} />
          <NumberField label="画布宽" value={meta.width} onChange={(n) => n !== undefined && upd(['meta', 'width'], n)} min={1} />
          <NumberField label="画布高" value={meta.height} onChange={(n) => n !== undefined && upd(['meta', 'height'], n)} min={1} />
          <NumberField label="时长（秒）" value={meta.durationSec} onChange={(n) => n !== undefined && upd(['meta', 'durationSec'], n)} min={0.1} step={0.1} />
        </div>
        <TextField label="剧本" value={doc.script ?? ''} onChange={(s) => upd(['script'], s)} placeholder="一句话讲清这段视频" />
        <div className="space-y-2">
          {(doc.elements ?? []).map((el, i) => (
            <div key={i} className="space-y-2 rounded border border-border/70 p-2" data-testid={`spec-element-${i}`}>
              <div className="grid gap-2 sm:grid-cols-4">
                <TextField label="元素 ID" value={el.id} onChange={(s) => upd(['elements', String(i), 'id'], s)} />
                <SelectField label="类型" value={el.type} onChange={(s) => upd(['elements', String(i), 'type'], s)} options={ELEMENT_TYPES} />
                <SelectField label="角色（决定继承哪些风格 token）" value={el.role ?? ''} onChange={(s) => upd(['elements', String(i), 'role'], s || undefined)} options={ROLES} />
                <TextField label="文字" value={el.content?.text} onChange={(s) => upd(['elements', String(i), 'content', 'text'], s || undefined)} placeholder="文本元素的内容" />
              </div>
              <div className="grid gap-2 sm:grid-cols-4">
                <TextField label="图片 / 素材键" value={el.content?.src} onChange={(s) => upd(['elements', String(i), 'content', 'src'], s || undefined)} placeholder="video/<ws>/assets/…" />
                <TextField label="颜色（留空 = 继承风格）" value={el.content?.color} onChange={(s) => upd(['elements', String(i), 'content', 'color'], s || undefined)} placeholder="#RRGGBB" />
                <NumberField label="字号" value={el.content?.fontSize} onChange={(n) => upd(['elements', String(i), 'content', 'fontSize'], n)} min={1} />
                <TextField label="显示窗口（帧，起-止）" value={el.startFrame !== undefined || el.endFrame !== undefined ? `${el.startFrame ?? ''}-${el.endFrame ?? ''}` : ''} onChange={(s) => {
                  const [a, b] = s.split('-');
                  const start = a?.trim() ? Number(a) : undefined;
                  const end = b?.trim() ? Number(b) : undefined;
                  apply(writePath(writePath(doc, ['elements', String(i), 'startFrame'], start), ['elements', String(i), 'endFrame'], end));
                }} placeholder="30-90" />
              </div>
              <Button size="sm" variant="outline" onClick={() => upd(['elements'], (doc.elements ?? []).filter((_, j) => j !== i))}>
                删除元素
              </Button>
            </div>
          ))}
          <div className="flex gap-2">
            <Button size="sm" variant="outline" onClick={() => upd(['elements'], [...(doc.elements ?? []), { id: `el-${(doc.elements ?? []).length + 1}`, type: 'text', role: 'title', content: { text: '新元素' }, placement: { x: 96, y: 400, w: 888, h: 160, z: 5 } }])}>
              添加元素
            </Button>
          </div>
        </div>
        <div className="space-y-2">
          <p className="text-xs font-medium">组件嵌入</p>
          {(doc.components ?? []).map((c, i) => (
            <div key={i} className="grid gap-2 sm:grid-cols-6" data-testid={`spec-component-${i}`}>
              <TextField label="嵌入 ID" value={c.id} onChange={(s) => upd(['components', String(i), 'id'], s)} />
              <SelectField
                label="从目录选择变体"
                value={c.variantId ?? ''}
                onChange={(s) => upd(['components', String(i), 'variantId'], s || undefined)}
                options={[{ value: '', label: '（手填变体 ID）' }, ...catalogVariants]}
              />
              <TextField label="变体 ID（已发布且过视觉评审）" value={c.variantId} onChange={(s) => upd(['components', String(i), 'variantId'], s || undefined)} />
              <NumberField label="出现帧" value={c.atFrame} onChange={(n) => upd(['components', String(i), 'atFrame'], n)} min={0} />
              <SelectField label="落位方式" value={c.placement?.mode ?? ''} onChange={(s) => upd(['components', String(i), 'placement'], s ? { mode: s, x: c.x, y: c.y } : undefined)} options={PLACEMENT_MODES} />
              <Button size="sm" variant="outline" onClick={() => upd(['components'], (doc.components ?? []).filter((_, j) => j !== i))}>
                删除
              </Button>
            </div>
          ))}
          <Button size="sm" variant="outline" onClick={() => upd(['components'], [...(doc.components ?? []), { id: `comp-${(doc.components ?? []).length + 1}`, x: 60, y: 700, z: 2, atFrame: 0 }])}>
            添加组件嵌入
          </Button>
        </div>
      </fieldset>

      {/* —— 布局（元素的几何） —— */}
      <fieldset className="space-y-2 rounded border border-border p-2">
        <legend className="px-1 text-sm font-medium">布局</legend>
        {(doc.elements ?? []).length === 0 ? <p className="text-xs text-muted-foreground">先在「内容」里添加元素。</p> : null}
        {(doc.elements ?? []).map((el, i) => (
          <div key={`placement-${el.id || i}`} className="grid gap-2 sm:grid-cols-6" data-testid={`spec-placement-${i}`}>
            <SelectField label={`布局模式 · ${el.id}`} value={el.placement?.mode ?? ''} onChange={(s) => upd(['elements', String(i), 'placement', 'mode'], s || undefined)} options={PLACEMENT_MODES} />
            <NumberField label="x" value={el.placement?.x} onChange={(n) => n !== undefined && upd(['elements', String(i), 'placement', 'x'], n)} />
            <NumberField label="y" value={el.placement?.y} onChange={(n) => n !== undefined && upd(['elements', String(i), 'placement', 'y'], n)} />
            <NumberField label="宽" value={el.placement?.w} onChange={(n) => n !== undefined && upd(['elements', String(i), 'placement', 'w'], n)} />
            <NumberField label="高" value={el.placement?.h} onChange={(n) => n !== undefined && upd(['elements', String(i), 'placement', 'h'], n)} />
            <NumberField label="层" value={el.placement?.z} onChange={(n) => n !== undefined && upd(['elements', String(i), 'placement', 'z'], n)} />
          </div>
        ))}
        <div className="grid gap-2 sm:grid-cols-4">
          <NumberField label="安全边距（版式计算须留在带内）" value={readPath(doc, ['style', 'layout', 'safeMargin'])} onChange={(n) => upd(['style', 'layout', 'safeMargin'], n)} min={0} />
        </div>
        {(doc.components ?? []).map((c, i) => (
          <div key={`cpos-${c.id || i}`} className="grid gap-2 sm:grid-cols-4">
            <NumberField label={`组件 x · ${c.id}`} value={c.x} onChange={(n) => n !== undefined && upd(['components', String(i), 'x'], n)} />
            <NumberField label={`组件 y · ${c.id}`} value={c.y} onChange={(n) => n !== undefined && upd(['components', String(i), 'y'], n)} />
            <NumberField label="组件层" value={c.z} onChange={(n) => n !== undefined && upd(['components', String(i), 'z'], n)} />
          </div>
        ))}
      </fieldset>

      {/* —— 风格 —— */}
      <fieldset className="space-y-2 rounded border border-border p-2">
        <legend className="px-1 text-sm font-medium">风格</legend>
        <div className="grid gap-2 sm:grid-cols-4">
          <TextField label="风格名（原生卡 = 主题键 ink/midnight）" value={readPath(doc, ['style', 'name'])} onChange={(s) => upd(['style', 'name'], s || undefined)} placeholder="midnight" />
          <TextField label="背景色" value={style.visual?.background} onChange={(s) => upd(['style', 'visual', 'background'], s || undefined)} placeholder="#0B1020" />
          <TextField label="文字色" value={style.visual?.text} onChange={(s) => upd(['style', 'visual', 'text'], s || undefined)} />
          <TextField label="强调色" value={style.visual?.accent} onChange={(s) => upd(['style', 'visual', 'accent'], s || undefined)} />
          <TextField label="次要文字色" value={style.visual?.muted} onChange={(s) => upd(['style', 'visual', 'muted'], s || undefined)} />
          <TextField label="表面色" value={style.visual?.surface} onChange={(s) => upd(['style', 'visual', 'surface'], s || undefined)} />
          <TextField label="描边色" value={style.visual?.stroke} onChange={(s) => upd(['style', 'visual', 'stroke'], s || undefined)} />
          <NumberField label="字号缩放" value={style.typography?.scale} onChange={(n) => upd(['style', 'typography', 'scale'], n)} min={0.1} step={0.1} />
          <NumberField label="间距" value={style.layout?.gap} onChange={(n) => upd(['style', 'layout', 'gap'], n)} min={0} />
        </div>
      </fieldset>

      {/* —— 动效 —— */}
      <fieldset className="space-y-2 rounded border border-border p-2">
        <legend className="px-1 text-sm font-medium">动效</legend>
        <div className="grid gap-2 sm:grid-cols-4">
          <TextField label="入场（如 fadeIn / popIn）" value={style.motion?.enter} onChange={(s) => upd(['style', 'motion', 'enter'], s || undefined)} />
          <TextField label="出场（如 fadeOut）" value={style.motion?.exit} onChange={(s) => upd(['style', 'motion', 'exit'], s || undefined)} />
          <TextField label="缓动" value={style.motion?.easing} onChange={(s) => upd(['style', 'motion', 'easing'], s || undefined)} placeholder="power2.out" />
          <NumberField label="时长（帧）" value={style.motion?.durationFrames} onChange={(n) => upd(['style', 'motion', 'durationFrames'], n)} min={0} />
        </div>
        <p className="text-[11px] text-muted-foreground">
          逐元素动效在 JSON 里编辑（elements[i].motion）；入场/出场配方会按已注册的动效表展开，未注册的名字在重编译时报错。
        </p>
      </fieldset>

      {/* —— JSON（双向同步） —— */}
      <div className="space-y-1">
        <Label htmlFor={jsonId}>SceneSpec JSON</Label>
        <Textarea
          id={jsonId}
          rows={8}
          value={text}
          onChange={(e) => {
            onText(e.target.value);
            const parsed = parseSceneSpec(e.target.value);
            if (parsed) onDoc(parsed);
          }}
          placeholder='{"schemaVersion":1,"meta":{…},"elements":[…]}'
          className="font-mono text-xs"
        />
        <p className="text-[11px] text-muted-foreground">与上方四个分区双向同步：表单改了 JSON 立即重排；粘贴合法 JSON 表单立即重建。</p>
      </div>
    </div>
  );
}

// ---------------------------------------------------------------------------
// 页面
// ---------------------------------------------------------------------------

export function VideoComponentsPage() {
  const qc = useQueryClient();
  const catalog = useQuery({ queryKey: ['components'], queryFn: () => componentsApi.list() });
  const [projectInput, setProjectInput] = useState('');
  const [elementInput, setElementInput] = useState('');
  const [variantInput, setVariantInput] = useState('');
  const [versionInput, setVersionInput] = useState('');
  const [restoreMode, setRestoreMode] = useState(false);
  const [notice, setNotice] = useState<{ ok: boolean; text: string } | null>(null);

  // 源状态初始化（P1-10）：项目 ID 就绪即读详情，当前三态 + spec 哈希直接
  // 展示（handleGet 现返回 source_status/source_hash/has_spec）。404（尚未
  // 存在的 id）不提示——那只是还没保存的项目。
  const projectState = useQuery({
    queryKey: ['video', 'project-source-state', projectInput],
    queryFn: () => videoApi.getProject(projectInput),
    enabled: projectInput.trim().length > 0,
    retry: false,
    staleTime: 10_000,
  });
  /** 乐观锁版本（R-13）：显式填了的优先，否则用页面已加载的项目版本。 */
  const effectiveVersion = (): number | undefined => {
    const explicit = Number(versionInput);
    if (versionInput.trim() && Number.isFinite(explicit) && explicit > 0) return explicit;
    const loaded = projectState.data?.version;
    return typeof loaded === 'number' && loaded > 0 ? loaded : undefined;
  };

  // —— 替换 / 恢复 ——
  const replace = useMutation({
    mutationFn: () => componentsApi.replace(projectInput, elementInput, variantInput, effectiveVersion(), restoreMode || undefined),
    onSuccess: (res) => {
      setNotice({
        ok: true,
        text: res.restored
          ? `已恢复旧变体（审计 video.component.restored，项目版本 ${res.version}）`
          : `组件已替换（项目版本 ${res.version}）`,
      });
      void qc.invalidateQueries({ queryKey: ['components'] });
      void qc.invalidateQueries({ queryKey: ['video', 'project-source-state', projectInput] });
    },
    onError: (e) => setNotice({ ok: false, text: errText(e) }),
  });

  // —— 编译（schema 驱动表单 + Source/Style JSON + viewport/fps → born draft） ——
  const [sourceText, setSourceText] = useState('');
  const [styleText, setStyleText] = useState('');
  const [viewportW, setViewportW] = useState('1080');
  const [viewportH, setViewportH] = useState('1920');
  const [fpsInput, setFpsInput] = useState('30');
  const [defRef, setDefRef] = useState('');
  const [inputs, setInputs] = useState<Record<string, unknown>>({});
  // inputsRef is the WRITE-THROUGH truth: both the form and the Source JSON
  // textarea update it, so an edit never merges into a stale copy (T3-10).
  const inputsRef = useRef<Record<string, unknown>>({});
  // Bumped when the value set changes from OUTSIDE the form (picked
  // definition, pasted Source) so JSON sub-editors remount with fresh text.
  const [formRevision, setFormRevision] = useState(0);
  const [compiled, setCompiled] = useState<ComponentVariant | null>(null);
  const entries = catalog.data?.items ?? [];
  // 目录里可嵌入的变体（已发布且过视觉评审 = available）：嵌入表单直接选，
  // 不再手抄变体 ID（T3-10）。
  const catalogVariantOptions = useMemo(
    () => entries.flatMap((e) => e.variants
      .filter((v) => v.variantId && v.available)
      .map((v) => ({
        value: v.variantId as string,
        label: `${e.definition.ref} · ${v.style} · ${v.viewport.width}×${v.viewport.height} · ${v.variantHash.slice(0, 8)}`,
      }))),
    [entries],
  );
  const selectedDef = entries.find((e) => e.definition.ref === defRef);
  const schema = useMemo(() => inputProperties(selectedDef?.definition.inputSchema), [selectedDef]);

  const newSource = (ref: string, kind: string, nextInputs: Record<string, unknown>) =>
    JSON.stringify({ definitionRef: ref, kind, inputs: nextInputs, context: { algorithmSetVersion: 'studio-default@4', seed: 42, assets: {}, measurements: {} } }, null, 2);

  const pickDefinition = (ref: string) => {
    setDefRef(ref);
    const entry = entries.find((e) => e.definition.ref === ref);
    if (!entry) return;
    const { properties } = inputProperties(entry.definition.inputSchema);
    const next: Record<string, unknown> = {};
    for (const [key, prop] of Object.entries(properties)) {
      if (prop.default !== undefined) next[key] = prop.default;
      else if (prop.type === 'boolean') next[key] = false;
      else if (prop.type === 'number' || prop.type === 'integer') next[key] = 0;
      else if (prop.type === 'array') next[key] = [];
      else if (prop.type === 'object') next[key] = {};
      else next[key] = '';
    }
    inputsRef.current = next;
    setInputs(next);
    setSourceText(newSource(ref, entry.definition.kind, next));
    setFormRevision((r) => r + 1);
    const first = entry.variants[0];
    if (first) {
      setStyleText(JSON.stringify({ name: first.style, version: '1' }, null, 2));
      setViewportW(String(first.viewport.width));
      setViewportH(String(first.viewport.height));
      setFpsInput(String(first.fps));
    }
  };
  const setInput = (key: string, value: unknown) => {
    const next = { ...inputsRef.current, [key]: value };
    inputsRef.current = next;
    setInputs(next);
    if (selectedDef) setSourceText(newSource(selectedDef.definition.ref, selectedDef.definition.kind, next));
  };
  // Pasting a Source document rebuilds the form from ITS inputs — the two
  // states are one truth, never a stale copy (T3-10).
  const onSourceChange = (text: string) => {
    setSourceText(text);
    const parsed = parseJSONInput(text, 'Source JSON');
    if (!parsed.ok || typeof parsed.value !== 'object' || parsed.value === null) return;
    const maybe = (parsed.value as Record<string, unknown>).inputs;
    if (typeof maybe !== 'object' || maybe === null || Array.isArray(maybe)) return;
    const next = maybe as Record<string, unknown>;
    inputsRef.current = next;
    setInputs(next);
    setFormRevision((r) => r + 1);
  };
  const pickStyle = (name: string) => {
    const parsed = parseJSONInput(styleText, 'Style JSON');
    const base = parsed.ok && typeof parsed.value === 'object' && parsed.value !== null ? (parsed.value as Record<string, unknown>) : {};
    setStyleText(JSON.stringify({ ...base, name, version: '1' }, null, 2));
  };

  const compile = useMutation({
    mutationFn: () => {
      const source = parseJSONInput(sourceText, 'Source JSON');
      if (!source.ok) return Promise.reject(new Error(source.message));
      const style = parseJSONInput(styleText, 'Style JSON');
      if (!style.ok) return Promise.reject(new Error(style.message));
      return componentsApi.compile({
        source: source.value as never,
        style: style.value as never,
        viewport: { width: Number(viewportW) || 0, height: Number(viewportH) || 0 },
        fps: Number(fpsInput) || 0,
      });
    },
    onSuccess: (variant) => {
      setCompiled(variant);
      setNotice({ ok: true, text: `编译完成（variantHash ${variant.variantHash}，状态 ${variant.status}）——草稿需视觉评审后才发布` });
    },
    onError: (e) => setNotice({ ok: false, text: errText(e) }),
  });

  // —— 单包导出（下载 + 页面预览） ——
  const [exportVariantId, setExportVariantId] = useState('');
  const [exported, setExported] = useState<ComponentBundle | null>(null);
  const exportBundle = useMutation({
    mutationFn: () => componentsApi.exportBundle(exportVariantId.trim()),
    onSuccess: (bundle) => {
      setExported(bundle);
      downloadJSON(`component-${exportVariantId.trim()}.json`, bundle);
      setNotice({ ok: true, text: `单包已导出（bundleVersion ${bundle.bundleVersion}，${bundle.variants.length} 个变体）` });
    },
    onError: (e) => setNotice({ ok: false, text: errText(e) }),
  });

  // —— 单包导入（文件选择 / 粘贴 JSON） ——
  const [importText, setImportText] = useState('');
  const [imported, setImported] = useState<ImportResult | null>(null);
  const importBundle = useMutation({
    mutationFn: () => {
      const bundle = parseJSONInput(importText, '单包 JSON');
      if (!bundle.ok) return Promise.reject(new Error(bundle.message));
      return componentsApi.importBundle(bundle.value as never);
    },
    onSuccess: (result) => {
      setImported(result);
      setNotice({ ok: true, text: `导入完成（source ${result.source.definitionRef}，${result.variants.length} 个变体）` });
      void qc.invalidateQueries({ queryKey: ['components'] });
    },
    onError: (e) => setNotice({ ok: false, text: errText(e) }),
  });
  const onImportFile = async (file: File) => {
    try {
      setImportText(await file.text());
      setNotice({ ok: true, text: `已读取文件 ${file.name}，确认内容后点击导入` });
    } catch {
      setNotice({ ok: false, text: '文件读取失败，请改用粘贴 JSON' });
    }
  };

  // —— SceneSpec 重编译（plan）：custom 冲突走 notice 的 AdoptIR 门禁 ——
  const [specDoc, setSpecDoc] = useState<SceneSpecEditorDoc>(() => emptySceneSpec());
  const [specText, setSpecText] = useState('');
  const plan = useMutation({
    mutationFn: () => {
      const scene = parseJSONInput(specText, 'SceneSpec JSON');
      if (!scene.ok) return Promise.reject(new Error(scene.message));
      return componentsApi.plan(projectInput, scene.value, effectiveVersion());
    },
    onSuccess: (res) => {
      setNotice({ ok: true, text: `已按 SceneSpec 重编译（source_status=${res.source_status}）` });
      void qc.invalidateQueries({ queryKey: ['video', 'project-source-state', projectInput] });
    },
    onError: (e) => setNotice({ ok: false, text: errText(e) }),
  });

  const adopt = useMutation({
    mutationFn: () => componentsApi.adopt(projectInput, effectiveVersion()),
    onSuccess: () => {
      setNotice({ ok: true, text: '已采纳当前 IR 为新的 SceneSpec（source_status=synced）' });
      void qc.invalidateQueries({ queryKey: ['video', 'project-source-state', projectInput] });
    },
    onError: (e) => setNotice({ ok: false, text: errText(e) }),
  });

  const customBlock = notice && !notice.ok && notice.text.includes('专家模式');
  const stateHint = projectState.data;

  return (
    <div className="mx-auto w-full max-w-5xl space-y-6 p-6" data-testid="components-page">
      <header>
        <h1 className="text-2xl font-semibold">组件工作流</h1>
        <p className="text-muted-foreground mt-1 text-sm">
          统一目录（native / node / free-scene）· 编译产出草稿，视觉评审才发布 · raw IR 是专家逃生门
        </p>
      </header>

      {notice && (
        <div
          role="status"
          className={
            notice.ok
              ? 'rounded border border-emerald-300 bg-emerald-50 px-4 py-2 text-sm text-emerald-800'
              : 'rounded border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-800'
          }
        >
          {notice.text}
          {customBlock && (
            <Button
              size="sm"
              className="ml-3"
              disabled={adopt.isPending || !projectInput}
              onClick={() => adopt.mutate()}
            >
              采用当前 IR（AdoptIR）
            </Button>
          )}
        </div>
      )}

      {/* —— 替换 / 恢复 —— */}
      <Card>
        <CardHeader>
          <CardTitle className="text-base">替换 / 恢复嵌入组件</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-2">
          <div className="space-y-1">
            <Label htmlFor="project-id">项目 ID</Label>
            <Input id="project-id" value={projectInput} onChange={(e) => setProjectInput(e.target.value)} placeholder="00000000-…" />
          </div>
          <div className="space-y-1">
            <Label htmlFor="element-id">元素 ID（node 元素）</Label>
            <Input id="element-id" value={elementInput} onChange={(e) => setElementInput(e.target.value)} placeholder="hero" />
          </div>
          <div className="space-y-1">
            <Label htmlFor="variant-id">目标变体 ID（published）</Label>
            <Input id="variant-id" value={variantInput} onChange={(e) => setVariantInput(e.target.value)} />
          </div>
          <div className="space-y-1">
            <Label htmlFor="expected-version">乐观锁版本（留空 = 用页面已加载的项目版本）</Label>
            <Input id="expected-version" type="number" min={1} placeholder="留空 = 自动" value={versionInput} onChange={(e) => setVersionInput(e.target.value)} />
          </div>
          <label htmlFor="restore-toggle" className="flex items-center gap-2 text-sm text-muted-foreground sm:col-span-2">
            <input
              id="restore-toggle"
              type="checkbox"
              checked={restoreMode}
              onChange={(e) => setRestoreMode(e.target.checked)}
              className="size-4 accent-[var(--primary,theme(colors.primary))]"
            />
            恢复旧变体（restore=true，审计记 video.component.restored）
          </label>
          <div className="flex gap-2 sm:col-span-2">
            <Button disabled={replace.isPending || !projectInput || !elementInput || !variantInput} onClick={() => replace.mutate()}>
              {replace.isPending ? (restoreMode ? '恢复中…' : '替换中…') : restoreMode ? '恢复旧变体' : '替换'}
            </Button>
          </div>
          {stateHint && (
            <p className="text-xs text-muted-foreground sm:col-span-2" data-testid="source-state-hint">
              当前源状态：
              <span data-testid="source-status-value">{SOURCE_STATUS_LABEL[stateHint.source_status ?? 'legacy']}</span>
              {stateHint.source_hash ? ` · spec 哈希 ${stateHint.source_hash.slice(0, 12)}` : ''}
              {typeof stateHint.version === 'number' ? ` · 项目版本 ${stateHint.version}` : ''}
              {stateHint.has_spec ? '' : '（无 SceneSpec；可在下方 SceneSpec 区提交或采用当前 IR）'}
            </p>
          )}
        </CardContent>
      </Card>

      {/* —— 编译 → 草稿 → 视觉评审 —— */}
      <Card>
        <CardHeader>
          <CardTitle className="text-base">编译变体（定义 → 输入表单 → 草稿 → 视觉评审）</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-2">
          <SelectField
            label="组件定义"
            value={defRef}
            onChange={pickDefinition}
            options={[{ value: '', label: '（手填 Source JSON）' }, ...entries.map((e) => ({ value: e.definition.ref, label: `${e.definition.ref} · ${e.definition.kind}` }))]}
          />
          <SelectField
            label="风格"
            value=""
            onChange={pickStyle}
            options={[{ value: '', label: selectedDef?.variants.length ? '（选择目录里已编译过的风格）' : '（先选定义）' }, ...(selectedDef ? Array.from(new Set(selectedDef.variants.map((v) => v.style))).map((s) => ({ value: s, label: s })) : [])]}
          />
          {selectedDef && Object.keys(schema.properties).length > 0 ? (
            <div className="space-y-2 sm:col-span-2" data-testid="schema-form">
              <p className="text-xs text-muted-foreground">输入（按 {defRef} 的 schema 生成；带 * 的必填）</p>
              <div className="grid gap-2 sm:grid-cols-2">
                {Object.entries(schema.properties).map(([key, prop]) => {
                  const structuredObject = prop.type === 'object'
                    || (prop.type === 'array' && (prop.items?.type === 'object' || prop.items?.type === 'array'));
                  const scalarItem = prop.items?.type ?? 'string';
                  return (
                  <div key={key} className="space-y-1">
                    <Label htmlFor={`schema-${key}`}>
                      {prop.title ?? key}
                      {schema.required.includes(key) ? ' *' : ''}
                    </Label>
                    {structuredObject ? (
                      // 原生 card / 对象数组：JSON 编辑器写回真实结构，绝不当字符串。
                      <JsonField
                        key={`${key}-${formRevision}`}
                        label=""
                        testId={`schema-json-${key}`}
                        value={inputs[key]}
                        onChange={(v) => setInput(key, v)}
                      />
                    ) : prop.type === 'boolean' ? (
                      <input
                        id={`schema-${key}`}
                        type="checkbox"
                        className="size-4 accent-[var(--primary,theme(colors.primary))]"
                        checked={Boolean(inputs[key])}
                        onChange={(e) => setInput(key, e.target.checked)}
                      />
                    ) : prop.enum && prop.enum.length > 0 ? (
                      <select
                        id={`schema-${key}`}
                        className="h-9 w-full rounded border border-border bg-background px-2 text-sm"
                        value={String(inputs[key] ?? '')}
                        onChange={(e) => setInput(key, e.target.value)}
                      >
                        {prop.enum.map((v) => (
                          <option key={String(v)} value={String(v)}>
                            {String(v)}
                          </option>
                        ))}
                      </select>
                    ) : prop.type === 'array' ? (
                      <Textarea
                        id={`schema-${key}`}
                        rows={2}
                        value={Array.isArray(inputs[key]) ? (inputs[key] as unknown[]).map((v) => String(v)).join('\n') : ''}
                        onChange={(e) => {
                          const lines = e.target.value.split('\n').filter((line) => line.trim().length > 0);
                          // 数组项类型按 schema 构造：数值数组必须是 number（bar-chart/sparkline 的 values）。
                          if (scalarItem === 'number' || scalarItem === 'integer') {
                            setInput(key, lines.map((line) => Number(line)).filter((n) => Number.isFinite(n)));
                          } else if (scalarItem === 'boolean') {
                            setInput(key, lines.map((line) => line.trim().toLowerCase() === 'true'));
                          } else {
                            setInput(key, lines);
                          }
                        }}
                        placeholder={scalarItem === 'number' || scalarItem === 'integer' ? '每行一个数字' : '每行一项'}
                      />
                    ) : prop.type === 'number' || prop.type === 'integer' ? (
                      <Input
                        id={`schema-${key}`}
                        type="number"
                        value={String(inputs[key] ?? '')}
                        onChange={(e) => setInput(key, e.target.value.trim() === '' ? '' : Number(e.target.value))}
                      />
                    ) : (
                      <Input id={`schema-${key}`} value={String(inputs[key] ?? '')} onChange={(e) => setInput(key, e.target.value)} />
                    )}
                  </div>
                  );
                })}
              </div>
            </div>
          ) : selectedDef ? (
            <p className="text-xs text-muted-foreground sm:col-span-2">该定义未声明输入 schema——请直接编辑 Source JSON。</p>
          ) : null}
          <div className="space-y-1">
            <Label htmlFor="compile-source">Source JSON</Label>
            <Textarea id="compile-source" rows={5} value={sourceText} onChange={(e) => onSourceChange(e.target.value)} placeholder='{"definitionRef":"hero-title@1","kind":"node","inputs":{}}' className="font-mono text-xs" />
          </div>
          <div className="space-y-1">
            <Label htmlFor="compile-style">Style JSON</Label>
            <Textarea id="compile-style" rows={5} value={styleText} onChange={(e) => setStyleText(e.target.value)} placeholder='{"name":"midnight@1", …}' className="font-mono text-xs" />
          </div>
          <div className="grid grid-cols-3 gap-2 sm:col-span-2">
            <div className="space-y-1">
              <Label htmlFor="viewport-w">视口宽</Label>
              <Input id="viewport-w" type="number" min={1} value={viewportW} onChange={(e) => setViewportW(e.target.value)} />
            </div>
            <div className="space-y-1">
              <Label htmlFor="viewport-h">视口高</Label>
              <Input id="viewport-h" type="number" min={1} value={viewportH} onChange={(e) => setViewportH(e.target.value)} />
            </div>
            <div className="space-y-1">
              <Label htmlFor="compile-fps">FPS</Label>
              <Input id="compile-fps" type="number" min={1} value={fpsInput} onChange={(e) => setFpsInput(e.target.value)} />
            </div>
          </div>
          <div className="sm:col-span-2">
            <Button disabled={compile.isPending} onClick={() => compile.mutate()}>
              {compile.isPending ? '编译中…' : '编译'}
            </Button>
            {compiled && (
              <div className="mt-2">
                <VariantRow variant={compiled} onReviewed={setCompiled} />
              </div>
            )}
          </div>
        </CardContent>
      </Card>

      {/* —— 单包导入 / 导出 —— */}
      <Card>
        <CardHeader>
          <CardTitle className="text-base">单包导入 / 导出</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-2">
          <div className="space-y-1">
            <Label htmlFor="export-variant">导出变体 ID</Label>
            <div className="flex gap-2">
              <Input id="export-variant" value={exportVariantId} onChange={(e) => setExportVariantId(e.target.value)} />
              <Button variant="outline" disabled={exportBundle.isPending || !exportVariantId.trim()} onClick={() => exportBundle.mutate()}>
                {exportBundle.isPending ? '导出中…' : '导出'}
              </Button>
            </div>
            {exported && (
              <pre data-testid="export-preview" className="max-h-40 overflow-auto rounded border border-border bg-muted/30 p-2 font-mono text-[11px]">
                {JSON.stringify(exported, null, 2)}
              </pre>
            )}
          </div>
          <div className="space-y-1">
            <Label htmlFor="import-bundle">导入单包 JSON（粘贴）</Label>
            <Textarea id="import-bundle" rows={4} value={importText} onChange={(e) => setImportText(e.target.value)} placeholder='{"bundleVersion":2,…}' className="font-mono text-xs" />
            <div className="flex gap-2">
              <input
                id="import-file"
                type="file"
                accept="application/json,.json"
                className="hidden"
                onChange={(e) => {
                  const f = e.target.files?.[0];
                  if (f) void onImportFile(f);
                  e.target.value = '';
                }}
              />
              <Button variant="outline" onClick={() => document.getElementById('import-file')?.click()}>
                选择文件
              </Button>
              <Button disabled={importBundle.isPending || !importText.trim()} onClick={() => importBundle.mutate()}>
                {importBundle.isPending ? '导入中…' : '导入'}
              </Button>
            </div>
            {imported && (
              <div className="space-y-1" data-testid="import-result">
                <p className="text-xs text-muted-foreground">
                  导入 source：{imported.source.definitionRef} · {imported.variants.length} 个变体
                </p>
                {imported.variants.map((v) => (
                  <VariantRow key={v.variantHash} variant={v} onReviewed={(next) => setImported({ ...imported, variants: imported.variants.map((x) => (x.variantHash === next.variantHash ? next : x)) })} />
                ))}
              </div>
            )}
          </div>
        </CardContent>
      </Card>

      {/* —— SceneSpec 作者真值（分区表单 + plan / adopt） —— */}
      <Card>
        <CardHeader>
          <CardTitle className="text-base">SceneSpec（内容 / 布局 / 风格 / 动效 → 重编译）</CardTitle>
        </CardHeader>
        <CardContent className="space-y-2">
          <SceneSpecEditor doc={specDoc} text={specText} onDoc={setSpecDoc} onText={setSpecText} catalogVariants={catalogVariantOptions} />
          <Button disabled={plan.isPending || !projectInput || !specText.trim()} onClick={() => plan.mutate()}>
            {plan.isPending ? '重编译中…' : '按 SceneSpec 重编译（plan）'}
          </Button>
          <p className="text-xs text-muted-foreground">
            提交自动带上页面已加载的项目版本（乐观锁）；custom 项目会收到 409：先「采用当前 IR（AdoptIR）」再重编译；legacy 项目首次 plan 直接进入 synced。
          </p>
        </CardContent>
      </Card>

      {/* —— 目录 —— */}
      <section className="space-y-3">
        <h2 className="text-lg font-medium">组件目录</h2>
        {catalog.isLoading && <p className="text-muted-foreground text-sm">目录加载中…</p>}
        {catalog.isError && <p className="text-sm text-red-700">{errText(catalog.error)}</p>}
        <div className="grid gap-3 md:grid-cols-2">
          {entries.map((entry) => (
            <CatalogCard key={entry.definition.ref} entry={entry} />
          ))}
        </div>
      </section>
    </div>
  );
}

function CatalogCard({ entry }: { entry: ComponentCatalogEntry }) {
  const styles = useMemo(
    () => Array.from(new Set(entry.variants.map((v) => v.style))).join(' / '),
    [entry.variants],
  );
  return (
    <Card data-testid={`catalog-${entry.definition.ref}`}>
      <CardHeader className="pb-2">
        <CardTitle className="flex items-center justify-between text-sm font-medium">
          <span>{entry.definition.ref}</span>
          <span
            className={
              entry.available
                ? 'rounded bg-emerald-100 px-2 py-0.5 text-xs text-emerald-800'
                : 'rounded bg-red-100 px-2 py-0.5 text-xs text-red-800'
            }
          >
            {entry.available ? '可用' : '不可用'}
          </span>
        </CardTitle>
      </CardHeader>
      <CardContent className="space-y-1 text-xs text-muted-foreground">
        <p>车道：{entry.definition.kind} · 能力：{entry.definition.capabilities.join('、') || '—'}</p>
        {styles && <p>风格：{styles}</p>}
        {!entry.available && entry.reason && <p className="text-red-700">{entry.reason}</p>}
        {entry.variants.slice(0, 3).map((v) => (
          <div key={v.variantHash}>
            <p>
              {v.viewport.width}×{v.viewport.height}@{v.fps}
              {v.reviewStatus ? ` · 自动评审 ${REVIEW_STATUS_LABEL[v.reviewStatus] ?? v.reviewStatus}` : ''}
              {v.visualReview ? ` · 视觉${v.visualReview === 'pass' ? '通过' : '未通过'}` : ' · 未做视觉评审'}
              {v.available ? '' : ` — ${v.reason ?? '不可用'}`}
            </p>
            {v.reviewOverrideReason ? (
              <p data-testid="override-reason" className="text-amber-800">
                已接受的警告：{v.reviewOverrideReason}
              </p>
            ) : null}
          </div>
        ))}
        {entry.variants.length > 3 && <p>…共 {entry.variants.length} 个变体</p>}
      </CardContent>
    </Card>
  );
}

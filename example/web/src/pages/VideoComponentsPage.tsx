/**
 * 组件工作流页面（remediation plan Task 18；交付审计 P1-10 对齐）：
 * 统一目录浏览 → 编译 → 替换/恢复 → 单包导入导出 → 评审查看 →
 * SceneSpec 作者真值（AdoptIR 门禁）。
 *
 * 错误态都有具体动作（plan 要求"不只显示失败"）：
 *   custom       → 提示先采用（AdoptIR）+ 重新编译按钮 disabled
 *   409 版本冲突 → 提示刷新版本号
 *   编译器未接线 → 提示配置 TOVIDEO_COMPILER_*（预编译导入不受影响）
 *   review fail  → 展示检查清单 + 拒绝原因
 *
 * P1-10 补齐的面（此前页面只有 list/replace/adopt 三个调用）：
 *   - replace 传 restore:true（审计回滚 video.component.restored）
 *   - compile：Source/Style JSON + viewport/fps
 *   - import/export 单包（粘贴 JSON / 文件选择 → 导入；导出 → 下载 + 预览）
 *   - 评审查看：变体行的 review 渲染 checks 列表 + 证据图 keys
 *   - plan：粘贴 SceneSpec → 重编译，显示 source_status；custom 提示 adopt
 *   - 项目源状态初始化：填入项目 ID 后读详情，显示当前三态（后端
 *     handleGet 现已返回 source_status/source_hash/has_spec）
 */
import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Card, CardContent, CardHeader, CardTitle, Input, Label, Textarea } from '@ploykit/ui';
import {
  componentsApi,
  type ComponentBundle,
  type ComponentCatalogEntry,
  type ComponentVariant,
  type ImportResult,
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

/** 评审查看（P1-10）：checks 列表 + 证据图 keys（contact sheet / motion strip）。 */
function ReviewBlock({ review }: { review: NonNullable<ComponentVariant['review']> }) {
  const imageKeys = Object.keys(review.images ?? {});
  return (
    <div data-testid={`review-${review.status}`} className="mt-1 space-y-1 rounded border border-border bg-muted/30 p-2">
      <p>
        评审：
        <span className={review.status === 'pass' ? 'text-emerald-700' : review.status === 'fail' ? 'text-red-700' : 'text-amber-700'}>
          {REVIEW_STATUS_LABEL[review.status] ?? review.status}
        </span>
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
      {imageKeys.length > 0 && (
        <p data-testid="review-images">证据图 keys：{imageKeys.join('、')}</p>
      )}
    </div>
  );
}

/** 编译/导入结果里的一行变体：hash + 状态 + 评审（有则渲染）。 */
function VariantRow({ variant }: { variant: ComponentVariant }) {
  return (
    <div data-testid={`variant-row-${variant.variantHash}`} className="space-y-1 rounded border border-border p-2 text-xs">
      <p className="font-mono">
        {variant.variantHash} · {variant.status} · {variant.artifactKind}
        {variant.style?.name ? ` · ${variant.style.name}` : ''}
      </p>
      {variant.review ? <ReviewBlock review={variant.review} /> : <p className="text-muted-foreground">无评审记录（born draft）</p>}
    </div>
  );
}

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

  // —— 替换 / 恢复 ——
  const replace = useMutation({
    mutationFn: () => {
      const version = Number(versionInput || undefined);
      return componentsApi.replace(
        projectInput,
        elementInput,
        variantInput,
        Number.isFinite(version) && version > 0 ? version : undefined,
        restoreMode || undefined,
      );
    },
    onSuccess: (res) => {
      setNotice({
        ok: true,
        text: res.restored
          ? `已恢复旧变体（审计 video.component.restored，项目版本 ${res.version}）`
          : `组件已替换（项目版本 ${res.version}）`,
      });
      void qc.invalidateQueries({ queryKey: ['components'] });
    },
    onError: (e) => setNotice({ ok: false, text: errText(e) }),
  });

  // —— 编译（Source/Style JSON + viewport/fps → born draft 变体） ——
  const [sourceText, setSourceText] = useState('');
  const [styleText, setStyleText] = useState('');
  const [viewportW, setViewportW] = useState('1080');
  const [viewportH, setViewportH] = useState('1920');
  const [fpsInput, setFpsInput] = useState('30');
  const [compiled, setCompiled] = useState<ComponentVariant | null>(null);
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
      setNotice({ ok: true, text: `编译完成（variantHash ${variant.variantHash}，状态 ${variant.status}）` });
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
  const [specText, setSpecText] = useState('');
  const plan = useMutation({
    mutationFn: () => {
      const scene = parseJSONInput(specText, 'SceneSpec JSON');
      if (!scene.ok) return Promise.reject(new Error(scene.message));
      return componentsApi.plan(projectInput, scene.value);
    },
    onSuccess: (res) => {
      setNotice({ ok: true, text: `已按 SceneSpec 重编译（source_status=${res.source_status}）` });
    },
    onError: (e) => setNotice({ ok: false, text: errText(e) }),
  });

  const adopt = useMutation({
    mutationFn: () => componentsApi.adopt(projectInput),
    onSuccess: () => {
      setNotice({ ok: true, text: '已采纳当前 IR 为新的 SceneSpec（source_status=synced）' });
      void qc.invalidateQueries({ queryKey: ['video', 'project-source-state', projectInput] });
    },
    onError: (e) => setNotice({ ok: false, text: errText(e) }),
  });

  const entries = catalog.data?.items ?? [];
  const customBlock = notice && !notice.ok && notice.text.includes('专家模式');
  const stateHint = projectState.data;

  return (
    <div className="mx-auto w-full max-w-5xl space-y-6 p-6" data-testid="components-page">
      <header>
        <h1 className="text-2xl font-semibold">组件工作流</h1>
        <p className="text-muted-foreground mt-1 text-sm">
          统一目录（native / node / free-scene）· 可用性是变体行真值 · raw IR 是专家逃生门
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
            <Label htmlFor="expected-version">乐观锁版本（可选）</Label>
            <Input id="expected-version" type="number" min={1} placeholder="留空 = 不校验" value={versionInput} onChange={(e) => setVersionInput(e.target.value)} />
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
              {stateHint.has_spec ? '' : '（无 SceneSpec；可在下方 SceneSpec 区提交或采用当前 IR）'}
            </p>
          )}
        </CardContent>
      </Card>

      {/* —— 编译 —— */}
      <Card>
        <CardHeader>
          <CardTitle className="text-base">编译变体（Source / Style / Viewport / FPS）</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-2">
          <div className="space-y-1">
            <Label htmlFor="compile-source">Source JSON</Label>
            <Textarea id="compile-source" rows={5} value={sourceText} onChange={(e) => setSourceText(e.target.value)} placeholder='{"definitionRef":"hero-title@1","kind":"node","inputs":{}}' className="font-mono text-xs" />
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
                <VariantRow variant={compiled} />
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
                  <VariantRow key={v.variantHash} variant={v} />
                ))}
              </div>
            )}
          </div>
        </CardContent>
      </Card>

      {/* —— SceneSpec 作者真值（plan / adopt） —— */}
      <Card>
        <CardHeader>
          <CardTitle className="text-base">SceneSpec 重编译（作者真值）</CardTitle>
        </CardHeader>
        <CardContent className="space-y-2">
          <div className="space-y-1">
            <Label htmlFor="scene-spec">SceneSpec JSON</Label>
            <Textarea id="scene-spec" rows={6} value={specText} onChange={(e) => setSpecText(e.target.value)} placeholder='{"schemaVersion":1,"meta":{…},"elements":[…]}' className="font-mono text-xs" />
          </div>
          <Button disabled={plan.isPending || !projectInput || !specText.trim()} onClick={() => plan.mutate()}>
            {plan.isPending ? '重编译中…' : '按 SceneSpec 重编译（plan）'}
          </Button>
          <p className="text-xs text-muted-foreground">
            custom 项目会收到 409：先「采用当前 IR（AdoptIR）」再重编译；legacy 项目首次 plan 直接进入 synced。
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
          <p key={v.variantHash}>
            {v.viewport.width}×{v.viewport.height}@{v.fps}
            {v.available ? '' : ` — ${v.reason ?? '不可用'}`}
          </p>
        ))}
        {entry.variants.length > 3 && <p>…共 {entry.variants.length} 个变体</p>}
      </CardContent>
    </Card>
  );
}

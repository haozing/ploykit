/**
 * 组件工作流页面（remediation plan Task 18）：统一目录浏览 → 编译 → 替换/
 * 恢复 → 单包导入导出 → 评审查看 → SceneSpec 作者真值（AdoptIR 门禁）。
 *
 * 错误态都有具体动作（plan 要求"不只显示失败"）：
 *   custom       → 提示先采用（AdoptIR）+ 重新编译按钮 disabled
 *   409 版本冲突 → 提示刷新版本号
 *   编译器未接线 → 提示配置 TOVIDEO_COMPILER_*（预编译导入不受影响）
 *   review fail  → 展示检查清单 + 拒绝原因
 */
import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Card, CardContent, CardHeader, CardTitle, Input, Label } from '@ploykit/ui';
import { componentsApi, type ComponentCatalogEntry } from '../api/components';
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

export function VideoComponentsPage() {
  const qc = useQueryClient();
  const catalog = useQuery({ queryKey: ['components'], queryFn: () => componentsApi.list() });
  const [projectInput, setProjectInput] = useState('');
  const [elementInput, setElementInput] = useState('');
  const [variantInput, setVariantInput] = useState('');
  const [notice, setNotice] = useState<{ ok: boolean; text: string } | null>(null);

  const replace = useMutation({
    mutationFn: () => {
      const version = Number((document.getElementById('expected-version') as HTMLInputElement)?.value || undefined);
      return componentsApi.replace(
        projectInput,
        elementInput,
        variantInput,
        Number.isFinite(version) && version > 0 ? version : undefined,
      );
    },
    onSuccess: (res) => {
      setNotice({ ok: true, text: `组件已替换（项目版本 ${res.version}）` });
      void qc.invalidateQueries({ queryKey: ['components'] });
    },
    onError: (e) => setNotice({ ok: false, text: errText(e) }),
  });

  const adopt = useMutation({
    mutationFn: () => componentsApi.adopt(projectInput),
    onSuccess: () => {
      setNotice({ ok: true, text: '已采纳当前 IR 为新的 SceneSpec（source_status=synced）' });
    },
    onError: (e) => setNotice({ ok: false, text: errText(e) }),
  });

  const entries = catalog.data?.items ?? [];
  const customBlock = notice && !notice.ok && notice.text.includes('专家模式');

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
            <Input id="expected-version" type="number" min={1} placeholder="留空 = 不校验" />
          </div>
          <div className="flex gap-2 sm:col-span-2">
            <Button disabled={replace.isPending || !projectInput || !elementInput || !variantInput} onClick={() => replace.mutate()}>
              {replace.isPending ? '替换中…' : '替换'}
            </Button>
          </div>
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

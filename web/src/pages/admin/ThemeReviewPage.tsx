import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { isApiError } from '@ploykit/client';
import { useApi } from '@ploykit/hooks';
import {
  apiErrorMessage,
  Badge,
  Button,
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  PageEmpty,
  PageError,
  PageHeader,
  PageLoading,
  shortID,
  Tabs,
  TabsList,
  TabsTrigger,
  toast,
} from '@ploykit/ui';
import type { ThemePrompts, ThemeSpec } from '../../lib/customThemes';

/**
 * 审核面：自定义主题评审 + 晋升（/admin/themes）。
 *
 * 后端契约（internal/theme/model.go「Phase 2/3 契约增补」段，另一侧由 theme
 * 路由实现；本页照契约写 client，两侧漂移即 400/字段缺失暴露）：
 *   GET  /api/v1/admin/themes?status=review|draft|published → {themes:[AdminDTO]}
 *   GET  /api/v1/admin/themes/{id}   → {theme:AdminDTO, spec, prompts|null}
 *   POST /api/v1/admin/themes/{id}/promote → {theme:AdminDTO}｜400 E_NO_PROJECT_DOC
 * AdminDTO：{id,name,source,status,workspaceId(string|null),sourceText,
 *            hasProjectDoc,createdAt,updatedAt}（camelCase，同 themeDTO 风格）。
 * 管理端点登录 + PlatformAdminGuard 平台管理员身份门（页面壳 RequirePlatformAdmin 同源），跨工作区、不挂 wsMW——页面外壳已有
 * RequirePlatformAdmin + AdminShell 双门（routes-admin.tsx adminPage 同款），
 * API 层 401/403 走 PageError 兜底（apiErrorMessage 直显后端 message）。
 *
 * 现状惯例（照抄 web/src/pages/admin/NavVisibilityCard.tsx + @ploykit/ui
 * admin 页族）：CSR 页不受 rendering.md §4.3 静态页约束（admin 非 prerender
 * 目标），取数走 useApi + react-query；错误信封是 webx 扁平 {error,message}，
 * apiFetch 原生解析（lib/customThemes.ts 头注释「错误信封真相锚点」同款）。
 * 但日期仍按 slice(0,10) 直取 RFC3339 前十位（禁 Intl 的纪律全站延续，§4.3）。
 *
 * 文案裁决：页面静态文案英文（2026-11-08 模板域语言裁决延续）；后端中文
 * message（含 E_NO_PROJECT_DOC 的固定中文提示）原样直显不改写。
 *
 * prompt 折叠用原生 <details class="mk-faq">（site.css 全局可达，营销面
 * CustomThemePanel 详情同一母题）；spec 物品清单 5×6 按图纸分组展示 label_zh。
 */

/** AdminDTO（契约逐字段；workspaceId 为 null = 平台级/已晋升）。 */
interface ThemeAdminDTO {
  id: string;
  name: string;
  source: string; // 'builtin' | 'user'
  status: string; // 'draft' | 'review' | 'published'
  workspaceId: string | null;
  sourceText: string;
  hasProjectDoc: boolean;
  createdAt: string; // RFC3339；展示 slice(0,10)
  updatedAt: string;
}

/** GET /api/v1/admin/themes/{id} 响应（spec 可空 = 建档未走完分析）。 */
interface ThemeAdminDetail {
  theme: ThemeAdminDTO;
  spec: ThemeSpec | null;
  prompts: ThemePrompts | null;
}

/** status 过滤 tab：review 是审核动线的默认落脚点。 */
const STATUS_TABS = [
  { key: 'review', label: 'In review' },
  { key: 'draft', label: 'Draft' },
  { key: 'published', label: 'Published' },
] as const;

type ThemeAdminStatus = (typeof STATUS_TABS)[number]['key'];

/** E_NO_PROJECT_DOC 的固定中文提示（契约裁决文案，非后端透传）。 */
const NO_PROJECT_DOC_MSG = '该主题还没有生成场景，先完成一次生成';

function ThemeReviewPage() {
  const api = useApi();
  const qc = useQueryClient();
  const [status, setStatus] = useState<ThemeAdminStatus>('review');
  const [expandedId, setExpandedId] = useState<string | null>(null);

  const listQ = useQuery({
    queryKey: ['admin', 'themes', status],
    queryFn: () => api.get<{ themes: ThemeAdminDTO[] }>(`/api/v1/admin/themes?status=${status}`),
  });

  const promoteM = useMutation({
    mutationFn: (id: string) =>
      api.post<{ theme: ThemeAdminDTO }>(`/api/v1/admin/themes/${encodeURIComponent(id)}/promote`),
    onSuccess: (res) => {
      // 列表按 status 分键缓存：前缀失效让当前 tab 重拉（卡片从 review 消失），
      // published tab 下次进入即见该主题（契约：promote 幂等，重复点无害）。
      void qc.invalidateQueries({ queryKey: ['admin', 'themes'] });
      toast.success(`Published "${res.theme.name}" — see the Published tab.`);
    },
    onError: (e) => {
      if (isApiError(e, 'E_NO_PROJECT_DOC')) {
        toast.error(NO_PROJECT_DOC_MSG, { duration: 8000 });
        return;
      }
      toast.error(`Promote failed: ${apiErrorMessage(e, 'Unknown error')}`, { duration: 8000 });
    },
  });

  const switchTab = (v: ThemeAdminStatus) => {
    setStatus(v);
    setExpandedId(null);
  };

  const themes = listQ.data?.themes ?? [];

  return (
    <div>
      <PageHeader
        title="Theme review"
        description="Review custom themes generated in workspaces and promote them to the public shelf. Promotion requires a generated scene (project doc) — run a generation from the theme first if it is missing."
      />

      <Tabs value={status} onValueChange={(v) => switchTab(v as ThemeAdminStatus)}>
        <TabsList className="mb-4">
          {STATUS_TABS.map((t) => (
            <TabsTrigger key={t.key} value={t.key}>
              {t.label}
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>

      {listQ.isPending ? (
        <PageLoading />
      ) : listQ.isError ? (
        <PageError
          message={apiErrorMessage(listQ.error, 'Failed to load themes.')}
          onRetry={() => void listQ.refetch()}
        />
      ) : themes.length === 0 ? (
        <PageEmpty label="No themes in this status." />
      ) : (
        <ul className="space-y-4">
          {themes.map((t) => (
            <li key={t.id}>
              <ThemeCard
                theme={t}
                expanded={expandedId === t.id}
                promoting={promoteM.isPending && promoteM.variables === t.id}
                onToggle={() => setExpandedId(expandedId === t.id ? null : t.id)}
                onPromote={() => {
                  if (!window.confirm(`Publish "${t.name}" to the public shelf?`)) return;
                  promoteM.mutate(t.id);
                }}
              />
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/* ------------------------------------------------------------------ */
/* 单张主题卡                                                           */
/* ------------------------------------------------------------------ */

function ThemeCard(props: {
  theme: ThemeAdminDTO;
  expanded: boolean;
  promoting: boolean;
  onToggle: () => void;
  onPromote: () => void;
}) {
  const { theme: t } = props;
  const promotable = t.status !== 'published';
  return (
    <Card>
      <CardHeader>
        <CardDescription className="font-mono text-xs">{t.id}</CardDescription>
        <CardTitle>{t.name}</CardTitle>
        <CardAction>
          {t.hasProjectDoc ? (
            <Badge variant="secondary">Scene ready</Badge>
          ) : (
            <Badge variant="outline">No scene yet</Badge>
          )}
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant="outline" className="capitalize">
            {t.source}
          </Badge>
          <Badge variant="outline" className="capitalize">
            {t.status}
          </Badge>
          {t.workspaceId ? (
            <span className="text-xs text-muted-foreground">ws {shortID(t.workspaceId)}</span>
          ) : (
            <span className="text-xs text-muted-foreground">platform-level</span>
          )}
          {/* RFC3339 前十位即 YYYY-MM-DD（禁 Intl，rendering.md §4.3 纪律）。 */}
          <span className="ml-auto text-xs text-muted-foreground">
            created {t.createdAt.slice(0, 10)} · updated {t.updatedAt.slice(0, 10)}
          </span>
        </div>
        {t.sourceText !== '' && (
          <p className="text-sm leading-6 text-muted-foreground">“{t.sourceText}”</p>
        )}

        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="outline" aria-expanded={props.expanded} onClick={props.onToggle}>
            {props.expanded ? 'Hide details' : 'Details'}
          </Button>
          {promotable && (
            <Button size="sm" disabled={props.promoting} onClick={props.onPromote}>
              {props.promoting ? 'Publishing…' : 'Promote to shelf'}
            </Button>
          )}
        </div>

        {props.expanded && <ThemeDetailSection id={t.id} />}
      </CardContent>
    </Card>
  );
}

/* ------------------------------------------------------------------ */
/* 详情展开：spec 5×6 物品分组 + prompts 折叠（mk-faq 母题）              */
/* ------------------------------------------------------------------ */

/** 详情子组件独立成层：挂载即拉取，缓存/重试交给 react-query（CSR 页无 §4.3
 *  约束，admin 页族的 useQuery 惯例；CustomThemePanel 的手写状态机是静态页
 *  的产物，这里不必复刻）。 */
function ThemeDetailSection({ id }: { id: string }) {
  const api = useApi();
  const detailQ = useQuery({
    queryKey: ['admin', 'themes', 'detail', id],
    queryFn: () => api.get<ThemeAdminDetail>(`/api/v1/admin/themes/${encodeURIComponent(id)}`),
  });

  if (detailQ.isPending) {
    return <p className="pt-2 text-sm text-muted-foreground">Loading details…</p>;
  }
  if (detailQ.isError) {
    return (
      <div className="pt-2">
        <p role="alert" className="text-sm text-destructive">
          {apiErrorMessage(detailQ.error, 'Failed to load details.')}
        </p>
        <Button size="sm" variant="outline" className="mt-2" onClick={() => void detailQ.refetch()}>
          Try again
        </Button>
      </div>
    );
  }

  const { spec, prompts } = detailQ.data;
  if (!spec) {
    return <p className="pt-2 text-sm text-muted-foreground">No spec yet — theme was saved without a completed plan.</p>;
  }

  return (
    <div className="space-y-2 border-t pt-3">
      {/* 物品清单：五张图纸 × 每张 6 件，按图纸分组；label_zh 为主、desc_en 辅。 */}
      {spec.sheets.map((sheet) => (
        <div key={sheet.id}>
          <p className="text-xs font-medium text-muted-foreground">
            {sheet.label} <span className="normal-case">({sheet.class})</span>
          </p>
          <ul className="mt-1 list-disc space-y-0.5 pl-5">
            {sheet.items.map((it, i) => (
              <li key={`${sheet.id}-${i}`} className="text-sm leading-6">
                {it.label_zh}
                <span className="text-muted-foreground"> — {it.desc_en}</span>
              </li>
            ))}
          </ul>
        </div>
      ))}

      {/* prompts 折叠：背景 + 五张图纸，原生 <details>（营销面 mk-faq 同款）。 */}
      {prompts && (
        <>
          <details className="mk-faq mt-3">
            <summary>Background prompt</summary>
            <div>
              <p className="mk-theme-prompt">{prompts.background}</p>
            </div>
          </details>
          {prompts.sheets.map((sh) => (
            <details key={sh.id} className="mk-faq mt-2">
              <summary>
                {sh.label} <span className="mk-theme-sheet-class">({sh.class})</span>
              </summary>
              <div>
                <p className="mk-theme-prompt">{sh.prompt}</p>
              </div>
            </details>
          ))}
        </>
      )}
    </div>
  );
}

export { ThemeReviewPage };

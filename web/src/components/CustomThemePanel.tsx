import { useCallback, useEffect, useRef, useState } from 'react';
import {
  SOURCE_TEXT_MAX,
  createCustomTheme,
  deleteCustomTheme,
  generateWithTheme,
  getCustomTheme,
  listCustomThemes,
  parseThemeError,
  withWorkspaceRace,
  type ThemeDTO,
  type ThemeDetail,
  type ThemeError,
} from '../lib/customThemes';

/**
 * 自定义主题面板（/templates 页「Make your own theme」区块的交互岛）。
 *
 * SSR 纪律（rendering.md §4.3，宿主页 /templates 是 render:'static'）：
 * - 禁 PloykitProvider/QueryClient 系 hook（useAuth/useQuery/useWorkspace 一律
 *   不碰）——取数走 useEffect + apiFetch；未登录以服务端 401 为唯一判定
 *   （BlogPost 同款，不做 /auth/me 预探测），登录态数据不适合 prerender。
 * - 首帧（SSR 与水合首渲染同形）phase='loading'：两端渲染一致的水合契约。
 * - 禁 Intl：日期用 createdAt.slice(0,10)（RFC3339 前十位即 YYYY-MM-DD）。
 *
 * 交互流：
 *   创建：textarea(≤500 + 计数) / 示例 chips → POST /api/v1/themes → 成功清空
 *         输入 + 高亮新卡（mk-theme-new，纯静态高亮无动画）+ 重拉列表
 *         （服务端排序/上限是真相，不本地拼接）；E_INVALID_INPUT 的中文
 *         message 直显，401 → 登录引导（/login 链接）。
 *   详情：卡内「Details」展开 → 首次 GET detail（state 缓存，展开即复用）→
 *         背景 prompt 与五张图纸 prompt 用原生 <details class="mk-faq"> 折叠
 *         （零 JS 折叠母题与页内 FAQ 同构）+ 5×6 物品按图纸分组（label_zh
 *         + desc_en）。
 *   删除：confirm()（静态页无 provider，useConfirm 不可用）→ DELETE → 重拉
 *         列表；404 视为已删成功（他端删除的幂等收口，parseThemeError 同形
 *         不泄露存在性）。
 *   生成：「Make stickers」→ POST /api/v1/generations（styleBrief/brief 由
 *         lib 层 truncateBrief 截 200）→ 202 {taskId} → 整页跳
 *         /editor?task=<taskId>——站点既有进度消费通道（EditorPage ?task=
 *         模式 + TaskProgressCard 轮询），本组件不发明新进度 UI。
 *
 * fallback 主题（spec.fallback=true）：卡面常驻 Starter pill + 详情内提示条
 * （LLM 暂不可用、已按推荐模板兜底——文案英文，语义照 brief）。
 */

/** 示例 chips（英文面；分析器 LLM 中英皆收，与 brief 三例一一对应）。 */
const SAMPLE_CHIPS = [
  'A dinosaur-themed kids room with wooden toys',
  'A gingerbread Christmas kitchen',
  'A Christmas nativity stable scene',
];

/** 列表区四相：loading（首帧）→ anon（401）/ ready / error。 */
type ListPhase = 'loading' | 'anon' | 'ready' | 'error';

/** 详情缓存条目：加载中 / 失败 / 成功三态（展开中重试即重取）。 */
type DetailEntry =
  | { state: 'loading' }
  | { state: 'error'; error: ThemeError }
  | { state: 'ok'; data: ThemeDetail };

export function CustomThemePanel() {
  /* ---- 列表 ---- */
  const [phase, setPhase] = useState<ListPhase>('loading');
  const [themes, setThemes] = useState<ThemeDTO[]>([]);
  const [listError, setListError] = useState<ThemeError | null>(null);

  /* ---- 创建 ---- */
  const [text, setText] = useState('');
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState<ThemeError | null>(null);
  const [clientError, setClientError] = useState<string | null>(null);
  /** 新建成功的主题 id：卡面静态高亮，6s 后自动消退（挂载期 cleanup）。 */
  const [highlightId, setHighlightId] = useState<string | null>(null);
  const highlightTimer = useRef<number | null>(null);

  /* ---- 详情 / 生成 / 删除的行内错误（键 = theme id） ---- */
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [details, setDetails] = useState<Record<string, DetailEntry>>({});
  const [busyId, setBusyId] = useState<string | null>(null); // 生成 in-flight
  const [cardErrors, setCardErrors] = useState<Record<string, ThemeError>>({});

  const refreshList = useCallback(async () => {
    try {
      const list = await withWorkspaceRace(listCustomThemes);
      setThemes(list);
      setPhase('ready');
      setListError(null);
    } catch (err) {
      const te = parseThemeError(err);
      if (te.kind === 'unauthenticated') setPhase('anon');
      else {
        setPhase('error');
        setListError(te);
      }
    }
  }, []);

  useEffect(() => {
    void refreshList();
  }, [refreshList]);

  // 高亮消退计时器：卸载/重设时清理（StrictMode 双挂载安全）。
  useEffect(() => {
    return () => {
      if (highlightTimer.current !== null) window.clearTimeout(highlightTimer.current);
    };
  }, []);

  const markHighlighted = useCallback((id: string) => {
    setHighlightId(id);
    if (highlightTimer.current !== null) window.clearTimeout(highlightTimer.current);
    highlightTimer.current = window.setTimeout(() => setHighlightId(null), 6000);
  }, []);

  /* ---- 创建 ---- */
  const handleCreate = useCallback(async () => {
    const trimmed = text.trim();
    if (trimmed === '') {
      setClientError('Please describe your theme first.');
      return;
    }
    setClientError(null);
    setCreateError(null);
    setCreating(true);
    try {
      const created = await withWorkspaceRace(() => createCustomTheme(trimmed));
      setText('');
      markHighlighted(created.id);
      await refreshList();
    } catch (err) {
      setCreateError(parseThemeError(err));
    } finally {
      setCreating(false);
    }
  }, [text, markHighlighted, refreshList]);

  /* ---- 详情展开（首次拉取，缓存）----
      fetch 走命令式 loadDetail（不在 setState updater 里发请求——updater
      必须纯，StrictMode 双调会双发）。 */
  const loadDetail = useCallback((id: string) => {
    setDetails((prev) => ({ ...prev, [id]: { state: 'loading' } as DetailEntry }));
    void getCustomTheme(id)
      .then((data) => setDetails((p) => ({ ...p, [id]: { state: 'ok', data } })))
      .catch((err) =>
        setDetails((p) => ({ ...p, [id]: { state: 'error', error: parseThemeError(err) } })),
      );
  }, []);

  const toggleDetails = useCallback(
    (id: string) => {
      if (expandedId === id) {
        setExpandedId(null);
        return;
      }
      setExpandedId(id);
      setCardErrors((prev) => {
        const next = { ...prev };
        delete next[id];
        return next;
      });
      const entry = details[id];
      if (entry === undefined || entry.state === 'error') loadDetail(id);
    },
    [expandedId, details, loadDetail],
  );

  // 详情加载失败的重试（重取）。
  const retryDetails = useCallback(
    (id: string) => {
      loadDetail(id);
    },
    [loadDetail],
  );

  /* ---- 删除（confirm 幂等收口：404 也算删成） ---- */
  const handleDelete = useCallback(
    async (id: string) => {
      if (!window.confirm('Delete this theme? This cannot be undone.')) return;
      setBusyId(id);
      setCardErrors((prev) => {
        const next = { ...prev };
        delete next[id];
        return next;
      });
      try {
        await deleteCustomTheme(id);
      } catch (err) {
        const te = parseThemeError(err);
        if (te.kind !== 'not_found') {
          setCardErrors((prev) => ({ ...prev, [id]: te }));
          return;
        }
      } finally {
        setBusyId(null);
      }
      if (expandedId === id) setExpandedId(null);
      await refreshList();
    },
    [expandedId, refreshList],
  );

  /* ---- 生成（202 → 既有 /editor?task= 通道） ---- */
  const handleGenerate = useCallback(async (t: ThemeDTO) => {
    setBusyId(t.id);
    setCardErrors((prev) => {
      const next = { ...prev };
      delete next[t.id];
      return next;
    });
    try {
      // themeId 联动（Phase 2/3）：管线完成回写 themes.project_doc——审核面
      // /admin/themes 的晋升以「有场景文档」为前置（lib 层 generateWithTheme）。
      const { taskId } = await generateWithTheme(t.spec, t.id);
      // 整页跳转与营销面 <a href> 同语（EditorPage 是懒 CSR 页，boot 读
      // ?task= 参数启动任务模式）——不用 SPA 导航，boot 语义最稳。
      window.location.assign(`/editor?task=${encodeURIComponent(taskId)}`);
    } catch (err) {
      setCardErrors((prev) => ({ ...prev, [t.id]: parseThemeError(err) }));
      setBusyId(null); // 跳转成功路径不回置（页面即将卸载）
    }
  }, []);

  const chars = text.length;
  const nearLimit = chars >= SOURCE_TEXT_MAX - 20;

  return (
    <div>
      {/* ---- 创建区 ---- */}
      <label htmlFor="custom-theme-input" className="mk-heading mt-8 block text-base">
        Describe your theme
      </label>
      <p className="mt-1 text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
        One sentence is enough — an AI planner turns it into a room, a 30-sticker
        pack and five printable sheets. Saved to your account.
      </p>
      <textarea
        id="custom-theme-input"
        className="mk-theme-input mt-3"
        value={text}
        maxLength={SOURCE_TEXT_MAX}
        rows={3}
        placeholder="e.g. A cozy underwater kingdom with coral shelves"
        onChange={(e) => {
          setText(e.target.value);
          if (clientError) setClientError(null);
        }}
      />
      <div className="mt-1.5 flex flex-wrap items-center gap-x-4 gap-y-2">
        <span
          className="text-xs tabular-nums"
          style={{ color: nearLimit ? 'var(--mk-accent-ink)' : 'var(--mk-ink-soft)' }}
        >
          {chars}/{SOURCE_TEXT_MAX}
        </span>
        <div className="flex flex-wrap items-center gap-2" aria-label="Example themes">
          {SAMPLE_CHIPS.map((s) => (
            <button
              key={s}
              type="button"
              className="mk-theme-chip"
              onClick={() => {
                setText(s);
                setClientError(null);
              }}
            >
              {s}
            </button>
          ))}
        </div>
        <button
          type="button"
          className="mk-btn mk-btn-primary mk-btn-sm ml-auto"
          onClick={() => void handleCreate()}
          disabled={creating}
        >
          {creating ? 'Planning…' : 'Create theme'}
        </button>
      </div>
      {/* 创建错误行：client 校验（英文）/ 后端 ThemeError（E_INVALID_INPUT
          中文直显；401 时附登录引导）。 */}
      {(clientError ?? createError) !== null && (
        <p role="alert" className="mk-theme-error mt-2">
          {clientError ?? createError!.message}
          {createError?.kind === 'unauthenticated' && (
            <>
              {' '}
              <a href="/login" className="mk-theme-error-link">
                Sign in
              </a>
            </>
          )}
          {createError?.kind === 'quota' && (
            <>
              {' '}
              <a href="/pricing" className="mk-theme-error-link">
                See plans
              </a>
            </>
          )}
        </p>
      )}

      {/* ---- 我的主题列表 ---- */}
      <h3 className="mk-heading mt-10 text-lg">Your themes</h3>
      {phase === 'loading' && (
        <p className="mt-3 text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
          Loading your themes…
        </p>
      )}
      {phase === 'anon' && (
        <div className="mk-theme-note mt-3">
          <p>
            Themes are saved to your account.{' '}
            <a href="/login" className="mk-theme-error-link">
              Sign in
            </a>{' '}
            to create your own — the editor and the preset templates stay free
            without an account.
          </p>
        </div>
      )}
      {phase === 'error' && listError !== null && (
        <div>
          <p role="alert" className="mk-theme-error mt-3">
            {listError.message}
          </p>
          <button
            type="button"
            className="mk-btn mk-btn-ghost mk-btn-sm mt-3"
            onClick={() => {
              setPhase('loading');
              void refreshList();
            }}
          >
            Try again
          </button>
        </div>
      )}
      {phase === 'ready' && themes.length === 0 && (
        <p className="mt-3 text-sm leading-6" style={{ color: 'var(--mk-ink)' }}>
          No themes yet — describe one above and it will appear here as a ready-to-play
          sticker scene.
        </p>
      )}
      {phase === 'ready' && themes.length > 0 && (
        <ul className="mt-4 space-y-4">
          {themes.map((t) => (
            <li key={t.id}>
              <ThemeCard
                theme={t}
                highlighted={t.id === highlightId}
                expanded={expandedId === t.id}
                detail={details[t.id]}
                busy={busyId === t.id}
                error={cardErrors[t.id]}
                onToggleDetails={() => toggleDetails(t.id)}
                onRetryDetails={() => retryDetails(t.id)}
                onGenerate={() => void handleGenerate(t)}
                onDelete={() => void handleDelete(t.id)}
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
  theme: ThemeDTO;
  highlighted: boolean;
  expanded: boolean;
  detail: DetailEntry | undefined;
  busy: boolean;
  error: ThemeError | undefined;
  onToggleDetails: () => void;
  onRetryDetails: () => void;
  onGenerate: () => void;
  onDelete: () => void;
}) {
  const { theme: t, expanded, detail, busy, error } = props;
  const spec = t.spec;
  return (
    <div
      className={`mk-card p-4 sm:p-5${props.highlighted ? ' mk-theme-new' : ''}`}
      aria-live={props.highlighted ? 'polite' : undefined}
    >
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <h4 className="mk-heading text-base">{t.name}</h4>
        {spec.fallback && <span className="mk-pill mk-pill-free">Starter fallback</span>}
        {spec.mood && <span className="mk-pill">{spec.mood}</span>}
        <span className="ml-auto text-xs" style={{ color: 'var(--mk-ink-soft)' }}>
          {t.createdAt.slice(0, 10)}
        </span>
      </div>
      <p className="mt-1.5 text-sm leading-6" style={{ color: 'var(--mk-ink-soft)' }}>
        “{t.sourceText}”
      </p>

      {/* 行内错误（生成/删除；quota 附升级口）。 */}
      {error && (
        <p role="alert" className="mk-theme-error mt-2">
          {error.message}
          {error.kind === 'unauthenticated' && (
            <>
              {' '}
              <a href="/login" className="mk-theme-error-link">
                Sign in
              </a>
            </>
          )}
          {error.kind === 'quota' && (
            <>
              {' '}
              <a href="/pricing" className="mk-theme-error-link">
                See plans
              </a>
            </>
          )}
        </p>
      )}

      <div className="mt-3 flex flex-wrap items-center gap-2">
        <button
          type="button"
          className="mk-btn mk-btn-primary mk-btn-sm"
          disabled={busy}
          onClick={props.onGenerate}
        >
          {busy ? 'Starting…' : 'Make stickers with this theme'}
        </button>
        <button
          type="button"
          className="mk-btn mk-btn-ghost mk-btn-sm"
          aria-expanded={expanded}
          onClick={props.onToggleDetails}
        >
          {expanded ? 'Hide details' : 'Details'}
        </button>
        <button
          type="button"
          className="mk-btn mk-btn-ghost mk-btn-sm"
          disabled={busy}
          onClick={props.onDelete}
        >
          Delete
        </button>
      </div>

      {/* ---- 展开详情：prompt 折叠（mk-faq 零 JS 母题）+ 5×6 物品分组 ---- */}
      {expanded && (
        <div className="mt-4 border-t-2 pt-4" style={{ borderColor: 'var(--mk-line)' }}>
          {detail === undefined || detail.state === 'loading' ? (
            <p className="text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
              Loading prompts…
            </p>
          ) : detail.state === 'error' ? (
            <div>
              <p role="alert" className="mk-theme-error">
                {detail.error.message}
              </p>
              <button
                type="button"
                className="mk-btn mk-btn-ghost mk-btn-sm mt-2"
                onClick={props.onRetryDetails}
              >
                Try again
              </button>
            </div>
          ) : (
            <ThemeDetailBody detail={detail.data} />
          )}
        </div>
      )}
    </div>
  );
}

/** 详情正文：fallback 提示条 + 背景 prompt + 五张图纸（prompt 折叠 + 物品清单）。 */
function ThemeDetailBody({ detail }: { detail: ThemeDetail }) {
  const { theme, prompts } = detail;
  const spec = theme.spec;
  return (
    <div>
      {spec.fallback && (
        <div className="mk-theme-note mb-3">
          <p>
            The AI planner was unavailable just now — this theme was assembled
            from the built-in starter template. It still generates a full room
            and sticker pack.
          </p>
        </div>
      )}
      <p className="text-xs" style={{ color: 'var(--mk-ink-soft)' }}>
        {spec.characters_policy === 'none'
          ? 'No characters'
          : spec.characters_policy === 'animals'
            ? 'Animal characters'
            : 'Stylized characters'}
        {spec.keywords && spec.keywords.length > 0 ? ` · ${spec.keywords.join(', ')}` : ''}
      </p>

      {/* 背景 prompt（折叠展示，照页内 FAQ 母题）。 */}
      <details className="mk-faq mt-3">
        <summary>Background prompt</summary>
        <div>
          <p className="mk-theme-prompt">{prompts.background}</p>
        </div>
      </details>

      {/* 五张图纸：prompt 折叠 + 每图纸 6 件物品（label_zh + desc_en）。 */}
      {prompts.sheets.map((sh) => {
        // spec.sheets 与 prompts.sheets 同序同 id（Go 侧 AssemblePrompts 按
        // spec.Sheets 顺序产出）；物品清单从 spec 取（prompts 不含 items）。
        const sheet = spec.sheets.find((s) => s.id === sh.id);
        return (
          <details key={sh.id} className="mk-faq mt-2">
            <summary>
              {sh.label} <span className="mk-theme-sheet-class">({sh.class})</span>
            </summary>
            <div>
              <p className="mk-theme-prompt">{sh.prompt}</p>
              {sheet && (
                <ul className="mt-2 list-disc space-y-1 pl-5">
                  {sheet.items.map((it, i) => (
                    <li key={`${sh.id}-${i}`} className="text-sm leading-6">
                      <span style={{ color: 'var(--mk-ink)' }}>{it.label_zh}</span>
                      <span style={{ color: 'var(--mk-ink-soft)' }}> — {it.desc_en}</span>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </details>
        );
      })}
    </div>
  );
}

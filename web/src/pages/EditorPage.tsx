import { Suspense, lazy, useCallback, useEffect, useRef, useState } from 'react';
import { useAuth, useSEO } from '@ploykit/hooks';
import { apiFetch, isApiError } from '@ploykit/client';
import {
  DEFAULT_PROJECT_URL,
  boot,
  labelFromProjectUrl,
  type InitialDoc,
} from '../editor/boot';
import { loadProjectDoc } from '../editor/project';
import type { EditorApi, EditorSessionPatch } from '../editor/main';
import { FIRST_SPRITE_BATCH } from '../editor/textures';
import { TaskProgressCard } from '../editor/TaskProgressCard';
import '../editor/editor-page.css';

// 导出登录软门的弹层岛（blog-island 同款手法，2026-11-08）：SignInModal 背后
// 是 Base UI Dialog + 表单原语（约 88KB gzip），只在匿名用户真点「下载素材包」
// 时才加载——不为它付编辑器首包的价钱。只在 signInOpen 后挂载（初值 false，
// 纯 CSR 页无水合对账问题）。
const SignInModal = lazy(() =>
  import('@ploykit/ui').then((m) => ({ default: m.SignInModal })),
);
/** 注册覆盖层（2026-11-13）：SignInModal onRegister 切入。RegisterPage 表单
 *  核心带 AuthShell 居中壳（min-h-svh 全屏）——弹窗化会双壳嵌套，改用全屏
 *  覆盖层：注册成功 onSuccess 回编辑器（画布状态在内存，不丢）。登录弹层
 *  在 registerOpen 时同步隐藏（signInOpen && !registerOpen）。 */
const RegisterOverlay = lazy(() =>
  import('@ploykit/ui').then((m) => ({ default: m.RegisterPage })),
);

/**
 * /editor —— Canvas2D 编辑器页（docs/09 §4.1：csr + lazy，不参与 SSR）。
 *
 * 零框架 vanilla TS 编辑器（example/web/src/editor/*，2026-11-08 起与
 * layerscape 上游同源同步——上游已冻结，本目录是唯一真相源）以 createEditor
 * 工厂接入：工厂要求 DOM 骨架先就位（它按 id 抓取 #stage/#cv/#panel 等），
 * 本组件负责——
 *   1. 渲染 React 属主的状态栏（撤销/重做 + 文档标签 + 可选任务进度卡）；
 *   2. useEffect 里把编辑器属主骨架（#main/#stage/#cv/#panel/#export-dock-root/
 *      #library-drawer-root）写入 host（innerHTML，非 React 子树）：编辑器核心
 *      直接操作这些节点并在其上挂监听，由本组件在卸载时整体拆除
 *      （replaceChildren），React 虚拟 DOM 不追踪它们，两侧互不踩脚；
 *   3. 启动链路走 editor/boot（原独立页启动入口，同一实现零分叉；isAlive 护栏
 *      挡 StrictMode 双挂载竞态）。【2026-11-10 本组件是全站唯一的 URL 语义层
 *      ——boot 参数化后不再读 location.search；入口 id 化（?project=/?shell=
 *      退役，ADR：docs/adr-themes-db-2026-11-10.md），param → initialDoc
 *      映射表（多参同现是病态输入，按表序首个命中者独占）：
 *        ?template=<id>  → {kind:'url', url:'/api/v1/templates/<id>/project_doc'}
 *                          模板直开（模板会话=未入库草稿，首编辑才建档）；
 *        ?task=<taskId>  → {kind:'url', url:demo} 任务模式：先以缺省 demo 场景
 *                          启动（不做 lastDocId 恢复——旧壳行为对齐，别让旧文
 *                          档在等待页诈尸），进度卡 2s 轮询 + WS 加速对账，终态
 *                          后取任务产出的 ProjectDoc 走 EditorApi.applyProject
 *                          （resolved, session）热切换填充侧边栏
 *                          （docs/09 §4.3 / D5：编辑器核心零改码）；
 *        ?doc=<id>       → {kind:'library', docId} 本地库显式打开（boot 内
 *                          恢复失败静默回落 demo，不试 lastDocId——点名语义）；
 *        无参            → initialDoc undefined：lastDocId 恢复最近在编文档，
 *                          不成落 demo。]
 *   4. 卸载兜底：EditorApi.flushNow() 直通落盘（编辑器的 500ms debounce 保活
 *      在 SPA 路由切换时不触发 pagehide，不补这一刀会丢最后一次编辑）。
 *
 * 已知边界（核心无 destroy 钩子，零改码约束下不补）：窗口级监听
 * （keydown/resize/错误探针）在卸载后残留，但只作用于已脱离 DOM 的旧实例
 * （可见状态零影响）。
 */

/** 编辑器属主骨架：id 与 layerscape index.html 逐字一致（createEditor 按 id 抓取）。 */
const EDITOR_HOST_HTML = `
<div id="main">
  <div id="panel">
    <div id="asset-grid"></div>
    <!-- io-row 五钮已移除（用户反馈 2026-11-10）：置顶/置底/翻转/删除由选中态
         浮动工具条（overlay-actions）与快捷键（F/Delete）承接，「我的场景」由
         状态栏场景名药丸（doc-label 点击）承接——panel.ts 各钮已判空守卫。 -->
  </div>
  <div id="stage">
    <canvas id="cv"></canvas>
  </div>
</div>
<div id="export-dock-root"></div>
<div id="library-drawer-root"></div>`;

/** 展示字体（Baloo 2 Variable / Nunito Variable）已随 entry-client 的 CSS 图
 *  自托管分发（site.css @fontsource-variable import，vite 内联 @font-face），
 *  无需再动态注入——原 Google Fonts link 注入被生产 CSP 拦截，从未生效。 */

export function EditorPage() {
  // CSR 页无 SEO 价值（docs/09 §7.4：robots Disallow /editor 由 Go 侧挂载）；
  // useSEO 只在水合后把标题更新到位。
  useSEO({ title: 'Editor · Sticker Scene Maker' });
  // 返回首页（2026-11-11 触摸/加载审计快赢①）：编辑器此前无任何退出入口。
  // 2026-11-23 改整页跳：编辑器是 CSR 壳（无 Loader props），SPA navigate 到
  // '/' 会让 HomePage 拿不到 { templates } → 回落 MOCK_TEMPLATES（只剩 1 个
  // 模板），刷新才恢复全部。首页是 SSR/static + Go Loader 页，跨出 CSR 岛必须
  // 走真实文档加载。卸载 cleanup 的 flushNow 兜底最后一次编辑落盘，无需未保存
  // 确认（先例同 TaskProgressCard 的导航语义，但那只跳表单页，无 loader 数据）。

  const hostRef = useRef<HTMLDivElement>(null);
  const editorRef = useRef<EditorApi | null>(null);
  /** 任务终态先于编辑器就绪时的排队 URL（对账比 createEditor 快的场景）。 */
  const pendingDocRef = useRef<string | null>(null);
  const [taskId, setTaskId] = useState<string | null>(null);
  const [fatal, setFatal] = useState<string | null>(null);
  const [booted, setBooted] = useState(false);
  /* ---- 方案 C 首屏门（2026-11-12）----：boot 后等「shell+首屏货架批」就绪
   * （api.whenSceneReady，4s 兜底）才揭编辑器——门期覆盖层带进度条；门后顶部
   * hairline 显示全量预取进度、拉满即淡出。task 模式不门（等任务产物有自己
   * 的进度卡，且热切换后清单会换）。 */
  const [gateOpen, setGateOpen] = useState(false);
  const gateOpenRef = useRef(false); // 轮询 effect 的同步读（state 闭包会过期）
  gateOpenRef.current = gateOpen;
  const [gatePct, setGatePct] = useState(0.05); // 门期（首屏批）进度
  const [assetPct, setAssetPct] = useState(0); // 门后（全量）进度
  const [hairlineDone, setHairlineDone] = useState(false);

  /* ---- 导出登录软门（2026-11-08 产品目标）----
   * 匿名用户可完整使用编辑器，点「📦 下载素材包」时要求登录：门（onExportGate）
   * 经 boot → createEditor 注入导出坞，只做「放不放行」的布尔裁决；被拦下时
   * 原地弹 SignInModal（不整页跳转，保住画布与未保存草稿）。登录 UI 全归本壳
   * ——vanilla 编辑器层零 React/auth 依赖（铁律）。
   * 判定读 userRef 而非闭包里的 user：boot 只在挂载时跑一次，闭包捕获的 user
   * 会过期（登录后仍 null）；ref 每渲染同步，登录成功（SignInForm 内部的
   * refresh() 已推新 user）后的下一次点击即放行。
   * 已知小竞态：auth 首帧拉取（loading）期 user 尚为 null，此刻点导出会对
   * 已登录用户误弹登录——窗口仅页面头几百毫秒且无害（关掉弹层再点即放行，
   * BlogPost 同款竞态在那边用服务端 401 规避；导出是纯前端动作没有 401 可用，
   * 按最小实现取舍）。 */
  const { user } = useAuth();
  const userRef = useRef(user);
  userRef.current = user;
  const [signInOpen, setSignInOpen] = useState(false);
  /** 注册覆盖层（2026-11-13）：登录弹窗 onRegister 切入；成功后关层回编辑器。 */
  const [registerOpen, setRegisterOpen] = useState(false);
  /** 弹层副文案随触发场景切换（导出/云保存共用一个 SignInModal）。 */
  const [signInDesc, setSignInDesc] = useState('Sign in to download your sticker pack');

  /** 云端保存（2026-11-08 云保存接线）：vanilla 层经 onCloudSave 钩子送来
   *  { docId, title, doc }——本壳负责登录门（未登录弹 SignInModal 并 reject
   *  中文原因，登录后再点一次）+ 本地档→云端项目 id 映射（localStorage，
   *  丢映射只多一次 POST，可重建）+ POST/PUT /api/v1/projects（契约：登录 +
   *  X-Workspace-Id，doc ≤5MB）。PUT 收 PROJECT_NOT_FOUND（云端被删）→ 删
   *  映射回退 POST 重建；其余错误原样抛给抽屉行内展示。 */
  const handleCloudSave = useCallback(
    async (payload: { docId: string; title: string; doc: unknown }) => {
      if (userRef.current === null) {
        setSignInDesc('Sign in to save your scene to the cloud');
        setSignInOpen(true);
        throw new Error('Please sign in first, then click "Save to Cloud" again');
      }
      const mapKey = 'ssm.cloudProjectMap';
      let map: Record<string, string> = {};
      try {
        map = JSON.parse(localStorage.getItem(mapKey) ?? '{}') as Record<string, string>;
      } catch {
        map = {}; // 坏数据重置
      }
      const cloudId = map[payload.docId];
      if (cloudId !== undefined) {
        try {
          await apiFetch(`/api/v1/projects/${encodeURIComponent(cloudId)}`, {
            method: 'PUT',
            body: { title: payload.title, doc: payload.doc },
          });
          return;
        } catch (err) {
          if (!isApiError(err, 'PROJECT_NOT_FOUND')) throw err;
          delete map[payload.docId]; // 云端已被删（他端删除）：回退 POST 重建
        }
      }
      const res = await apiFetch<{ id: string }>('/api/v1/projects', {
        method: 'POST',
        body: { title: payload.title, doc: payload.doc },
      });
      map[payload.docId] = res.id;
      localStorage.setItem(mapKey, JSON.stringify(map));
    },
    [],
  );

  /** 任务产物 ProjectDoc → applyProject 热切换（编辑器未就绪时排队）。
   *  session：kind:'import'（外部来源=生成产物）+ docId:null——草稿门语义，
   *  用户首次编辑（pushHistory）才建档入库；label/title 与模板启动同一套
   *  命名规则（labelFromProjectUrl）。 */
  const applyProjectDoc = useCallback(async (url: string) => {
    if (!editorRef.current) {
      pendingDocRef.current = url;
      return;
    }
    try {
      const { raw, resolved } = await loadProjectDoc(url);
      const label = labelFromProjectUrl(url);
      const session: EditorSessionPatch = {
        docId: null,
        rawDoc: raw, // 直通方案基底：作者 JSON 原样保留（快照时带回 crop/keyout）
        origin: { kind: 'import', url: new URL(url, location.href).href, label },
        title: label,
      };
      editorRef.current.applyProject(resolved, session);
    } catch (e) {
      setFatal(`Failed to load task output: ${e instanceof Error ? e.message : String(e)} (${url})`);
    }
  }, []);

  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;
    // 编辑器属主骨架：每次挂载全新节点（旧实例的节点级监听随旧节点消亡）。
    host.innerHTML = EDITOR_HOST_HTML;

    // URL 语义解析（本组件是全站唯一 URL 层，boot 不再读 location.search——
    // 见头注映射表）：空串视同未填（写了参数没给值 = 参数不存在）。
    const params = new URLSearchParams(window.location.search);
    const templateParam = params.get('template');
    const taskParam = params.get('task');
    const docParam = params.get('doc');

    let initialDoc: InitialDoc | undefined;
    if (templateParam !== null && templateParam !== '') {
      // 模板直开走新 API 端点（GET /api/v1/templates/{id}/project_doc，公开
      // 无登录——原 /templates/<id>/project.template.json 静态文件退役）。
      initialDoc = {
        kind: 'url',
        url: `/api/v1/templates/${encodeURIComponent(templateParam)}/project_doc`,
      };
    } else if (taskParam !== null && taskParam !== '') {
      setTaskId(taskParam);
      // 任务等待期先以 demo 启动（显式 initialDoc ⇒ boot 跳过 lastDocId 恢复
      // ——别让旧文档在等待页诈尸），产物终态由 applyProjectDoc 热切换。
      initialDoc = { kind: 'url', url: DEFAULT_PROJECT_URL };
    } else if (docParam !== null && docParam !== '') {
      initialDoc = { kind: 'library', docId: docParam };
    }

    let alive = true;
    (async () => {
      const api = await boot({
        isAlive: () => alive,
        initialDoc,
        // 导出前置门：已登录放行；匿名弹登录并中止本次导出（不做自动续导——
        // 登录成功关弹层后用户再点一次导出即可，保持最小）
        onExportGate: () => {
          if (userRef.current !== null) return true;
          setSignInDesc('Sign in to download your sticker pack');
          setSignInOpen(true);
          return false;
        },
        // 云端保存钩子（2026-11-08）：抽屉「☁ 云端保存」→ 登录门 + projects API
        onCloudSave: handleCloudSave,
      });
      if (!alive) return; // 护栏放弃（boot 不绑事件不动 DOM），本轮直接作废
      editorRef.current = api;
      // api=null（模板加载失败，错误卡已进 #stage）也收 loading 卡，让错误卡露出来
      setBooted(true);
      // 方案 C 门：task 模式/加载失败不门（task 进度卡自管 + 热切换换清单；
      // 判定用局部 taskParam——闭包里的 taskId 此刻还是旧值）
      const isTaskMode = taskParam !== null && taskParam !== '';
      if (api !== null && !isTaskMode) {
        void api.whenSceneReady().then(() => {
          if (alive) setGateOpen(true);
        });
      } else {
        setGateOpen(true);
      }
      // 进度卡若已抢先报终态，这里补上排队的热切换。
      const pending = pendingDocRef.current;
      if (pending) {
        pendingDocRef.current = null;
        void applyProjectDoc(pending);
      }
    })();

    return () => {
      alive = false;
      // SPA 路由切换不触发 pagehide：debounce 保活可能还压着最后一次编辑，
      // 卸载前直通 flush（best-effort，存储降级时内部 no-op）。
      void editorRef.current?.flushNow().catch(() => {});
      editorRef.current = null;
      pendingDocRef.current = null;
      host.replaceChildren(); // 拆除编辑器属主 DOM（节点级监听随之失效）
    };
  }, [applyProjectDoc, handleCloudSave]);

  /* 方案 C 进度轮询（门期：首屏批 settled/12 → gatePct；门后：全量
   * settled/registered → assetPct，拉满后 800ms 收 hairline）。250ms 轮询
   * 替代订阅——读的是同步计数快照，成本可忽略；alive 守卫随 effect 清理。 */
  useEffect(() => {
    const api = editorRef.current;
    if (api === null) return;
    let stop = false;
    const tick = window.setInterval(() => {
      if (stop) return;
      const p = api.assetProgress();
      if (!gateOpenRef.current) {
        const denom = Math.min(FIRST_SPRITE_BATCH, Math.max(1, p.registered));
        setGatePct(Math.min(0.98, 0.05 + 0.95 * (p.settled / denom)));
      } else {
        const full = p.registered > 0 ? Math.min(1, p.settled / p.registered) : 1;
        setAssetPct(full);
        if (full >= 1) {
          window.setTimeout(() => {
            if (!stop) setHairlineDone(true);
          }, 800);
        }
      }
    }, 250);
    return () => {
      stop = true;
      window.clearInterval(tick);
    };
  }, [booted]);

  return (
    <div className="ls-editor">
      <div id="statusbar">
        {/* 返回首页（2026-11-11）：undo/redo 同族圆钮，复用 .round-btn 与 coarse
            44px 热区；2026-11-23 起整页跳 /（首页是 SSR/static + Loader 页，
            SPA 导航会丢 props → 只出 1 个 mock 模板，原因见上方注释）。 */}
        <button
          type="button"
          className="round-btn"
          id="btn-home"
          title="Back to Home"
          onClick={() => window.location.assign('/')}
        >
          ⌂
        </button>
        <button type="button" className="round-btn" id="btn-undo" title="Undo (Ctrl+Z)">
          ↩
        </button>
        <button type="button" className="round-btn" id="btn-redo" title="Redo (Ctrl+Y)">
          ↪
        </button>
        {/* 当前场景名药丸（2026-11-08 多文档库）：libraryDrawer.setDocTitle 直刷
            （null = 未入库草稿 → 「未命名场景」），点击同入口钮开场景库抽屉；
            样式走 library-drawer.css（小药丸、墨色、虚线底边提示可点） */}
        <span id="doc-label" title="Current scene · Click to open My Scenes" />
        {/* 视图缩放 % 药丸（2026-11-09 P1 三件套）：main.ts updateStatusbar 直刷
            textContent + 按 id 绑 click（重置视口，键盘 0 同入口）——undo/redo
            圆钮同款"React 渲染、vanilla 壳接管"模式；样式同族见 editor-page.css */}
        <button type="button" id="view-pill" title="Reset view (zoom/pan back to default)">
          100%
        </button>
        {/* 缩放 ± 钮（2026-11-11 用户需求）：与滚轮同一步长（exp ±0.15 ≈ 一格
            滚轮），锚点=视口中心；main.ts 按 id 绑 click（view-pill 同模式） */}
        <button type="button" className="view-zoom-btn" id="view-zoom-out" title="Zoom out">
          −
        </button>
        <button type="button" className="view-zoom-btn" id="view-zoom-in" title="Zoom in">
          +
        </button>
        <span style={{ flex: 1 }} />
        {taskId && (
          <TaskProgressCard
            taskId={taskId}
            onProjectDoc={(url) => void applyProjectDoc(url)}
            onFailed={(status) =>
              setFatal(
                status === 'canceled'
                  ? 'Generation canceled.'
                  // P2 审计修复：onFailed 只在 failed/canceled 触发；partial 是
                  // 成功路径（部分贴纸缺失由 manifest missingReason 呈现），
                  // 原文案描述错了状态。
                  : 'Task failed. Please go back to the template page and try again.',
              )
            }
          />
        )}
      </div>
      <div ref={hostRef} className="ls-editor-host" />
      {/* 方案 C 门覆盖层（2026-11-12）：boot 后、素材首屏批就绪前盖住编辑器
          （米白底 + 进度条），门开即揭——编辑器在覆盖层下照常渐进渲染作兜底。 */}
      {booted && !gateOpen && !fatal && (
        <div className="editor-gate" role="status" aria-label="Loading sticker assets">
          <div className="editor-gate-bar">
            <div className="editor-gate-fill" style={{ width: `${Math.round(gatePct * 100)}%` }} />
          </div>
          <div className="editor-gate-text">Preparing stickers…</div>
        </div>
      )}
      {/* 门后 hairline：全量预取进度（顶部细条），拉满 100% 后淡出收起 */}
      {gateOpen && !hairlineDone && !fatal && (
        <div
          className="editor-hairline"
          style={{ width: `${Math.max(4, Math.round(assetPct * 100))}%` }}
        />
      )}
      {fatal && (
        <div className="editor-error-card" role="alert">
          {fatal}
        </div>
      )}
      {!booted && !fatal && (
        <div className="editor-error-card" aria-live="polite">
          Loading editor…
        </div>
      )}
      {/* 导出登录软门的弹层：onSuccess 必须传（缺省 = 成功后整页硬跳转 /app，
          会炸掉画布与在途编辑）——接管成功语义只关弹层；auth 的 user 已由
          SignInForm 内部的 refresh() 推新，userRef 下次点击即放行。
          【2026-11-13】onRegister：点 "Create account" 不再整页跳 /register
          （会关弹层、丢画布状态）——原地切换为注册弹窗（ui 2.9.0 prop）。 */}
      {signInOpen && (
        <Suspense fallback={null}>
          <SignInModal
            open={signInOpen && !registerOpen}
            onOpenChange={(o) => { setSignInOpen(o); if (!o) setRegisterOpen(false); }}
            onSuccess={() => { setSignInOpen(false); setRegisterOpen(false); }}
            onRegister={() => setRegisterOpen(true)}
            title="Sign in to continue"
            description={signInDesc}
          />
        </Suspense>
      )}
      {/* 注册覆盖层（登录弹窗 onRegister 切入）：RegisterPage 全屏形态。
          onSuccess（注册成功即登录）关覆盖层回编辑器——画布状态在内存不丢，
          user 已由内部 refresh() 推新。 */}
      {registerOpen && (
        <Suspense fallback={null}>
          <div className="fixed inset-0 z-[70] overflow-auto bg-background">
            <RegisterOverlay onSuccess={() => setRegisterOpen(false)} loginPath="/login" />
          </div>
        </Suspense>
      )}
    </div>
  );
}

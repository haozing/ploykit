import { useCallback, useEffect, useRef, useState } from 'react';
import { useSEO } from '@ploykit/hooks';
import {
  DEFAULT_PROJECT_URL,
  boot,
  labelFromProjectUrl,
} from '../editor/boot';
import { loadProjectDoc } from '../editor/project';
import type { EditorApi, EditorSessionPatch } from '../editor/main';
import { TaskProgressCard } from '../editor/TaskProgressCard';
import '../editor/editor-page.css';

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
 *   3. 启动链路走 editor/boot（原独立页启动入口，同一实现零分叉——?doc= 库内
 *      文档、lastDocId 恢复、?project=/?shell= 模板、缺省 demo 的全套语义与
 *      降级路径都收口在 boot 内；isAlive 护栏挡 StrictMode 双挂载竞态）：
 *        ?task=<taskId>  任务模式：boot({ forceTemplateUrl: demo }) 先以缺省
 *                        demo 场景启动（不做 lastDocId 恢复——旧壳行为对齐，
 *                        别让旧文档在等待页诈尸），进度卡 2s 轮询 + WS 加速
 *                        对账，终态后取任务产出的 ProjectDoc 走
 *                        EditorApi.applyProject(resolved, session) 热切换填充
 *                        侧边栏（docs/09 §4.3 / D5：编辑器核心零改码）；
 *        其余参数         与独立页逐字一致（见 boot 模块头注释）。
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
    <h3>✨ 摆放</h3>
    <div class="io-row">
      <button class="panel-action" id="btn-layer-top">📌 置顶</button>
      <button class="panel-action" id="btn-layer-bottom">📉 置底</button>
      <button class="panel-action" id="btn-flip" title="水平镜像翻转 (F)">⇋ 翻转</button>
      <button class="panel-action" id="btn-delete" title="删除选中物品 (Delete)">🗑 删除</button>
      <button class="panel-action" id="btn-library">🗂 我的场景</button>
    </div>
  </div>
  <div id="stage">
    <canvas id="cv"></canvas>
  </div>
</div>
<div id="export-dock-root"></div>
<div id="library-drawer-root"></div>`;

/** 原壳的展示字体（Baloo 2 / Nunito）；幂等注入，失败静默回落系统字体。 */
function ensureEditorFonts(): void {
  if (document.getElementById('ls-editor-fonts')) return;
  const link = document.createElement('link');
  link.id = 'ls-editor-fonts';
  link.rel = 'stylesheet';
  link.href =
    'https://fonts.googleapis.com/css2?family=Baloo+2:wght@600;700;800&family=Nunito:wght@700;800;900&display=swap';
  document.head.appendChild(link);
}

export function EditorPage() {
  // CSR 页无 SEO 价值（docs/09 §7.4：robots Disallow /editor 由 Go 侧挂载）；
  // useSEO 只在水合后把标题更新到位。
  useSEO({ title: '编辑器 · 叠景贴纸' });

  const hostRef = useRef<HTMLDivElement>(null);
  const editorRef = useRef<EditorApi | null>(null);
  /** 任务终态先于编辑器就绪时的排队 URL（对账比 createEditor 快的场景）。 */
  const pendingDocRef = useRef<string | null>(null);
  const [taskId, setTaskId] = useState<string | null>(null);
  const [fatal, setFatal] = useState<string | null>(null);
  const [booted, setBooted] = useState(false);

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
      setFatal(`任务产物加载失败：${e instanceof Error ? e.message : String(e)}（${url}）`);
    }
  }, []);

  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;
    ensureEditorFonts();
    // 编辑器属主骨架：每次挂载全新节点（旧实例的节点级监听随旧节点消亡）。
    host.innerHTML = EDITOR_HOST_HTML;

    const taskParam = new URLSearchParams(window.location.search).get('task');
    if (taskParam) setTaskId(taskParam);

    let alive = true;
    (async () => {
      const api = await boot({
        isAlive: () => alive,
        forceTemplateUrl: taskParam ? DEFAULT_PROJECT_URL : undefined,
      });
      if (!alive) return; // 护栏放弃（boot 不绑事件不动 DOM），本轮直接作废
      editorRef.current = api;
      // api=null（模板加载失败，错误卡已进 #stage）也收 loading 卡，让错误卡露出来
      setBooted(true);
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
  }, [applyProjectDoc]);

  return (
    <div className="ls-editor">
      <div id="statusbar">
        <button type="button" className="round-btn" id="btn-undo" title="撤销 (Ctrl+Z)">
          ↩
        </button>
        <button type="button" className="round-btn" id="btn-redo" title="重做 (Ctrl+Y)">
          ↪
        </button>
        {/* 当前场景名药丸（2026-11-08 多文档库）：libraryDrawer.setDocTitle 直刷
            （null = 未入库草稿 → 「未命名场景」），点击同入口钮开场景库抽屉；
            样式走 library-drawer.css（小药丸、墨色、虚线底边提示可点） */}
        <span id="doc-label" title="当前场景 · 点击打开场景库" />
        <span style={{ flex: 1 }} />
        {taskId && (
          <TaskProgressCard
            taskId={taskId}
            onProjectDoc={(url) => void applyProjectDoc(url)}
            onFailed={(status) =>
              setFatal(
                status === 'canceled'
                  ? '生成任务已取消。'
                  // P2 审计修复：onFailed 只在 failed/canceled 触发；partial 是
                  // 成功路径（部分贴纸缺失由 manifest missingReason 呈现），
                  // 原文案描述错了状态。
                  : '任务失败，请返回模板页重试。',
              )
            }
          />
        )}
      </div>
      <div ref={hostRef} className="ls-editor-host" />
      {fatal && (
        <div className="editor-error-card" role="alert">
          {fatal}
        </div>
      )}
      {!booted && !fatal && (
        <div className="editor-error-card" aria-live="polite">
          编辑器加载中…
        </div>
      )}
    </div>
  );
}

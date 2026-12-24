import '@testing-library/jest-dom/vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { WorkspaceContext, type PKWorkspace } from '@ploykit/hooks';
import { RouterTestHarness } from '@ploykit/ui/router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { VideoComponentsPage } from './VideoComponentsPage';

/**
 * 组件工作流 UI 契约（plan Task 18 Step 1）：导入→编译→替换流程、custom
 * 源 AdoptIR 门禁、目录可用性真值展示。
 */

const workspace = (perms: string[]): PKWorkspace => ({
  id: 'ws-1',
  slug: 'acme',
  name: 'Acme',
  plan_code: 'free',
  created_at: '2026-01-01T00:00:00Z',
  role: 'member',
  role_perms: perms,
});

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  return render(
    <QueryClientProvider client={qc}>
      <WorkspaceContext.Provider value={{ current: workspace(['video:read', 'video:write']), switchTo: () => {}, clear: () => {} }}>
        <RouterTestHarness initialEntries={['/components']}>
          <VideoComponentsPage />
        </RouterTestHarness>
      </WorkspaceContext.Provider>
    </QueryClientProvider>,
  );
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

const CATALOG = {
  items: [
    {
      definition: {
        ref: 'hero-title@1', kind: 'node', inputSchema: {}, variants: {},
        capabilities: ['text', 'affine-transform'], events: ['enter'], anchors: [],
      },
      available: true,
      variants: [
        { variantHash: 'h1', style: 'midnight', viewport: { width: 1080, height: 1920 }, fps: 30, available: true },
      ],
    },
    {
      definition: {
        ref: 'player@1', kind: 'node', inputSchema: {}, variants: {},
        capabilities: ['video-playback'], events: [], anchors: [],
      },
      available: false,
      reason: 'requires non-goal capability video-frame-sampling',
      variants: [],
    },
  ],
}

/** P1-10 编译结果 fixture：born draft 变体，评审 fail（checks + 证据图）。 */
const COMPILED_VARIANT = {
  variantHash: 'v-compiled-hash',
  status: 'draft',
  artifactKind: 'node-bundle',
  style: { name: 'midnight@1' },
  review: {
    status: 'fail',
    checks: [
      { code: 'CONTACT_SHEET_VALID_PNG', status: 'fail', message: '拼接结果不是合法 PNG', ref: 'contact-sheet' },
      { code: 'MOTION_STRIP_FRAMES', status: 'pass', message: '' },
    ],
    images: { 'contact-sheet': 'video/ws-1/components/c/contact.png', 'motion-strip': 'video/ws-1/components/c/motion.png' },
  },
}

/** P1-10 单包 fixture（导出响应 / 导入请求体共用）。 */
const BUNDLE = {
  bundleVersion: 2,
  source: { definitionRef: 'hero-title@1', kind: 'node', inputs: {}, context: { algorithmSetVersion: 'v9', seed: 7 } },
  variants: [{ variantHash: 'v-bundle-hash', status: 'published', artifactKind: 'node-bundle' }],
  assets: [],
}

/** P1-10 导入结果 fixture（一次导入完成 source+variants 绑定）。 */
const IMPORT_RESULT = {
  source: { definitionRef: 'hero-title@1', kind: 'node', inputs: {}, context: { algorithmSetVersion: 'v9', seed: 7 } },
  variants: [COMPILED_VARIANT],
}

/** P1-10 项目详情 fixture：handleGet 现返回作者真值三态（初始化提示用）。 */
const PROJECT_DETAIL = {
  project: { id: 'p1', title: '演示', script: '', version: 6, updated_at: '2026-12-01T00:00:00Z' },
  ir: { meta: { fps: 30, width: 1080, height: 1920, durationSec: 5 }, script: '', words: [], effects: [], elements: [] },
  version: 6,
  source_status: 'custom',
  source_hash: 'abc123def456',
  has_spec: true,
}

beforeEach(() => {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
    if (url === '/config') return json({ csrf_token: 'csrf' })
    if (url === '/api/video/components' && (init?.method ?? 'GET') === 'GET') {
      return json(CATALOG)
    }
    if (url === '/api/video/projects/p1/components/hero/variant' && init?.method === 'PUT') {
      return json({ version: 6, element_id: 'hero', variant_id: 'var-2' })
    }
    if (url === '/api/video/projects/p1/scene/adopt' && init?.method === 'POST') {
      return json({ scene: { sourceHash: 'adopted' } })
    }
    return json({ error: 'E_NOT_FOUND', message: 'not found' }, 404)
  }))
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('VideoComponentsPage', () => {
  it('renders the unified catalog with honest availability', async () => {
    mount()
    expect(await screen.findByTestId('catalog-hero-title@1')).toBeInTheDocument()
    expect(await screen.findByTestId('catalog-player@1')).toBeInTheDocument()
    expect(screen.getByText('可用')).toBeInTheDocument()
    expect(screen.getByText(/requires non-goal capability/)).toBeInTheDocument()
  })

  it('replaces an embedded component and reports the new project version', async () => {
    mount()
    fireEvent.change(await screen.findByLabelText('项目 ID'), { target: { value: 'p1' } })
    fireEvent.change(screen.getByLabelText('元素 ID（node 元素）'), { target: { value: 'hero' } })
    fireEvent.change(screen.getByLabelText('目标变体 ID（published）'), { target: { value: 'var-2' } })
    fireEvent.click(screen.getByRole('button', { name: '替换' }))
    expect(await screen.findByText(/组件已替换（项目版本 6）/)).toBeInTheDocument()
  })

  it('routes a source conflict to the AdoptIR action', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
      if (url === '/config') return json({ csrf_token: 'csrf' })
      if (url === '/api/video/components') return json(CATALOG)
      if (url?.includes('/variant') && init?.method === 'PUT') {
        return json({ error: 'E_SCENE_SOURCE_CONFLICT', message: '当前 IR 已被专家模式修改' }, 409)
      }
      if (url?.includes('/scene')) {
        // eslint-disable-next-line no-console
        console.log('ADOPT_URL_HIT:', url, init?.method)
        return json({ scene: { sourceHash: 'adopted' } })
      }
      return json({ error: 'E_NOT_FOUND', message: 'not found' }, 404)
    }))
    mount()
    fireEvent.change(await screen.findByLabelText('项目 ID'), { target: { value: 'p1' } })
    fireEvent.change(screen.getByLabelText('元素 ID（node 元素）'), { target: { value: 'hero' } })
    fireEvent.change(screen.getByLabelText('目标变体 ID（published）'), { target: { value: 'var-2' } })
    fireEvent.click(screen.getByRole('button', { name: '替换' }))
    expect(await screen.findByText(/请先采用为新的 SceneSpec/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /采用当前 IR（AdoptIR）/ })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /采用当前 IR（AdoptIR）/ }))
    expect(await screen.findByText(/已采纳当前 IR/)).toBeInTheDocument()
  })

  it('surfaces a version conflict with a refresh action hint', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
      if (url === '/config') return json({ csrf_token: 'csrf' })
      if (url === '/api/video/components') return json(CATALOG)
      if (url?.includes('/variant') && init?.method === 'PUT') {
        return json({ error: 'E_VIDEO_VERSION_CONFLICT', message: 'expected version mismatch' }, 409)
      }
      return json({ error: 'E_NOT_FOUND', message: 'not found' }, 404)
    }))
    mount()
    fireEvent.change(await screen.findByLabelText('项目 ID'), { target: { value: 'p1' } })
    fireEvent.change(screen.getByLabelText('元素 ID（node 元素）'), { target: { value: 'hero' } })
    fireEvent.change(screen.getByLabelText('目标变体 ID（published）'), { target: { value: 'var-2' } })
    fireEvent.click(screen.getByRole('button', { name: '替换' }))
    expect(await screen.findByText(/刷新页面拿最新版本/)).toBeInTheDocument()
  })

  // ---- P1-10：handleGet 的作者真值三态 → 页面初始化提示 ----

  it('initializes the three-state source hint from the project detail (source_status/source_hash)', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
      if (url === '/config') return json({ csrf_token: 'csrf' })
      if (url === '/api/video/components') return json(CATALOG)
      if (url === '/api/video/projects/p1') return json(PROJECT_DETAIL)
      return json({ error: 'E_NOT_FOUND', message: 'not found' }, 404)
    }))
    mount()
    fireEvent.change(await screen.findByLabelText('项目 ID'), { target: { value: 'p1' } })
    expect(await screen.findByTestId('source-state-hint')).toHaveTextContent('custom')
    expect(screen.getByTestId('source-state-hint')).toHaveTextContent('abc123def456')
  })

  // ---- P1-10：restore=true 恢复旧变体（审计回滚） ----

  it('sends restore:true and reports the audited rollback', async () => {
    const puts: { url: string; body: Record<string, unknown> }[] = []
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
      if (url === '/config') return json({ csrf_token: 'csrf' })
      if (url === '/api/video/components') return json(CATALOG)
      if (url === '/api/video/projects/p1/components/hero/variant' && init?.method === 'PUT') {
        puts.push({ url, body: JSON.parse(String(init.body)) })
        return json({ version: 7, element_id: 'hero', variant_id: 'var-old', restored: true })
      }
      return json({ error: 'E_NOT_FOUND', message: 'not found' }, 404)
    }))
    mount()
    fireEvent.change(await screen.findByLabelText('项目 ID'), { target: { value: 'p1' } })
    fireEvent.change(screen.getByLabelText('元素 ID（node 元素）'), { target: { value: 'hero' } })
    fireEvent.change(screen.getByLabelText('目标变体 ID（published）'), { target: { value: 'var-old' } })
    fireEvent.click(screen.getByRole('checkbox', { name: /恢复旧变体（restore=true/ }))
    const restoreBtn = await screen.findByRole('button', { name: '恢复旧变体' })
    fireEvent.click(restoreBtn)
    expect(await screen.findByText(/已恢复旧变体（审计 video.component.restored/)).toBeInTheDocument()
    expect(puts).toHaveLength(1)
    expect(puts[0]!.body.restore).toBe(true)
    expect(puts[0]!.body.variant_id).toBe('var-old')
  })

  // ---- P1-10：Source/Style/Viewport/FPS 编译 ----

  it('compiles a source/style/viewport/fps combination into a born-draft variant', async () => {
    const posts: { url: string; body: Record<string, unknown> }[] = []
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
      if (url === '/config') return json({ csrf_token: 'csrf' })
      if (url === '/api/video/components' && (init?.method ?? 'GET') === 'GET') return json(CATALOG)
      if (url === '/api/video/components/compile' && init?.method === 'POST') {
        posts.push({ url, body: JSON.parse(String(init.body)) })
        return json(COMPILED_VARIANT, 201)
      }
      return json({ error: 'E_NOT_FOUND', message: 'not found' }, 404)
    }))
    mount()
    fireEvent.change(await screen.findByLabelText('Source JSON'), {
      target: { value: '{"definitionRef":"hero-title@1","kind":"node","inputs":{},"context":{"algorithmSetVersion":"v9","seed":7}}' },
    })
    fireEvent.change(screen.getByLabelText('Style JSON'), { target: { value: '{"name":"midnight@1"}' } })
    fireEvent.change(screen.getByLabelText('视口宽'), { target: { value: '1080' } })
    fireEvent.change(screen.getByLabelText('视口高'), { target: { value: '1920' } })
    fireEvent.change(screen.getByLabelText('FPS'), { target: { value: '30' } })
    fireEvent.click(screen.getByRole('button', { name: '编译' }))
    expect(await screen.findByTestId('variant-row-v-compiled-hash')).toBeInTheDocument()
    expect(await screen.findByText(/编译完成（variantHash v-compiled-hash，状态 draft）/)).toBeInTheDocument()
    expect(posts).toHaveLength(1)
    expect(posts[0]!.body.viewport).toEqual({ width: 1080, height: 1920 })
    expect(posts[0]!.body.fps).toBe(30)
  })

  // ---- P1-10：评审查看（checks 列表 + 证据图 keys） ----

  it('renders the review report (checks list + evidence image keys) on the variant row', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
      if (url === '/config') return json({ csrf_token: 'csrf' })
      if (url === '/api/video/components' && (init?.method ?? 'GET') === 'GET') return json(CATALOG)
      if (url === '/api/video/components/compile' && init?.method === 'POST') {
        return json(COMPILED_VARIANT, 201)
      }
      return json({ error: 'E_NOT_FOUND', message: 'not found' }, 404)
    }))
    mount()
    fireEvent.change(await screen.findByLabelText('Source JSON'), { target: { value: '{"definitionRef":"hero-title@1"}' } })
    fireEvent.change(screen.getByLabelText('Style JSON'), { target: { value: '{"name":"midnight@1"}' } })
    fireEvent.click(screen.getByRole('button', { name: '编译' }))
    expect(await screen.findByTestId('variant-row-v-compiled-hash')).toBeInTheDocument()
    // 评审三要素：整体结论、逐项检查、证据图 keys
    expect(screen.getByTestId('review-fail')).toHaveTextContent('未通过')
    const checks = screen.getAllByTestId('review-check')
    expect(checks).toHaveLength(2)
    expect(checks[0]).toHaveTextContent('CONTACT_SHEET_VALID_PNG')
    expect(checks[0]).toHaveTextContent('拼接结果不是合法 PNG')
    expect(screen.getByTestId('review-images')).toHaveTextContent('contact-sheet')
    expect(screen.getByTestId('review-images')).toHaveTextContent('motion-strip')
  })

  // ---- P1-10：单包导入 / 导出 ----

  it('exports a single bundle (preview shown) and imports one back (source + variants bound)', async () => {
    const methods: Record<string, string[]> = {}
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
      const method = init?.method ?? 'GET'
      methods[method] = [...(methods[method] ?? []), url]
      if (url === '/config') return json({ csrf_token: 'csrf' })
      if (url === '/api/video/components' && method === 'GET') return json(CATALOG)
      if (url === '/api/video/components/var-9/export' && method === 'GET') return json(BUNDLE)
      if (url === '/api/video/components/import' && method === 'POST') {
        expect(JSON.parse(String(init.body)).bundleVersion).toBe(2)
        return json(IMPORT_RESULT, 201)
      }
      return json({ error: 'E_NOT_FOUND', message: 'not found' }, 404)
    }))
    mount()
    // 导出：填变体 ID → 导出 → 预览出现完整单包
    fireEvent.change(await screen.findByLabelText('导出变体 ID'), { target: { value: 'var-9' } })
    fireEvent.click(screen.getByRole('button', { name: '导出' }))
    const preview = await screen.findByTestId('export-preview')
    expect(preview).toHaveTextContent('"bundleVersion": 2')
    expect(await screen.findByText(/单包已导出（bundleVersion 2/)).toBeInTheDocument()
    // 导入：粘贴刚导出的单包 JSON → 一次导入完成 source+variants 绑定
    fireEvent.change(screen.getByLabelText('导入单包 JSON（粘贴）'), { target: { value: JSON.stringify(BUNDLE) } })
    fireEvent.click(screen.getByRole('button', { name: '导入' }))
    const result = await screen.findByTestId('import-result')
    expect(result).toHaveTextContent('hero-title@1')
    expect(result).toHaveTextContent('1 个变体')
    expect(screen.getByTestId('variant-row-v-compiled-hash')).toBeInTheDocument()
    expect(methods.POST).toContain('/api/video/components/import')
  })

  // ---- P1-10：SceneSpec 提交区（plan → custom 冲突 → adopt） ----

  it('plans a pasted SceneSpec and routes the custom conflict to AdoptIR', async () => {
    const posts: { url: string; body: Record<string, unknown> }[] = []
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
      if (url === '/config') return json({ csrf_token: 'csrf' })
      if (url === '/api/video/components') return json(CATALOG)
      if (url === '/api/video/projects/p1') return json(PROJECT_DETAIL)
      if (url === '/api/video/projects/p1/scene' && init?.method === 'POST') {
        posts.push({ url, body: JSON.parse(String(init.body)) })
        return json({ error: 'E_SCENE_SOURCE_CONFLICT', message: 'project IR was modified outside the scene spec' }, 409)
      }
      if (url === '/api/video/projects/p1/scene/adopt' && init?.method === 'POST') {
        return json({ scene: { sourceHash: 'adopted' } })
      }
      return json({ error: 'E_NOT_FOUND', message: 'not found' }, 404)
    }))
    mount()
    fireEvent.change(await screen.findByLabelText('项目 ID'), { target: { value: 'p1' } })
    fireEvent.change(screen.getByLabelText('SceneSpec JSON'), {
      target: { value: '{"schemaVersion":1,"meta":{"fps":30,"width":1080,"height":1920,"durationSec":5},"elements":[]}' },
    })
    fireEvent.click(screen.getByRole('button', { name: '按 SceneSpec 重编译（plan）' }))
    // custom 冲突 → 具体动作：先采用
    expect(await screen.findByText(/请先采用为新的 SceneSpec/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /采用当前 IR（AdoptIR）/ }))
    expect(await screen.findByText(/已采纳当前 IR/)).toBeInTheDocument()
    expect(posts).toHaveLength(1)
    expect(posts[0]!.body.scene).toEqual({ schemaVersion: 1, meta: { fps: 30, width: 1080, height: 1920, durationSec: 5 }, elements: [] })
  })

  it('reports the synced source_status after a successful plan', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
      if (url === '/config') return json({ csrf_token: 'csrf' })
      if (url === '/api/video/components') return json(CATALOG)
      if (url === '/api/video/projects/p1/scene' && init?.method === 'POST') {
        return json({ ir: { meta: {} }, source_status: 'synced' })
      }
      return json({ error: 'E_NOT_FOUND', message: 'not found' }, 404)
    }))
    mount()
    fireEvent.change(await screen.findByLabelText('项目 ID'), { target: { value: 'p1' } })
    fireEvent.change(screen.getByLabelText('SceneSpec JSON'), { target: { value: '{"schemaVersion":1,"elements":[]}' } })
    fireEvent.click(screen.getByRole('button', { name: '按 SceneSpec 重编译（plan）' }))
    expect(await screen.findByText(/source_status=synced/)).toBeInTheDocument()
  })
})

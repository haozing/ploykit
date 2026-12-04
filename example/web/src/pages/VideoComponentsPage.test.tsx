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
})

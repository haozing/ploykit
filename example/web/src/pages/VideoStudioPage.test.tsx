import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { WorkspaceContext, type PKWorkspace } from '@ploykit/hooks'
import { RouterTestHarness } from '@ploykit/ui/router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { VideoStudioPage } from './VideoStudioPage'

/**
 * 工作室页测试：① 权限门控（无 video:render → 渲染按钮 disabled）；
 * ② P1-10 lineage 面板——GET 详情的 source_status/source_hash/has_spec
 * 驱动「作者真值」小面板（有 spec 显示三态+哈希；无 spec 显示 legacy 提示）；
 * ③ 保存 409 乐观锁——草稿保留与显式覆盖/放弃。
 */

vi.mock('../ws', () => {
  const noop = () => () => {}
  const client = {
    status: 'idle',
    connect: () => {},
    close: () => {},
    on: noop,
    onStatus: noop,
    subscribe: noop,
  }
  return { wsClient: client, setWsWorkspace: () => {} }
})

const IR = {
  version: 1,
  meta: { fps: 30, width: 1080, height: 1920, durationSec: 5 },
  script: '第一段文案\n\n第二段文案',
  words: [
    { index: 0, text: '第一段', start: 0, end: 0.5, source: 'estimated' },
    { index: 1, text: '第二段', start: 0.6, end: 1.1, source: 'estimated' },
  ],
  effects: [],
  elements: [],
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

let serverVersion = 1
let serverScript = IR.script
const putBodies: Array<{ ir: typeof IR; expected_version: number }> = []

const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
  const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
  const method = (init?.method ?? 'GET').toUpperCase()
  if (url === '/config') return json({ csrf_token: 'test-csrf-token' })
  if (url === '/api/video/projects/p1' && method === 'GET') {
    return json({
      project: {
        id: 'p1', title: '演示项目', script: serverScript,
        version: serverVersion, updated_at: '2026-11-01T00:00:00Z',
      },
      ir: { ...IR, version: serverVersion, script: serverScript },
      version: serverVersion,
      source_status: 'synced',
      source_hash: 'abcdef012345',
      has_spec: true,
    })
  }
  if (url === '/api/video/projects/p1/ir' && method === 'PUT') {
    const body = JSON.parse(String(init.body)) as { ir: typeof IR; expected_version: number }
    putBodies.push(body)
    if (body.expected_version !== serverVersion) {
      return json(
        { error: 'E_VIDEO_VERSION_CONFLICT', message: 'version conflict', details: { current_version: serverVersion } },
        409,
      )
    }
    serverVersion += 1
    serverScript = body.ir.script
    return json({ version: serverVersion })
  }
  if (url === '/api/video/projects/p1/renders') return json({ items: [] })
  return json({ error: 'E_NOT_FOUND', message: 'not found' }, 404)
})

const ws = (perms: string[]): PKWorkspace => ({
  id: 'ws-1',
  slug: 'acme',
  name: 'Acme',
  plan_code: 'free',
  created_at: '2026-01-01T00:00:00Z',
  role: 'member',
  role_perms: perms,
})

function mount(perms: string[]) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } })
  return render(
    <QueryClientProvider client={qc}>
      <WorkspaceContext.Provider value={{ current: ws(perms), switchTo: () => {}, clear: () => {} }}>
        <RouterTestHarness initialEntries={['/studio/p1']}>
          <VideoStudioPage projectId="p1" />
        </RouterTestHarness>
      </WorkspaceContext.Provider>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  fetchMock.mockClear()
  serverVersion = 1
  serverScript = IR.script
  putBodies.length = 0
  vi.stubGlobal('fetch', fetchMock)
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('VideoStudioPage 权限门控', () => {
  it('无 video:render（member）→ 渲染按钮 disabled，并给出权限说明', async () => {
    mount(['video:read', 'video:write'])
    expect(await screen.findByText('演示项目')).toBeInTheDocument()

    const renderBtn = screen.getByRole('button', { name: /^渲染$/ })
    expect(renderBtn).toBeDisabled()
    expect(renderBtn).toHaveAttribute('title', '渲染需要管理员/所有者权限')
    // 说明文字对读屏/视觉用户都可见——不是把按钮藏掉
    expect(screen.getByText(/渲染需要管理员\/所有者权限/)).toBeInTheDocument()
    // 有 video:write，保存/上传入口保持可用
    expect(screen.getByRole('button', { name: /上传素材/ })).toBeEnabled()
  })

  it('有 video:render → 渲染按钮可用', async () => {
    mount(['video:read', 'video:write', 'video:render'])
    expect(await screen.findByText('演示项目')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^渲染$/ })).toBeEnabled()
  })
})

describe('VideoStudioPage 保存冲突（409 乐观锁）', () => {
  it('409 不清空草稿：草稿保留 + 冲突操作条出现；显式覆盖以最新 version 为基准重试', async () => {
    mount(['video:read', 'video:write'])
    expect(await screen.findByText('演示项目')).toBeInTheDocument()

    const textarea = screen.getByPlaceholderText(/输入口播脚本/)
    fireEvent.change(textarea, { target: { value: '我的未保存草稿' } })
    // 服务端在保存前被别人推进到 v2（返回 409；UI 仍以为自己基于 v1）
    serverVersion = 2
    serverScript = '远端最新文案'
    fireEvent.click(screen.getByRole('button', { name: '保存' }))

    await waitFor(() => expect(putBodies).toHaveLength(1))

    // 冲突后草稿仍在编辑框里，远端新文案没有覆盖它
    expect(await screen.findByRole('alert')).toHaveTextContent('v2')
    expect(screen.getByPlaceholderText(/输入口播脚本/)).toHaveValue('我的未保存草稿')
    expect(screen.getByRole('button', { name: '以我的草稿覆盖最新版' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '放弃草稿，加载远端' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '复制草稿' })).toBeInTheDocument()
    // 冲突未处理时普通保存按钮禁用，避免隐式用最新 version 覆盖
    expect(screen.getByRole('button', { name: '保存' })).toBeDisabled()

    fireEvent.click(screen.getByRole('button', { name: '以我的草稿覆盖最新版' }))
    await waitFor(() => expect(putBodies).toHaveLength(2))
    expect(putBodies[1]!.expected_version).toBe(2)
    expect(putBodies[1]!.ir.script).toBe('我的未保存草稿')
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: '以我的草稿覆盖最新版' })).not.toBeInTheDocument(),
    )
  })

  it('选择放弃草稿 → 回到远端最新文案并清除冲突态', async () => {
    mount(['video:read', 'video:write'])
    expect(await screen.findByText('演示项目')).toBeInTheDocument()

    fireEvent.change(screen.getByPlaceholderText(/输入口播脚本/), { target: { value: '将被放弃的草稿' } })
    serverVersion = 2
    serverScript = '远端最新文案'
    fireEvent.click(screen.getByRole('button', { name: '保存' }))
    await waitFor(() => expect(putBodies).toHaveLength(1))
    await screen.findByRole('alert')

    fireEvent.click(screen.getByRole('button', { name: '放弃草稿，加载远端' }))
    await waitFor(() => {
      expect(screen.getByPlaceholderText(/输入口播脚本/)).toHaveValue('远端最新文案')
    })
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })
})

describe('VideoStudioPage lineage 面板（P1-10）', () => {
  it('有 spec（synced）→ 显示三态值与 spec 哈希', async () => {
    mount(['video:read'])
    expect(await screen.findByText('演示项目')).toBeInTheDocument()
    const state = await screen.findByTestId('lineage-state')
    expect(state).toHaveTextContent('synced')
    expect(state).toHaveTextContent('abcdef012345')
    expect(screen.queryByTestId('lineage-legacy-hint')).not.toBeInTheDocument()
  })

  it('无 spec（legacy，旧后端缺省字段）→ 显示 legacy 提示', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
      if (url === '/api/video/projects/p1') {
        // 旧后端形状：无任何 source_* 字段（P1-10 之前的响应）
        return json({
          project: { id: 'p1', title: '演示项目', script: IR.script, version: 1, updated_at: '2026-11-01T00:00:00Z' },
          ir: IR,
          version: 1,
        })
      }
      if (url === '/api/video/projects/p1/renders') return json({ items: [] })
      return json({ error: 'E_NOT_FOUND', message: 'not found' }, 404)
    }))
    mount(['video:read'])
    expect(await screen.findByText('演示项目')).toBeInTheDocument()
    expect(await screen.findByTestId('lineage-legacy-hint')).toHaveTextContent('legacy')
    expect(screen.queryByTestId('lineage-state')).not.toBeInTheDocument()
  })
})

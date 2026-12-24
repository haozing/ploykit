import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  api,
  apiFetch,
  ApiError,
  DEFAULT_TIMEOUT_MS,
  isApiError,
  setWorkspaceIdProvider,
  armWorkspaceGate,
  __resetApiForTests,
} from './api'

const fetchMock = vi.fn()

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'content-type': 'application/json' },
  })
}

// Machine-readable CSRF rejection (webx writeCSRFError shape).
function csrfReject(): Response {
  return jsonResponse(
    {
      error: 'E_FORBIDDEN',
      message: 'CSRF token missing or invalid',
      details: { csrf_rejected: true, reason: 'CSRF token invalid' },
    },
    403,
  )
}

function abortError(): Error {
  const err = new Error('aborted')
  err.name = 'AbortError'
  return err
}

// fetch resolves response headers immediately, while the body read hangs until
// the request signal aborts (simulates a slow body download after headers).
function slowBodyFetch(status = 200): (input: string | URL | Request, init?: RequestInit) => Promise<Response> {
  return (_input, init) => {
    const signal = init?.signal
    const waitAborted = <T,>(): Promise<T> =>
      new Promise<T>((_resolve, reject) => {
        if (!signal) return // no signal: never settles
        if (signal.aborted) {
          reject(abortError())
          return
        }
        signal.addEventListener('abort', () => reject(abortError()), { once: true })
      })
    const fakeResponse = {
      ok: status >= 200 && status < 300,
      status,
      headers: new Headers({ 'content-type': 'application/json' }),
      json: () => waitAborted<unknown>(),
      blob: () => waitAborted<Blob>(),
    }
    return Promise.resolve(fakeResponse as unknown as Response)
  }
}

function hangingFetch(): (input: string | URL | Request, init?: RequestInit) => Promise<Response> {
  return (_input, init) =>
    new Promise<Response>((_, reject) => {
      const sig = init?.signal
      if (sig?.aborted) {
        reject(sig.reason ?? new Error('aborted'))
        return
      }
      sig?.addEventListener('abort', () => reject(sig.reason ?? new Error('aborted')))
    })
}

beforeEach(() => {
  __resetApiForTests()
  fetchMock.mockReset()
  vi.stubGlobal('fetch', fetchMock)
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('apiFetch 基础行为（回归）', () => {
  it('GET 解析 JSON 并返回数据体', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ items: [1, 2] }))
    const data = await apiFetch<{ items: number[] }>('/api/x')
    expect(data).toEqual({ items: [1, 2] })
    const [path, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(path).toBe('/api/x')
    expect(init.method).toBe('GET')
  })

  it('写请求先拉 /config bootstrap，并带 X-CSRF-Token', async () => {
    fetchMock.mockImplementationOnce(async () => jsonResponse({ csrf_token: 'tok-1' }))
    fetchMock.mockImplementationOnce(async () => jsonResponse({ ok: true, csrf_token: 'tok-2' }))
    await apiFetch('/api/x', { method: 'POST', body: { a: 1 } })
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(fetchMock.mock.calls[0][0]).toBe('/config')
    const init = fetchMock.mock.calls[1][1] as RequestInit
    const headers = init.headers as Headers
    expect(headers.get('X-CSRF-Token')).toBe('tok-1')
    expect(headers.get('Content-Type')).toBe('application/json')
  })

  it('错误信封 → ApiError(status, code)，isApiError 可判别', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ error: 'E_VALIDATION', message: 'bad' }, 400))
    const err = await apiFetch('/api/x').catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(isApiError(err, 'E_VALIDATION')).toBe(true)
    expect((err as ApiError).status).toBe(400)
    expect((err as ApiError).message).toBe('bad')
  })

  it('缺少 message 的错误信封使用英文中性兜底文案', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ error: 'E_INTERNAL' }, 500))
    const err = await apiFetch('/api/x').catch((e: unknown) => e)
    expect(isApiError(err, 'E_INTERNAL')).toBe(true)
    expect((err as ApiError).message).toBe('request failed')
  })

  it('CSRF 引导响应非 JSON → 包装为 E_CSRF_BOOTSTRAP', async () => {
    fetchMock.mockResolvedValueOnce(
      new Response('<html>proxy page</html>', { status: 200, headers: { 'content-type': 'text/html' } }),
    )
    const err = await apiFetch('/api/x', { method: 'POST', body: {} }).catch((e: unknown) => e)
    expect(isApiError(err, 'E_CSRF_BOOTSTRAP')).toBe(true)
  })
})

describe('FT-D3：apiFetch 超时与取消', () => {
  it('默认 15s，可经 timeoutMs 覆盖（导出常量供产品引用）', () => {
    expect(DEFAULT_TIMEOUT_MS).toBe(15000)
  })

  it('悬挂请求到点中止，抛 code=E_TIMEOUT 的 ApiError（status=0）', async () => {
    fetchMock.mockImplementation(hangingFetch())
    const start = Date.now()
    const err = await apiFetch('/api/x', { timeoutMs: 50 }).catch((e: unknown) => e)
    expect(Date.now() - start).toBeGreaterThanOrEqual(45)
    expect(isApiError(err, 'E_TIMEOUT')).toBe(true)
    expect((err as ApiError).status).toBe(0)
    expect((err as ApiError).message).toContain('50ms')
  })

  it('写请求的 /config bootstrap 同样受超时保护', async () => {
    fetchMock.mockImplementation(hangingFetch())
    const err = await apiFetch('/api/x', { method: 'POST', body: {}, timeoutMs: 40 }).catch(
      (e: unknown) => e,
    )
    expect(isApiError(err, 'E_TIMEOUT')).toBe(true)
    expect(fetchMock.mock.calls[0][0]).toBe('/config')
  })

  it('timeoutMs<=0 不限时：不注入内部超时 signal，请求正常完成', async () => {
    fetchMock.mockImplementationOnce(async () => jsonResponse({ ok: 1 }))
    const data = await apiFetch('/api/x', { timeoutMs: 0 })
    expect(data).toEqual({ ok: 1 })
    const init = fetchMock.mock.calls[0][1] as RequestInit
    expect(init.signal).toBeUndefined()
  })

  it('caller 自带 signal 中止 → code=E_ABORTED（与超时区分）', async () => {
    fetchMock.mockImplementation(hangingFetch())
    const ac = new AbortController()
    setTimeout(() => ac.abort(new Error('user cancel')), 20)
    const err = await apiFetch('/api/x', { signal: ac.signal, timeoutMs: 5000 }).catch(
      (e: unknown) => e,
    )
    expect(isApiError(err, 'E_ABORTED')).toBe(true)
  })

  it('caller signal 已中止时立即拒绝（不等待）', async () => {
    fetchMock.mockImplementation(hangingFetch())
    const ac = new AbortController()
    ac.abort(new Error('cancelled'))
    const err = await apiFetch('/api/x', { signal: ac.signal, timeoutMs: 5000 }).catch(
      (e: unknown) => e,
    )
    expect(isApiError(err, 'E_ABORTED')).toBe(true)
  })

  it('调用方在响应体读取期取消 → 迅速抛 E_ABORTED，不再等超时', async () => {
    fetchMock.mockImplementation(slowBodyFetch(200))
    const ac = new AbortController()
    const started = Date.now()
    setTimeout(() => ac.abort(), 20)
    const err = await apiFetch('/api/x', { signal: ac.signal, timeoutMs: 5000 }).catch(
      (e: unknown) => e,
    )
    expect(isApiError(err, 'E_ABORTED')).toBe(true)
    expect((err as ApiError).kind).toBe('network')
    expect(Date.now() - started).toBeLessThan(1000)
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('响应体读取超出剩余预算 → E_TIMEOUT', async () => {
    fetchMock.mockImplementation(slowBodyFetch(200))
    const err = await apiFetch('/api/x', { timeoutMs: 50 }).catch((e: unknown) => e)
    expect(isApiError(err, 'E_TIMEOUT')).toBe(true)
  })

  it('timeoutMs<=0 时响应体读取期取消 → E_ABORTED（200 不再吞成 undefined）', async () => {
    fetchMock.mockImplementation(slowBodyFetch(200))
    const ac = new AbortController()
    setTimeout(() => ac.abort(), 20)
    const err = await apiFetch('/api/x', { signal: ac.signal, timeoutMs: 0 }).catch(
      (e: unknown) => e,
    )
    expect(isApiError(err, 'E_ABORTED')).toBe(true)
  })

  it('timeoutMs<=0 时 4xx/5xx 响应体读取期取消 → E_ABORTED（不是 E_MALFORMED_RESPONSE）', async () => {
    fetchMock.mockImplementation(slowBodyFetch(500))
    const ac = new AbortController()
    setTimeout(() => ac.abort(), 20)
    const err = await apiFetch('/api/x', { signal: ac.signal, timeoutMs: 0 }).catch(
      (e: unknown) => e,
    )
    expect(isApiError(err, 'E_ABORTED')).toBe(true)
  })

  it('timeoutMs<=0 时 blob 响应体读取期取消 → 包装为 E_ABORTED', async () => {
    fetchMock.mockImplementation(slowBodyFetch(200))
    const ac = new AbortController()
    setTimeout(() => ac.abort(), 20)
    const err = await apiFetch('/api/export', {
      signal: ac.signal,
      timeoutMs: 0,
      responseType: 'blob',
    }).catch((e: unknown) => e)
    expect(isApiError(err, 'E_ABORTED')).toBe(true)
  })
})

describe('凭据、CSRF 引导与请求体编码', () => {
  it('尊重调用方 credentials；跨源绝对 URL 默认 include', async () => {
    vi.stubGlobal('location', { origin: 'https://app.example.com', href: 'https://app.example.com/' })
    fetchMock.mockResolvedValueOnce(jsonResponse({ ok: 1 }))
    await apiFetch('/api/x', { credentials: 'include' })
    expect((fetchMock.mock.calls[0][1] as RequestInit).credentials).toBe('include')

    fetchMock.mockResolvedValueOnce(jsonResponse({ ok: 1 }))
    await apiFetch('https://api.example.com/api/x')
    expect((fetchMock.mock.calls[1][1] as RequestInit).credentials).toBe('include')
  })

  it('纯 Bearer 写请求跳过 /config 引导与 X-CSRF-Token，credentials:omit 透传', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ ok: true }))
    await apiFetch('/api/x', {
      method: 'POST',
      body: { a: 1 },
      credentials: 'omit',
      headers: { Authorization: 'Bearer tk_abc' },
    })
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(fetchMock.mock.calls[0][0]).toBe('/api/x')
    const init = fetchMock.mock.calls[0][1] as RequestInit
    expect(init.credentials).toBe('omit')
    const headers = init.headers as Headers
    expect(headers.get('Authorization')).toBe('Bearer tk_abc')
    expect(headers.get('X-CSRF-Token')).toBeNull()
  })

  it('skipCsrf 显式豁免机器写请求的 /config 引导', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ ok: true }))
    await apiFetch('/api/x', { method: 'POST', body: {}, skipCsrf: true })
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(fetchMock.mock.calls[0][0]).toBe('/api/x')
  })

  it('/config 引导沿用调用方 credentials 与 csrfConfigUrl', async () => {
    fetchMock.mockImplementationOnce(async () => jsonResponse({ csrf_token: 'tok-1' }))
    fetchMock.mockImplementationOnce(async () => jsonResponse({ ok: true }))
    await apiFetch('/api/x', {
      method: 'POST',
      body: {},
      credentials: 'include',
      csrfConfigUrl: 'https://api.example.com/config',
    })
    expect(fetchMock.mock.calls[0][0]).toBe('https://api.example.com/config')
    expect((fetchMock.mock.calls[0][1] as RequestInit).credentials).toBe('include')
    expect((fetchMock.mock.calls[1][1] as RequestInit).credentials).toBe('include')
  })

  it('baseUrl 拼接相对路径，并据此推导跨源 /config 与默认 credentials', async () => {
    vi.stubGlobal('location', { origin: 'https://app.example.com', href: 'https://app.example.com/' })
    fetchMock.mockImplementationOnce(async () => jsonResponse({ csrf_token: 'tok-1' }))
    fetchMock.mockImplementationOnce(async () => jsonResponse({ ok: true }))
    await apiFetch('/api/x', { method: 'POST', body: {}, baseUrl: 'https://api.example.com/' })
    expect(fetchMock.mock.calls[0][0]).toBe('https://api.example.com/config')
    expect((fetchMock.mock.calls[0][1] as RequestInit).credentials).toBe('include')
    expect(fetchMock.mock.calls[1][0]).toBe('https://api.example.com/api/x')
    expect((fetchMock.mock.calls[1][1] as RequestInit).credentials).toBe('include')
  })

  it('保留原生 BodyInit（string / URLSearchParams / Blob），仅普通值 JSON 序列化', async () => {
    fetchMock.mockImplementation(async () => jsonResponse({ ok: true }))
    const raw = '{"already":"json"}'
    await apiFetch('/api/x', {
      method: 'POST',
      body: raw,
      skipCsrf: true,
      headers: { 'Content-Type': 'application/json' },
    })
    let init = fetchMock.mock.calls[0][1] as RequestInit
    expect(init.body).toBe(raw)
    expect((init.headers as Headers).get('Content-Type')).toBe('application/json')

    const params = new URLSearchParams({ a: '1' })
    await apiFetch('/api/x', { method: 'POST', body: params, skipCsrf: true })
    init = fetchMock.mock.calls[1][1] as RequestInit
    expect(init.body).toBe(params)
    expect((init.headers as Headers).get('Content-Type')).toBeNull()

    const blob = new Blob(['hi'], { type: 'text/plain' })
    await apiFetch('/api/x', { method: 'POST', body: blob, skipCsrf: true })
    init = fetchMock.mock.calls[2][1] as RequestInit
    expect(init.body).toBe(blob)
    expect((init.headers as Headers).get('Content-Type')).toBeNull()

    await apiFetch('/api/x', { method: 'POST', body: { a: 1 }, skipCsrf: true })
    init = fetchMock.mock.calls[3][1] as RequestInit
    expect(init.body).toBe(JSON.stringify({ a: 1 }))
    expect((init.headers as Headers).get('Content-Type')).toBe('application/json')
  })
})

describe('响应解析边界', () => {
  it('2xx 非 JSON 响应 → E_MALFORMED_RESPONSE，不再静默返回 undefined', async () => {
    fetchMock.mockResolvedValueOnce(
      new Response('<html>login</html>', { status: 200, headers: { 'content-type': 'text/html' } }),
    )
    const err = await apiFetch('/api/me').catch((e: unknown) => e)
    expect(isApiError(err, 'E_MALFORMED_RESPONSE')).toBe(true)
    expect((err as ApiError).status).toBe(200)
    expect((err as ApiError).kind).toBe('gateway')
  })

  it('blob 响应类型遇 204 → 空 Blob，而不是 undefined', async () => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }))
    const blob = await apiFetch<Blob>('/api/export', { responseType: 'blob' })
    expect(blob).toBeInstanceOf(Blob)
    expect(blob.size).toBe(0)
  })

  it('api 便捷方法透传 options，并按契约路径推断响应类型', async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse([
        { id: 'ws-1', slug: 'demo', name: 'Demo', plan_code: 'free', role: 'owner', role_perms: [] },
      ]),
    )
    const signal = new AbortController().signal
    const res = await api.get('/api/workspaces', {
      signal,
      timeoutMs: 0,
      headers: { 'X-Custom': '1' },
    })
    expect(res[0].slug).toBe('demo')
    const init = fetchMock.mock.calls[0][1] as RequestInit
    expect(init.signal).toBe(signal)
    expect((init.headers as Headers).get('X-Custom')).toBe('1')
  })
})

describe('CSRF 403 self-heal', () => {
  it('标记型 CSRF 403 → 清缓存重拉 /config，恰好重试一次并成功', async () => {
    fetchMock.mockImplementationOnce(async () => jsonResponse({ csrf_token: 'tok-old' })) // initial bootstrap
    fetchMock.mockImplementationOnce(async () => csrfReject()) // send #1 rejected
    fetchMock.mockImplementationOnce(async () => jsonResponse({ csrf_token: 'tok-new' })) // self-heal re-bootstrap
    fetchMock.mockImplementationOnce(async () => jsonResponse({ ok: true })) // send #2 succeeds

    const data = await apiFetch<{ ok: boolean }>('/api/x', { method: 'POST', body: { a: 1 } })
    expect(data).toEqual({ ok: true })
    expect(fetchMock).toHaveBeenCalledTimes(4) // bootstrap + send + re-bootstrap + send

    const send1 = fetchMock.mock.calls[1][1] as RequestInit
    const send2 = fetchMock.mock.calls[3][1] as RequestInit
    expect(fetchMock.mock.calls[1][0]).toBe('/api/x')
    expect(fetchMock.mock.calls[3][0]).toBe('/api/x')
    expect((send1.headers as Headers).get('X-CSRF-Token')).toBe('tok-old')
    expect((send2.headers as Headers).get('X-CSRF-Token')).toBe('tok-new')
    // the retry re-sends the exact same payload (body serialized once, before the send loop)
    expect(send2.body).toBe(JSON.stringify({ a: 1 }))
  })

  it('旧服务器兼容：无标记但为 E_FORBIDDEN + 标准 CSRF 文案的 403 触发自愈重试', async () => {
    fetchMock.mockImplementationOnce(async () => jsonResponse({ csrf_token: 'tok-old' }))
    fetchMock.mockImplementationOnce(async () =>
      jsonResponse({ error: 'E_FORBIDDEN', message: 'CSRF token missing or invalid' }, 403),
    )
    fetchMock.mockImplementationOnce(async () => jsonResponse({ csrf_token: 'tok-new' }))
    fetchMock.mockImplementationOnce(async () => jsonResponse({ ok: true }))

    const data = await apiFetch<{ ok: boolean }>('/api/x', { method: 'POST', body: { a: 1 } })
    expect(data).toEqual({ ok: true })
    expect(fetchMock).toHaveBeenCalledTimes(4)
    const send2 = fetchMock.mock.calls[3][1] as RequestInit
    expect((send2.headers as Headers).get('X-CSRF-Token')).toBe('tok-new')
  })

  it('业务 403 文案含 CSRF 字样但不匹配标准信封 → 不重试', async () => {
    fetchMock.mockImplementationOnce(async () => jsonResponse({ csrf_token: 'tok-1' }))
    fetchMock.mockImplementationOnce(async () =>
      jsonResponse({ error: 'E_FORBIDDEN', message: 'CSRF policy forbids this action' }, 403),
    )

    const err = await apiFetch('/api/x', { method: 'POST', body: { a: 1 } }).catch((e: unknown) => e)
    expect(isApiError(err, 'E_FORBIDDEN')).toBe(true)
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })

  it('Origin 校验失败（origin_check:failed）→ 不自愈、不重试、不 reload', async () => {
    const reload = vi.fn()
    vi.stubGlobal('location', { reload, origin: 'http://localhost', href: 'http://localhost/' })
    fetchMock.mockImplementationOnce(async () => jsonResponse({ csrf_token: 'tok-1' }))
    fetchMock.mockImplementationOnce(async () =>
      jsonResponse(
        {
          error: 'E_FORBIDDEN',
          message: 'CSRF origin check failed: request Origin is not in the trusted origins list',
          details: {
            origin_check: 'failed',
            request_origin: 'http://localhost:5176',
            csrf_rejected: true,
          },
        },
        403,
      ),
    )

    const err = await apiFetch('/api/x', { method: 'POST', body: { a: 1 } }).catch((e: unknown) => e)
    expect(isApiError(err, 'E_FORBIDDEN')).toBe(true)
    expect((err as ApiError).details).toMatchObject({ origin_check: 'failed' })
    expect(fetchMock).toHaveBeenCalledTimes(2) // bootstrap + one send, no heal
    expect(reload).not.toHaveBeenCalled()
  })

  it('普通权限 403（无标记、无 CSRF 字样）→ 不重试，错误照旧抛出', async () => {
    fetchMock.mockImplementationOnce(async () => jsonResponse({ csrf_token: 'tok-1' }))
    fetchMock.mockImplementationOnce(async () =>
      jsonResponse({ error: 'E_FORBIDDEN', message: 'insufficient permission' }, 403),
    )

    const err = await apiFetch('/api/x', { method: 'POST', body: { a: 1 } }).catch((e: unknown) => e)
    expect(isApiError(err, 'E_FORBIDDEN')).toBe(true)
    expect((err as ApiError).message).toBe('insufficient permission')
    expect(fetchMock).toHaveBeenCalledTimes(2) // bootstrap + exactly one send, no second /config
    expect(fetchMock.mock.calls[1][0]).toBe('/api/x')
  })

  it('重试仍被拒（非浏览器环境）→ 第二次错误照旧抛出（不循环、不 reload）', async () => {
    fetchMock.mockImplementationOnce(async () => jsonResponse({ csrf_token: 'tok-old' }))
    fetchMock.mockImplementationOnce(async () => csrfReject())
    fetchMock.mockImplementationOnce(async () => jsonResponse({ csrf_token: 'tok-new' }))
    fetchMock.mockImplementationOnce(async () => csrfReject())

    const err = await apiFetch('/api/x', { method: 'POST', body: { a: 1 } }).catch((e: unknown) => e)
    expect(isApiError(err, 'E_FORBIDDEN')).toBe(true)
    expect((err as ApiError).message).toContain('CSRF')
    expect((err as ApiError).details).toMatchObject({ csrf_rejected: true })
    expect(fetchMock).toHaveBeenCalledTimes(4) // no third send
    const lastInit = fetchMock.mock.calls[3][1] as RequestInit
    expect((lastInit.headers as Headers).get('X-CSRF-Token')).toBe('tok-new')
  })
})

describe('CSRF self-heal 单飞与竞态', () => {
  // Double-403 sequencing shared by the reload-removal tests: initial
  // bootstrap, then send #1 rejected, heal re-bootstrap, retried send rejected.
  function mockDoubleCsrfRejection(): void {
    fetchMock.mockImplementationOnce(async () => jsonResponse({ csrf_token: 'tok-old' })) // initial bootstrap
    fetchMock.mockImplementationOnce(async () => csrfReject()) // send #1 rejected
    fetchMock.mockImplementationOnce(async () => jsonResponse({ csrf_token: 'tok-new' })) // heal re-bootstrap
    fetchMock.mockImplementationOnce(async () => csrfReject()) // retried send rejected again
  }

  it('并发风暴：4 个写请求同时 403，自愈单飞 —— /config 仅重拉一次，全部最终成功', async () => {
    let configFetches = 0
    let firstWaveSends = 0
    const parked: Array<(res: Response) => void> = []
    fetchMock.mockImplementation(async (input: string | URL | Request, init?: RequestInit) => {
      const path = String(input)
      if (path === '/config') {
        configFetches++
        return jsonResponse({ csrf_token: `tok-${configFetches}` })
      }
      const token = (init?.headers as Headers).get('X-CSRF-Token')
      if (token === 'tok-2') return jsonResponse({ ok: true }) // post-heal retries succeed
      // First-wave send (stale tok-1): park it until all four first sends are
      // in flight, then reject them together — a genuinely concurrent storm,
      // so all four 403s hit the heal at the same time.
      firstWaveSends++
      if (firstWaveSends === 4) {
        for (const resolve of parked.splice(0)) resolve(csrfReject())
        return csrfReject()
      }
      return new Promise<Response>((resolve) => {
        parked.push(resolve)
      })
    })

    const results = await Promise.all(
      Array.from({ length: 4 }, (_, i) =>
        apiFetch<{ ok: boolean }>('/api/x', { method: 'POST', body: { i } }),
      ),
    )

    expect(results).toEqual([{ ok: true }, { ok: true }, { ok: true }, { ok: true }])
    expect(firstWaveSends).toBe(4) // each request sent exactly once before the heal
    expect(configFetches).toBe(2) // initial bootstrap + exactly ONE shared heal refetch
    const configCalls = fetchMock.mock.calls.filter(([p]) => String(p) === '/config')
    expect(configCalls).toHaveLength(2)
    const sendCalls = fetchMock.mock.calls.filter(([p]) => String(p) === '/api/x')
    expect(sendCalls).toHaveLength(8) // 4 rejected + 4 retried, no extra churn
  })

  it('重试仍被拒（浏览器环境）→ 不再自动 location.reload，原样抛第二次 403', async () => {
    const reload = vi.fn()
    vi.stubGlobal('location', { reload, origin: 'http://localhost', href: 'http://localhost/' })
    mockDoubleCsrfRejection()

    const err = await apiFetch('/api/x', { method: 'POST', body: { a: 1 } }).catch((e: unknown) => e)
    expect(reload).not.toHaveBeenCalled()
    expect(isApiError(err, 'E_FORBIDDEN')).toBe(true)
    expect((err as ApiError).details).toMatchObject({ csrf_rejected: true })
    expect(fetchMock).toHaveBeenCalledTimes(4) // no third send
  })

  it('迟到的旧 token 403 复用已刷新的 token：不多拉 /config、不以空 token 重试', async () => {
    let configFetches = 0
    let bUsedOldToken = false
    let resolveLate403: ((res: Response) => void) | null = null
    const late403 = new Promise<Response>((resolve) => { resolveLate403 = resolve })
    fetchMock.mockImplementation(async (input: string | URL | Request, init?: RequestInit) => {
      const path = String(input)
      if (path === '/config') {
        configFetches++
        return jsonResponse({ csrf_token: `tok-${configFetches}` })
      }
      const token = (init?.headers as Headers).get('X-CSRF-Token')
      const body = JSON.parse(String(init?.body ?? '{}')) as { who?: string }
      if (body.who === 'B' && token === 'tok-1') {
        bUsedOldToken = true
        return late403
      }
      if (token === 'tok-1') return csrfReject()
      if (token === 'tok-2') return jsonResponse({ ok: true })
      return jsonResponse({ error: 'E_FORBIDDEN', message: `unexpected token ${token}` }, 403)
    })

    const a = apiFetch<{ ok: boolean }>('/api/x', { method: 'POST', body: { who: 'A' } })
    const b = apiFetch<{ ok: boolean }>('/api/x', { method: 'POST', body: { who: 'B' } })
    expect(await a).toEqual({ ok: true })
    expect(configFetches).toBe(2)
    resolveLate403!(csrfReject())
    expect(await b).toEqual({ ok: true })
    expect(bUsedOldToken).toBe(true)
    expect(configFetches).toBe(2)
  })
})

describe('错误分类 kind：基建故障不得混入业务文案路径', () => {
  // shuijing field report: backend 504 E_TIMEOUT / Vite-proxy non-JSON 500
  // surfaced as "这套参数暂时出不了方案" — callers had no first-class way to
  // tell "fix your input" from "retry later". kind is that classification.

  function errOf(p: Promise<unknown>): Promise<ApiError> {
    return p.catch((e: unknown) => e as ApiError)
  }

  it('后端 504 E_TIMEOUT 信封 → kind=gateway（不是业务错）', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ error: 'E_TIMEOUT', message: 'request timeout' }, 504))
    const err = await errOf(apiFetch('/api/x'))
    expect(isApiError(err, 'E_TIMEOUT')).toBe(true)
    expect(err.kind).toBe('gateway')
  })

  it('代理回非 JSON 500（Vite HTML 错误页）→ E_MALFORMED_RESPONSE → kind=gateway', async () => {
    fetchMock.mockResolvedValueOnce(
      new Response('<html>proxy error</html>', { status: 500, headers: { 'content-type': 'text/html' } }),
    )
    const err = await errOf(apiFetch('/api/x'))
    expect(isApiError(err, 'E_MALFORMED_RESPONSE')).toBe(true)
    expect(err.kind).toBe('gateway')
  })

  it('502/503 无论信封形态 → kind=gateway', async () => {
    fetchMock.mockResolvedValueOnce(new Response('bad gateway', { status: 502 }))
    const err1 = await errOf(apiFetch('/api/x'))
    expect(err1.kind).toBe('gateway')

    fetchMock.mockResolvedValueOnce(jsonResponse({ error: 'E_UNAVAILABLE', message: 'down' }, 503))
    const err2 = await errOf(apiFetch('/api/x'))
    expect(err2.kind).toBe('gateway')
  })

  it('客户端超时（status=0, E_TIMEOUT）→ kind=gateway', async () => {
    fetchMock.mockImplementation(hangingFetch())
    const err = await errOf(apiFetch('/api/x', { timeoutMs: 50 }))
    expect(isApiError(err, 'E_TIMEOUT')).toBe(true)
    expect(err.kind).toBe('gateway')
  })

  it('传输层失败（服务趴了，fetch 原生 TypeError）→ 包成 E_NETWORK，kind=network（不再是裸 TypeError）', async () => {
    fetchMock.mockRejectedValueOnce(new TypeError('Failed to fetch'))
    const err = await errOf(apiFetch('/api/x'))
    expect(err).toBeInstanceOf(ApiError)
    expect(isApiError(err, 'E_NETWORK')).toBe(true)
    expect(err.kind).toBe('network')
    expect(err.status).toBe(0)
    expect(err.message).toContain('Failed to fetch')
  })

  it('timeoutMs=0 不限时分支的传输层失败同样包成 E_NETWORK', async () => {
    fetchMock.mockRejectedValueOnce(new TypeError('Failed to fetch'))
    const err = await errOf(apiFetch('/api/x', { timeoutMs: 0 }))
    expect(isApiError(err, 'E_NETWORK')).toBe(true)
  })

  it('业务信封（400 E_VALIDATION / 409）→ kind=business', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ error: 'E_VALIDATION', message: 'bad' }, 400))
    const err1 = await errOf(apiFetch('/api/x'))
    expect(err1.kind).toBe('business')

    fetchMock.mockResolvedValueOnce(jsonResponse({ error: 'E_CONFLICT', message: 'state' }, 409))
    const err2 = await errOf(apiFetch('/api/x'))
    expect(err2.kind).toBe('business')
  })

  it('caller 中止 → E_ABORTED → kind=network', async () => {
    fetchMock.mockImplementation(hangingFetch())
    const ac = new AbortController()
    setTimeout(() => ac.abort(new Error('user cancel')), 20)
    const err = await errOf(apiFetch('/api/x', { signal: ac.signal, timeoutMs: 5000 }))
    expect(isApiError(err, 'E_ABORTED')).toBe(true)
    expect(err.kind).toBe('network')
  })
})

describe('测试辅助重置', () => {
  it('__resetApiForTests 同时清理 workspace provider 与 hydration gate', async () => {
    setWorkspaceIdProvider(() => 'ws-1')
    armWorkspaceGate()
    __resetApiForTests()
    fetchMock.mockResolvedValueOnce(jsonResponse({ ok: true }))
    const data = await apiFetch('/api/x')
    expect(data).toEqual({ ok: true })
    const init = fetchMock.mock.calls[0][1] as RequestInit
    expect((init.headers as Headers).get('X-Workspace-Id')).toBeNull()
  })
})

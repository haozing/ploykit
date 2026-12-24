import { afterEach, describe, expect, it, vi } from 'vitest'
import { createPropsLoader } from '../router-tanstack'

function mockFetch(impl: (url: string) => Response | Promise<Response>) {
  const fn = vi.fn((input: RequestInfo | URL) => Promise.resolve(impl(String(input))))
  vi.stubGlobal('fetch', fn)
  return fn
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('createPropsLoader', () => {
  it('200 object body → props, path query encoded', async () => {
    const fetchFn = mockFetch(
      () =>
        new Response(JSON.stringify({ props: { title: 'A' } }), {
          status: 200,
          headers: { 'content-type': 'application/json' },
        }),
    )
    const load = createPropsLoader()
    await expect(load('/blog/a b')).resolves.toEqual({ title: 'A' })
    expect(fetchFn.mock.calls[0]![0]).toBe('/__renderx/props?path=%2Fblog%2Fa%20b')
  })

  it('204 (no loader) and 404 resolve to undefined without reading json', async () => {
    mockFetch(() => new Response(null, { status: 204 }))
    await expect(createPropsLoader()('/x')).resolves.toBeUndefined()
    mockFetch(() => new Response('not found', { status: 404 }))
    await expect(createPropsLoader()('/x')).resolves.toBeUndefined()
  })

  it('5xx throws (transient failure must stay retryable) instead of resolving undefined', async () => {
    mockFetch(() => new Response('boom', { status: 500 }))
    await expect(createPropsLoader()('/x')).rejects.toThrow(/500/)
  })

  it('network failure rejects', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.reject(new TypeError('fetch failed'))))
    await expect(createPropsLoader()('/x')).rejects.toThrow(/fetch failed/)
  })

  it('custom endpoint that already carries a query string joins with &', async () => {
    const fetchFn = mockFetch(
      () =>
        new Response(JSON.stringify({ props: {} }), {
          status: 200,
          headers: { 'content-type': 'application/json' },
        }),
    )
    await createPropsLoader('/api/props?tenant=1')('/blog/a')
    expect(fetchFn.mock.calls[0]![0]).toBe('/api/props?tenant=1&path=%2Fblog%2Fa')
  })
})

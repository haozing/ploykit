import '@testing-library/jest-dom/vitest'
import { render, waitFor } from '@testing-library/react'
import { describe, it, expect, vi, beforeEach } from 'vitest'

const apiMocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  patch: vi.fn(),
  delete: vi.fn(),
}))

vi.mock('@ploykit/client', async (importOriginal) => {
  const mod = await importOriginal<typeof import('@ploykit/client')>()
  return {
    ...mod,
    api: { get: apiMocks.get, post: apiMocks.post, put: apiMocks.put, patch: apiMocks.patch, delete: apiMocks.delete },
  }
})

import { PloykitProvider, useAuthCtx } from '../PloykitProvider'

function AuthProbe({ onLoading }: { onLoading: (loading: boolean) => void }) {
  const { loading, user } = useAuthCtx()
  onLoading(loading)
  return <span>{user ? user.email : 'guest'}</span>
}

describe('PloykitProvider workspacesEnabled', () => {
  beforeEach(() => {
    apiMocks.get.mockReset()
    apiMocks.get.mockImplementation((path: string) => {
      if (path === '/auth/me') return Promise.resolve({ id: 'u1', email: 'a@b.c' })
      if (path === '/api/workspaces') return Promise.resolve([])
      return Promise.resolve(null)
    })
  })

  it('skips the /api/workspaces request when single-tenant sites pass false', async () => {
    const loadingChanges: boolean[] = []
    const view = render(
      <PloykitProvider workspacesEnabled={false}>
        <AuthProbe onLoading={(v) => loadingChanges.push(v)} />
      </PloykitProvider>,
    )
    await waitFor(() => expect(view.getByText('a@b.c')).toBeInTheDocument())
    await waitFor(() => expect(loadingChanges.at(-1)).toBe(false))
    expect(apiMocks.get).toHaveBeenCalledWith('/auth/me')
    expect(apiMocks.get).not.toHaveBeenCalledWith('/api/workspaces')
  })

  it('keeps the default SaaS behavior (fetches workspaces after auth)', async () => {
    const view = render(
      <PloykitProvider>
        <AuthProbe onLoading={() => {}} />
      </PloykitProvider>,
    )
    await waitFor(() => expect(view.getByText('a@b.c')).toBeInTheDocument())
    await waitFor(() => expect(apiMocks.get).toHaveBeenCalledWith('/api/workspaces'))
  })
})

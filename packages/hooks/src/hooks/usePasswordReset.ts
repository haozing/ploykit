
import { useCallback } from 'react'
import { apiFetch } from '@ploykit/client'
import { useApi } from './useApi'

export interface RequestResetOptions {
  /** Turnstile token (X-Turnstile-Token) when the product has BotGuard enabled. */
  turnstileToken?: string | null
}

export interface UsePasswordResetResult {
  requestReset(email: string, options?: RequestResetOptions): Promise<void>
  reset(email: string, token: string, newPassword: string): Promise<void>
}

export function usePasswordReset(): UsePasswordResetResult {
  const api = useApi()

  const requestReset = useCallback(
    async (email: string, options?: RequestResetOptions) => {
      const token = options?.turnstileToken
      if (token) {
        await apiFetch('/auth/forgot-password', {
          method: 'POST',
          body: { email },
          headers: { 'X-Turnstile-Token': token },
        })
        return
      }
      await api.post('/auth/forgot-password', { email })
    },
    [api],
  )

  const reset = useCallback(
    async (email: string, token: string, newPassword: string) => {
      await api.post('/auth/reset-password', { email, token, new_password: newPassword })
    },
    [api],
  )

  return { requestReset, reset }
}

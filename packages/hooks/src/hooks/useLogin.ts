
import { useCallback, useState } from 'react'
import { api, apiFetch } from '@ploykit/client'
import { useAuthCtx } from '../provider/PloykitProvider'

export interface SendCodeOptions {
  /** Turnstile token (X-Turnstile-Token) when the product has BotGuard enabled. */
  turnstileToken?: string | null
}

export interface UseLoginResult {
  /** Resolves `{ ok: false }` instead of pretending success on failure. */
  sendCode(email: string, options?: SendCodeOptions): Promise<{ ok: boolean; error?: string; cause?: unknown }>
  submit(email: string, code: string): Promise<{ ok: boolean; error?: string; cause?: unknown }>
  loading: boolean
  sending: boolean
  submitting: boolean
  error: string | null
}

export function useLogin(): UseLoginResult {
  const [sending, setSending] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const { refresh } = useAuthCtx()

  const sendCode = useCallback(async (email: string, options?: SendCodeOptions) => {
    setError(null)
    setSending(true)
    try {
      const token = options?.turnstileToken
      await apiFetch('/auth/send-code', {
        method: 'POST',
        body: { email },
        ...(token ? { headers: { 'X-Turnstile-Token': token } } : {}),
      })
      return { ok: true }
    } catch (e) {
      const msg = e instanceof Error ? e.message : 'Failed to send code'
      setError(msg)
      return { ok: false, error: msg, cause: e }
    } finally {
      setSending(false)
    }
  }, [])

  const submit = useCallback(async (email: string, code: string) => {
    setError(null); setSubmitting(true)
    try {
      await api.post('/auth/verify-code', { email, code })
      await refresh() 
      return { ok: true }
    } catch (e) {
      const msg = e instanceof Error ? e.message : 'Failed to sign in'
      setError(msg)
      return { ok: false, error: msg, cause: e }
    } finally {
      setSubmitting(false)
    }
  }, [refresh])

  return { sendCode, submit, loading: sending || submitting, sending, submitting, error }
}

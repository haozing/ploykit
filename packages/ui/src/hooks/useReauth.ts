import { useCallback, useState } from 'react'
import { isApiError } from '@ploykit/client'

/**
 * Step-up (sudo mode) challenge details carried by a 403 E_REAUTH_REQUIRED
 * response (ADR 0011 two-phase protocol). `factor` tells the client which
 * proof to collect: the password (`POST /auth/confirm-password`) or a second
 * factor (`POST /auth/verify-mfa`).
 */
export type ReauthFactor = 'password' | 'mfa'

export interface ReauthChallenge {
  factor: ReauthFactor
  maxAgeSeconds?: number
  requiredAssurance?: string
  targetOperation?: string
}

/** Extract a step-up challenge from an API error, or null when the error is
 * not E_REAUTH_REQUIRED. Never throws on unexpected details shapes. */
export function reauthChallengeFromError(err: unknown): ReauthChallenge | null {
  if (!isApiError(err, 'E_REAUTH_REQUIRED')) return null
  const raw = err.details
  const details = raw && typeof raw === 'object' ? (raw as Record<string, unknown>) : {}
  return {
    factor: details.factor === 'mfa' ? 'mfa' : 'password',
    maxAgeSeconds:
      typeof details.max_age_seconds === 'number' ? details.max_age_seconds : undefined,
    requiredAssurance:
      typeof details.required_assurance === 'string' ? details.required_assurance : undefined,
    targetOperation:
      typeof details.target_operation === 'string' ? details.target_operation : undefined,
  }
}

/**
 * Shared page-side controller for the step-up two-phase protocol:
 *
 *   catch E_REAUTH_REQUIRED → requestReauth(err, retry) → <ReauthDialog>
 *   verifies (password or MFA) → retries the original action.
 *
 * Pages keep the retry closure (the same mutation call bound to its arguments)
 * and render one <ReauthDialog>; `requestReauth` returns false for any other
 * error so callers can fall through to their normal error handling.
 */
export function useReauth() {
  const [open, setOpen] = useState(false)
  const [challenge, setChallenge] = useState<ReauthChallenge | null>(null)
  const [retryAction, setRetryAction] = useState<(() => Promise<unknown>) | null>(null)

  const requestReauth = useCallback((err: unknown, retry: () => Promise<unknown>): boolean => {
    const next = reauthChallengeFromError(err)
    if (!next) return false
    setChallenge(next)
    setRetryAction(() => retry)
    setOpen(true)
    return true
  }, [])

  const close = useCallback(() => {
    setOpen(false)
    setRetryAction(null)
    setChallenge(null)
  }, [])

  return { open, challenge, retryAction, requestReauth, close }
}

export type ReauthController = ReturnType<typeof useReauth>

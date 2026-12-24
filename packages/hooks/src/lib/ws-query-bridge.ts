
import type { QueryClient, QueryKey } from '@tanstack/react-query'
import type { WsClient, WsFrame } from '@ploykit/client'

export interface WsInvalidationRule {
  
  match: string | RegExp
  
  invalidate: readonly QueryKey[]
}

function ruleMatches(rule: WsInvalidationRule, type: string): boolean {
  if (typeof rule.match === 'string') return rule.match === type
  
  
  rule.match.lastIndex = 0
  return rule.match.test(type)
}


export function bridgeWsToQuery(
  ws: WsClient,
  queryClient: QueryClient,
  rules: readonly WsInvalidationRule[],
): () => void {
  
  
  // Track an actual disconnect rather than "the first open event seen by this
  // closure". The bridge may attach to an already-open singleton (late mount)
  // or be re-mounted while the socket stays open (effect dependencies change);
  // a per-closure sawOpen flag reset to false would then swallow the very next
  // real reconnect and skip the catch-up invalidation.
  let disconnected = false
  const offStatus = ws.onStatus((status) => {
    if (status !== 'open') {
      // 'reconnecting'/'stopped' mean the connection was (or is being) lost;
      // 'connecting' is the initial dial and does not imply a previous open.
      if (status === 'reconnecting' || status === 'stopped') disconnected = true
      return
    }
    if (!disconnected) return
    disconnected = false
    for (const rule of rules) {
      for (const key of rule.invalidate) {
        queryClient.invalidateQueries({ queryKey: key })
      }
    }
  })

  const offFrame = ws.on('*', (frame: WsFrame) => {
    for (const rule of rules) {
      if (!ruleMatches(rule, frame.type)) continue
      for (const key of rule.invalidate) {
        queryClient.invalidateQueries({ queryKey: key })
      }
    }
  })

  return () => {
    offStatus()
    offFrame()
  }
}

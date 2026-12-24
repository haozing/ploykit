
import { useCallback, useEffect, useRef, useSyncExternalStore } from 'react'
import type { FrameHandler, ScopePrefix, WsClient, WsFrame, WsStatus } from '@ploykit/client'


export function useWsStatus(client: WsClient): WsStatus {
  const subscribe = useCallback((cb: () => void) => client.onStatus(cb), [client])
  return useSyncExternalStore(
    subscribe,
    () => client.status,
    () => 'idle',
  )
}


export function useWsScope(prefix: ScopePrefix, id: string | undefined, client: WsClient): void {
  useEffect(() => {
    if (!id) return
    return client.subscribe(prefix, id)
  }, [prefix, id, client])
}


export function useWsFrame(type: string, handler: FrameHandler, client: WsClient): void {
  const ref = useRef(handler)
  useEffect(() => {
    ref.current = handler
  })
  useEffect(() => {
    const dispatch = (frame: WsFrame) => ref.current(frame)
    return client.on(type, dispatch)
  }, [type, client])
}

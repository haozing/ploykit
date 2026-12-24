export interface WsFrame<T = unknown> {
  type: string
  payload?: T
  event_id?: string
}

export type WsStatus = 'idle' | 'connecting' | 'open' | 'reconnecting' | 'stopped'
export type FrameHandler = (frame: WsFrame) => void
export type StatusHandler = (status: WsStatus) => void

export interface WsClientOptions {
  url?: string | (() => string)
  socketFactory?: (url: string) => WebSocket
  minRetryMs?: number
  maxRetryMs?: number
  dedupeLimit?: number

  heartbeatMs?: number
  /**
   * How long an open connection must stay up before the reconnect backoff
   * resets. Prevents a connect-then-immediate-close flap from pinning every
   * retry at minRetryMs. Default 5000ms.
   */
  stableMs?: number
}

/**
 * Realtime scope prefix. `workspace` is the framework scope (membership is
 * verified server-side). Product scopes registered with
 * `wswire.RegisterScope` use their registered name. The `user` scope is bound
 * automatically by the server from the authenticated principal and must not be
 * subscribed/unsubscribed by clients.
 */
// eslint-disable-next-line @typescript-eslint/ban-types
export type ScopePrefix = 'workspace' | (string & {})

function isHeartbeatAck(frame: WsFrame): boolean {
  if (frame.type === 'pong') return true
  if (frame.type !== 'rejected:control') return false
  const payload = frame.payload
  return (
    typeof payload === 'object' &&
    payload !== null &&
    (payload as { type?: unknown }).type === 'ping'
  )
}

export class WsClient {
  private socket: WebSocket | null = null
  private statusValue: WsStatus = 'idle'
  private stopped = true
  private retryCount = 0
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null
  private stableTimer: ReturnType<typeof setTimeout> | null = null
  private readonly frameHandlers = new Map<string, Set<FrameHandler>>()
  private readonly statusHandlers = new Set<StatusHandler>()
  private readonly scopeRefs = new Map<string, number>()
  private readonly seenIds = new Set<string>()
  private readonly seenOrder: string[] = []
  private readonly dedupeLimit: number
  private readonly socketFactory: (url: string) => WebSocket
  private readonly minRetryMs: number
  private readonly maxRetryMs: number
  private readonly heartbeatMs: number
  private readonly stableMs: number
  private heartbeatTimer: ReturnType<typeof setInterval> | null = null
  private lastActivityAt = 0
  private authToken: string | null = null
  private authSentOn: WebSocket | null = null
  private readonly options: WsClientOptions

  constructor(options: WsClientOptions = {}) {
    this.options = options
    this.socketFactory = options.socketFactory ?? ((url) => new WebSocket(url))
    this.minRetryMs = options.minRetryMs ?? 500
    this.maxRetryMs = options.maxRetryMs ?? 30000
    this.dedupeLimit = options.dedupeLimit ?? 1000
    this.heartbeatMs = options.heartbeatMs ?? 0
    this.stableMs = options.stableMs ?? 5000
  }

  get url(): string {
    const u = this.options.url
    if (typeof u === 'function') return u()
    if (typeof u === 'string') return u
    return typeof location === 'undefined'
      ? 'ws://localhost/ws'
      : `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/ws`
  }

  get status(): WsStatus {
    return this.statusValue
  }

  connect(): void {
    if (!this.stopped) return
    this.stopped = false
    this.retryCount = 0
    this.openSocket('connecting')
  }

  close(): void {
    this.stopped = true
    this.stopHeartbeat()
    this.clearStableTimer()
    this.authSentOn = null
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer)
      this.reconnectTimer = null
    }
    this.socket?.close()
    this.socket = null
    this.setStatus('stopped')
  }

  reconnect(): void {
    if (this.stopped) return
    this.stopHeartbeat()
    this.clearStableTimer()
    this.authSentOn = null
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer)
      this.reconnectTimer = null
    }
    const s = this.socket
    this.socket = null
    if (s) {
      s.onopen = null
      s.onmessage = null
      s.onerror = null
      s.onclose = null
      s.close()
    }
    this.retryCount = 0
    this.openSocket('connecting')
  }

  on(type: string, handler: FrameHandler): () => void {
    let set = this.frameHandlers.get(type)
    if (!set) {
      set = new Set()
      this.frameHandlers.set(type, set)
    }
    set.add(handler)
    return () => {
      set.delete(handler)
      if (set.size === 0) this.frameHandlers.delete(type)
    }
  }

  onStatus(handler: StatusHandler): () => void {
    this.statusHandlers.add(handler)
    return () => this.statusHandlers.delete(handler)
  }

  subscribe(prefix: ScopePrefix, id: string): () => void {
    if (prefix === 'user') {
      // The server binds user:<uid> automatically on authentication. A
      // subscribe frame is silently dropped there, and an unsubscribe frame
      // would kick the connection out of its own auto-bound room — never send
      // either.
      console.warn('[ws] "user" scope is auto-bound by the server and cannot be subscribed or unsubscribed')
      return () => {}
    }
    const key = `${prefix}:${id}`
    const refs = (this.scopeRefs.get(key) ?? 0) + 1
    this.scopeRefs.set(key, refs)
    if (refs === 1) this.send('subscribe', { scope: prefix, id })
    return () => {
      const left = (this.scopeRefs.get(key) ?? 0) - 1
      if (left <= 0) {
        this.scopeRefs.delete(key)
        this.send('unsubscribe', { scope: prefix, id })
      } else {
        this.scopeRefs.set(key, left)
      }
    }
  }

  send(type: string, payload?: unknown): void {
    if (this.socket?.readyState !== WebSocket.OPEN) return
    this.socket.send(JSON.stringify({ type, payload }))
  }

  /**
   * F18: send the PAT auth frame ({type:'auth', payload:{token}}). The hub
   * accepts it inside the 30s post-connect grace window and the field resolves
   * from the nested payload (F16) — this is the machine-credential WS path
   * (agents), the browser path stays cookie-on-upgrade.
   *
   * The token is retained and re-sent on every subsequent (re)connect, and the
   * open handler waits for `confirmed:auth` before replaying scope
   * subscriptions so the server does not reject them as unauthenticated. Safe
   * to call before the socket opens or again with a refreshed token.
   */
  auth(token: string): void {
    this.authToken = token
    const socket = this.socket
    if (socket && socket.readyState === WebSocket.OPEN) {
      // Force a resend when the caller hands us a refreshed token.
      this.authSentOn = null
      this.sendAuth(socket)
    }
  }

  private sendAuth(socket: WebSocket): void {
    if (this.authToken === null || socket.readyState !== WebSocket.OPEN) return
    if (this.authSentOn === socket) return
    this.authSentOn = socket
    this.send('auth', { token: this.authToken })
  }

  private flushScopeSubscriptions(): void {
    for (const key of this.scopeRefs.keys()) {
      const sep = key.indexOf(':')
      const prefix = key.slice(0, sep) as ScopePrefix
      const id = key.slice(sep + 1)
      this.send('subscribe', { scope: prefix, id })
    }
  }

  private openSocket(nextStatus: WsStatus): void {
    let socket: WebSocket
    try {
      socket = this.socketFactory(this.url)
    } catch (err) {
      // A synchronous factory failure (invalid URL, CSP SecurityError) must
      // not leave the client stuck in `connecting` forever: roll into the
      // normal reconnect backoff so a later attempt or close() can proceed.
      console.error('[ws] socket factory threw', err)
      this.socket = null
      if (this.stopped) return
      this.setStatus(nextStatus)
      this.scheduleReconnect()
      return
    }
    this.socket = socket
    this.setStatus(nextStatus)
    socket.onopen = () => {
      if (this.stopped || this.socket !== socket) return
      this.authSentOn = null
      this.setStatus('open')
      // A status handler may have closed or reconnected the client
      // reentrantly; do not start a heartbeat or replay subscriptions on a
      // socket that is no longer current.
      if (this.stopped || this.socket !== socket) return
      this.startHeartbeat()
      if (this.stableMs > 0) {
        this.clearStableTimer()
        this.stableTimer = setTimeout(() => {
          this.stableTimer = null
          if (!this.stopped && this.socket === socket) this.retryCount = 0
        }, this.stableMs)
      } else {
        this.retryCount = 0
      }
      if (this.authToken !== null) {
        this.sendAuth(socket)
      } else {
        this.flushScopeSubscriptions()
      }
    }
    socket.onmessage = (ev: MessageEvent) => {
      this.lastActivityAt = Date.now()
      let frame: WsFrame
      try {
        frame = JSON.parse(String(ev.data)) as WsFrame
      } catch {
        return
      }
      if (typeof frame?.type !== 'string') return
      // Heartbeat acknowledgement (protocol-level pong or the hub's
      // rejected:control reply to an app-level ping) is internal state, not a
      // business frame — never surface it to handlers.
      if (isHeartbeatAck(frame)) return
      if (frame.type === 'confirmed:auth') {
        this.flushScopeSubscriptions()
      } else if (frame.type === 'rejected:auth') {
        // Allow a later auth() call (or reconnect) to retry with the token.
        this.authSentOn = null
      }
      this.dispatch(frame)
    }
    socket.onerror = () => {}
    socket.onclose = () => {
      if (this.stopped || this.socket !== socket) return
      this.scheduleReconnect()
    }
  }

  private startHeartbeat(): void {
    this.stopHeartbeat()
    if (this.heartbeatMs <= 0) return
    this.lastActivityAt = Date.now()
    this.heartbeatTimer = setInterval(() => {
      if (Date.now() - this.lastActivityAt >= this.heartbeatMs) {
        const s = this.socket
        this.socket = null
        this.stopHeartbeat()
        this.clearStableTimer()
        if (s) {
          s.onopen = null
          s.onmessage = null
          s.onerror = null
          s.onclose = null
          s.close()
        }
        this.scheduleReconnect()
        return
      }
      this.send('ping')
    }, Math.ceil(this.heartbeatMs / 2))
  }

  private stopHeartbeat(): void {
    if (this.heartbeatTimer !== null) {
      clearInterval(this.heartbeatTimer)
      this.heartbeatTimer = null
    }
  }

  private clearStableTimer(): void {
    if (this.stableTimer !== null) {
      clearTimeout(this.stableTimer)
      this.stableTimer = null
    }
  }

  private scheduleReconnect(): void {
    if (this.stopped) return
    this.socket = null
    this.stopHeartbeat()
    this.clearStableTimer()
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer)
      this.reconnectTimer = null
    }
    this.setStatus('reconnecting')
    const exponent = Math.min(this.retryCount, 30)
    const delay = Math.min(this.maxRetryMs, this.minRetryMs * 2 ** exponent)
    const jitter = delay * 0.3 * Math.random()
    this.retryCount += 1
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null
      if (!this.stopped) this.openSocket('reconnecting')
    }, delay + jitter)
  }

  private dispatch(frame: WsFrame): void {
    if (frame.event_id) {
      if (this.seenIds.has(frame.event_id)) return
      this.seenIds.add(frame.event_id)
      this.seenOrder.push(frame.event_id)
      if (this.seenOrder.length > this.dedupeLimit) {
        const evicted = this.seenOrder.shift()
        if (evicted !== undefined) this.seenIds.delete(evicted)
      }
    }
    const handlers = this.frameHandlers.get(frame.type)
    if (handlers) {
      for (const h of [...handlers]) {
        try {
          h(frame)
        } catch (err) {
          console.error(`[ws] handler for ${frame.type} threw`, err)
        }
      }
    }
    const wildcard = this.frameHandlers.get('*')
    if (wildcard) {
      for (const h of [...wildcard]) {
        try {
          h(frame)
        } catch (err) {
          console.error('[ws] wildcard handler threw', err)
        }
      }
    }
  }

  private setStatus(status: WsStatus): void {
    if (this.statusValue === status) return
    this.statusValue = status
    for (const h of [...this.statusHandlers]) {
      try {
        h(status)
      } catch (err) {
        console.error(`[ws] status handler for ${status} threw`, err)
      }
    }
  }
}

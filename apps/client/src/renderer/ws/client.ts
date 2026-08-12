import { ClientEvent, type Envelope } from '@miniwechat/shared'

export type WsState = 'connecting' | 'open' | 'closed'
export type WsEventHandler = (env: Envelope) => void
export type WsStateHandler = (state: WsState) => void

const HEARTBEAT_INTERVAL = 30_000
const ACK_TIMEOUT = 5_000
const RECONNECT_BASE = 1_000
const RECONNECT_MAX = 15_000

export interface PendingSend {
  env: Envelope
  timer: ReturnType<typeof setTimeout>
  retries: number
}

/**
 * WebSocket 客户端（M2）
 * - token 鉴权 + 30s 心跳
 * - 断线自动重连（指数退避），重连成功回调 onReconnected 供业务做增量同步
 * - sendWithAck：5s 超时未收 ACK 自动带同一 reqId 重发（服务端幂等去重）
 */
export class WsClient {
  private ws: WebSocket | null = null
  private heartbeatTimer: ReturnType<typeof setInterval> | null = null
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null
  private reconnectDelay = RECONNECT_BASE
  private manualClose = false

  private eventHandlers = new Map<string, WsEventHandler[]>()
  private stateHandlers: WsStateHandler[] = []
  private pending = new Map<string, PendingSend>()

  /** 重连成功回调（业务层注册做 /message/sync 补齐） */
  onReconnected: (() => void) | null = null

  constructor(
    private readonly baseUrl: string,
    private readonly getToken: () => string,
  ) {}

  connect(): void {
    this.manualClose = false
    this.doConnect()
  }

  private doConnect(): void {
    this.cleanupSocket()
    this.emitState('connecting')
    const token = this.getToken()
    if (!token) {
      return
    }

    const ws = new WebSocket(`${this.baseUrl}?token=${encodeURIComponent(token)}`)
    this.ws = ws

    ws.onopen = () => {
      const wasReconnect = this.reconnectDelay > RECONNECT_BASE
      this.reconnectDelay = RECONNECT_BASE
      this.emitState('open')
      this.startHeartbeat()
      if (wasReconnect) {
        this.onReconnected?.()
      }
    }
    ws.onclose = () => {
      this.stopHeartbeat()
      this.emitState('closed')
      this.ws = null
      this.scheduleReconnect()
    }
    ws.onerror = () => {
      ws.close()
    }
    ws.onmessage = (e: MessageEvent<string>) => {
      let env: Envelope
      try {
        env = JSON.parse(e.data) as Envelope
      } catch {
        return
      }
      // ACK 关联：清除待重发
      if (env.reqId && this.pending.has(env.reqId)) {
        const p = this.pending.get(env.reqId)!
        clearTimeout(p.timer)
        this.pending.delete(env.reqId)
      }
      this.dispatch(env)
    }
  }

  // ---------- 事件订阅 ----------

  on(event: string, handler: WsEventHandler): () => void {
    const list = this.eventHandlers.get(event) ?? []
    list.push(handler)
    this.eventHandlers.set(event, list)
    return () => {
      const arr = this.eventHandlers.get(event) ?? []
      this.eventHandlers.set(
        event,
        arr.filter((h) => h !== handler),
      )
    }
  }

  onState(handler: WsStateHandler): void {
    this.stateHandlers.push(handler)
  }

  private dispatch(env: Envelope): void {
    for (const h of this.eventHandlers.get(env.event) ?? []) {
      h(env)
    }
    for (const h of this.eventHandlers.get('*') ?? []) {
      h(env)
    }
  }

  private emitState(state: WsState): void {
    for (const h of this.stateHandlers) {
      h(state)
    }
  }

  // ---------- 发送 ----------

  send<T>(env: Envelope<T>): void {
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify(env))
    }
  }

  /**
   * 发送消息（带 ACK 重试）：reqId 由调用方生成并保持不变，
   * 超时未收 ACK 自动重发（服务端按 sender+reqId 幂等）
   */
  sendWithAck(env: Envelope): void {
    if (!env.reqId) {
      return
    }
    this.send(env)
    const existing = this.pending.get(env.reqId)
    if (existing) {
      clearTimeout(existing.timer)
    }
    const timer = setTimeout(() => {
      const p = this.pending.get(env.reqId!)
      if (!p) {
        return
      }
      p.retries += 1
      if (p.retries > 3) {
        this.pending.delete(env.reqId!)
        this.dispatch({
          event: 'message.sendFailed',
          reqId: env.reqId,
          ts: Date.now(),
          data: { reqId: env.reqId },
        })
        return
      }
      this.sendWithAck(p.env)
    }, ACK_TIMEOUT)
    this.pending.set(env.reqId, { env, timer, retries: existing?.retries ?? 0 })
  }

  ping(): void {
    this.send({ event: ClientEvent.HeartbeatPing, ts: Date.now() })
  }

  // ---------- 生命周期 ----------

  private scheduleReconnect(): void {
    if (this.manualClose || this.reconnectTimer) {
      return
    }
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null
      this.reconnectDelay = Math.min(this.reconnectDelay * 2, RECONNECT_MAX)
      this.doConnect()
    }, this.reconnectDelay)
  }

  private startHeartbeat(): void {
    this.stopHeartbeat()
    this.heartbeatTimer = setInterval(() => this.ping(), HEARTBEAT_INTERVAL)
  }

  private stopHeartbeat(): void {
    if (this.heartbeatTimer) {
      clearInterval(this.heartbeatTimer)
      this.heartbeatTimer = null
    }
  }

  private cleanupSocket(): void {
    if (this.ws) {
      this.ws.onclose = null
      this.ws.close()
      this.ws = null
    }
  }

  close(): void {
    this.manualClose = true
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer)
      this.reconnectTimer = null
    }
    this.stopHeartbeat()
    for (const p of this.pending.values()) {
      clearTimeout(p.timer)
    }
    this.pending.clear()
    this.cleanupSocket()
  }
}

/** 推导 WS 地址：开发走 vite 代理（同源 /ws），生产用 VITE_WS_URL */
export function resolveWsUrl(): string {
  const envUrl: string | undefined = import.meta.env.VITE_WS_URL
  if (envUrl) {
    return envUrl
  }
  const proto = location.protocol === 'https:' ? 'wss' : 'ws'
  return `${proto}://${location.host}/ws`
}

import { ClientEvent, type Envelope } from '@miniwechat/shared'

export type WsState = 'connecting' | 'open' | 'closed' | 'error'
export type WsEventHandler = (env: Envelope) => void
export type WsStateHandler = (state: WsState) => void

const HEARTBEAT_INTERVAL = 30_000

/**
 * 原生 WebSocket 客户端（M1：token 鉴权 + 自动心跳）
 * TODO(M2): 自动重连（指数退避）、ACK 超时重发、事件分发器
 */
export class WsClient {
  private ws: WebSocket | null = null
  private heartbeatTimer: ReturnType<typeof setInterval> | null = null

  constructor(
    private readonly baseUrl: string,
    private readonly token: string,
  ) {}

  connect(onEvent: WsEventHandler, onState: WsStateHandler): void {
    onState('connecting')
    this.ws = new WebSocket(`${this.baseUrl}?token=${encodeURIComponent(this.token)}`)

    this.ws.onopen = () => {
      onState('open')
      this.startHeartbeat()
    }
    this.ws.onclose = () => {
      this.stopHeartbeat()
      onState('closed')
    }
    this.ws.onerror = () => onState('error')
    this.ws.onmessage = (e: MessageEvent<string>) => {
      try {
        onEvent(JSON.parse(e.data) as Envelope)
      } catch {
        // 忽略无法解析的帧
      }
    }
  }

  send<T>(env: Envelope<T>): void {
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify(env))
    }
  }

  ping(): void {
    this.send({ event: ClientEvent.HeartbeatPing, ts: Date.now() })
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

  close(): void {
    this.stopHeartbeat()
    this.ws?.close()
    this.ws = null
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

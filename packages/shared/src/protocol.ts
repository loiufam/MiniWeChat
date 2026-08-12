/**
 * WebSocket 事件信封与协议类型定义
 * 事实源：docs/04-接口与协议设计.md
 * 注意：Go 服务端在 server/internal/gateway/envelope.go 维护同构结构体，修改需同步两侧
 */

/** 事件信封（双向统一） */
export interface Envelope<T = unknown> {
  /** 事件名，点分命名 `域.动作` */
  event: string
  /** 客户端生成的 UUID，用于 ACK 关联与幂等去重；服务端主动推送时为空 */
  reqId?: string
  /** 发送方毫秒时间戳（仅参考，存储以服务端为准） */
  ts: number
  data?: T
}

/** 客户端 → 服务端事件 */
export const ClientEvent = {
  HeartbeatPing: 'heartbeat.ping',
  MessageSend: 'message.send',
  MessageRead: 'message.read',
  Typing: 'typing',
} as const

/** 服务端 → 客户端事件 */
export const ServerEvent = {
  Connected: 'connected',
  HeartbeatPong: 'heartbeat.pong',
  MessageSendAck: 'message.sendAck',
  MessageNew: 'message.new',
  MessageReadAck: 'message.readAck',
  MessageRecalled: 'message.recalled',
  FriendRequestNew: 'friend.request.new',
  FriendRequestAgreed: 'friend.request.agreed',
  GroupEvent: 'group.event',
  Error: 'error',
} as const

/** 消息类型：1文本 2图片 3文件 4系统通知 */
export enum MsgType {
  Text = 1,
  Image = 2,
  File = 3,
  System = 4,
}

// ---------- payload ----------

export interface UserInfo {
  id: number
  username: string
  nickname: string
  avatar: string
  gender: 0 | 1 | 2
  signature: string
}

export interface ConnectedPayload {
  connId: string
  userInfo: UserInfo
  serverTime: number
}

export interface HeartbeatPongPayload {
  serverTime: number
}

export interface ErrorPayload {
  code: number
  message: string
}

export interface MessageSendReq {
  conversationId: number
  msgType: MsgType
  /** 文本内容，或图片/文件元信息 JSON 字符串 */
  content: string
}

export interface MessageSendAckPayload {
  reqId: string
  msgId: number
  seq: number
  createdAt: string
}

export interface MessageNewPayload {
  msgId: number
  conversationId: number
  seq: number
  senderId: number
  msgType: MsgType
  content: string
  createdAt: string
}

export interface MessageReadReq {
  conversationId: number
  lastReadSeq: number
}

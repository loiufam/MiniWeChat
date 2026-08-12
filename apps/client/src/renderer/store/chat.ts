import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import {
  ClientEvent,
  MsgType,
  ServerEvent,
  type ConversationItem,
  type MessageNewPayload,
  type MessageReadAckPayload,
  type MessageRecord,
  type MessageSendAckPayload,
} from '@miniwechat/shared'
import { convApi, msgApi } from '../api/http'
import { useAuthStore } from './auth'
import { resolveWsUrl, WsClient, type WsState } from '../ws/client'
import { useContactStore } from './contact'

export interface ChatMessage {
  msgId: number
  conversationId: number
  seq: number
  senderId: number
  msgType: MsgType
  content: string
  status: 0 | 1
  createdAt: string
  /** 本地状态：sending(发送中) | sent | failed */
  sendState: 'sending' | 'sent' | 'failed'
  reqId?: string
}

const lastSeqKey = (uid: number) => `mw_last_seq_${uid}`

export const useChatStore = defineStore('chat', () => {
  const auth = useAuthStore()

  const wsState = ref<WsState>('closed')
  const conversations = ref<ConversationItem[]>([])
  const activeConvId = ref<number>(0)
  const messages = ref<Map<number, ChatMessage[]>>(new Map())
  /** 对端已读游标：conversationId -> lastReadSeq */
  const peerReadSeq = ref<Map<number, number>>(new Map())
  /** 本地持久化的每会话已同步最大 seq */
  const lastSyncedSeq = ref<Map<number, number>>(loadLastSeq())

  let client: WsClient | null = null

  const activeConv = computed(() => conversations.value.find((c) => c.id === activeConvId.value))

  function loadLastSeq(): Map<number, number> {
    try {
      const uid = auth.user?.id
      if (!uid) return new Map()
      const raw = localStorage.getItem(lastSeqKey(uid))
      return raw
        ? new Map(Object.entries(JSON.parse(raw)).map(([k, v]) => [Number(k), v as number]))
        : new Map()
    } catch {
      return new Map()
    }
  }

  function persistLastSeq(): void {
    const uid = auth.user?.id
    if (!uid) return
    localStorage.setItem(lastSeqKey(uid), JSON.stringify(Object.fromEntries(lastSyncedSeq.value)))
  }

  function getSyncedSeq(convId: number): number {
    return lastSyncedSeq.value.get(convId) ?? 0
  }

  function bumpSyncedSeq(convId: number, seq: number): void {
    if (seq > getSyncedSeq(convId)) {
      lastSyncedSeq.value.set(convId, seq)
      persistLastSeq()
    }
  }

  // ---------- WS 生命周期 ----------

  function connectWs(): void {
    if (client) return
    client = new WsClient(resolveWsUrl(), () => auth.accessToken)
    client.onState((s) => (wsState.value = s))
    client.onReconnected = () => void syncAll()

    client.on(ServerEvent.MessageNew, (env) => {
      const p = env.data as MessageNewPayload
      receiveMessage(p)
    })
    client.on(ServerEvent.MessageSendAck, (env) => {
      const p = env.data as MessageSendAckPayload & { code?: number }
      onSendAck(p)
    })
    client.on('message.sendFailed', (env) => {
      const reqId = (env.data as { reqId: string }).reqId
      markSendFailed(reqId)
    })
    client.on(ServerEvent.MessageReadAck, (env) => {
      const p = env.data as MessageReadAckPayload
      peerReadSeq.value.set(p.conversationId, p.lastReadSeq)
    })
    client.on(ServerEvent.MessageRecalled, (env) => {
      const p = env.data as { msgId: number; conversationId: number }
      applyRecall(p.conversationId, p.msgId)
    })

    client.connect()
  }

  function disconnectWs(): void {
    client?.close()
    client = null
  }

  function getClient(): WsClient | null {
    return client
  }

  // ---------- 会话 ----------

  async function loadConversations(): Promise<void> {
    conversations.value = await convApi.list()
  }

  async function openConversationWith(targetUserId: number): Promise<number> {
    const { conversationId } = await convApi.openSingle(targetUserId)
    await loadConversations()
    activeConvId.value = conversationId
    await ensureHistory(conversationId)
    return conversationId
  }

  function setActive(convId: number): void {
    activeConvId.value = convId
    void ensureHistory(convId)
    markRead(convId)
  }

  // ---------- 消息 ----------

  function convMessages(convId: number): ChatMessage[] {
    return messages.value.get(convId) ?? []
  }

  /** 首次进入会话：拉一页历史（本地缓存优先由 lastSyncedSeq 保证增量） */
  async function ensureHistory(convId: number): Promise<void> {
    if (messages.value.has(convId)) return
    const list = await msgApi.history(convId, 0, 30)
    const sorted = [...list].sort((a, b) => a.seq - b.seq)
    messages.value.set(convId, sorted.map(toChatMessage))
    if (sorted.length > 0) {
      bumpSyncedSeq(convId, sorted[sorted.length - 1].seq)
    }
  }

  /** 向上翻页加载更早消息 */
  async function loadOlder(convId: number): Promise<number> {
    const current = convMessages(convId)
    const oldest = current.length > 0 ? current[0].seq : 0
    const list = await msgApi.history(convId, oldest, 30)
    if (list.length === 0) return 0
    const older = [...list].sort((a, b) => a.seq - b.seq).map(toChatMessage)
    messages.value.set(convId, [...older, ...current])
    return list.length
  }

  /** 断线重连/上线后增量补齐所有会话 */
  async function syncAll(): Promise<void> {
    await loadConversations()
    for (const conv of conversations.value) {
      try {
        const list = await msgApi.sync(conv.id, getSyncedSeq(conv.id))
        if (list.length > 0) {
          mergeMessages(conv.id, list)
        }
      } catch {
        // 单会话失败不阻塞整体
      }
    }
  }

  function mergeMessages(convId: number, records: MessageRecord[]): void {
    const existing = messages.value.get(convId) ?? []
    const existIds = new Set(existing.map((m) => m.msgId))
    const fresh = records.filter((r) => !existIds.has(r.msgId)).map(toChatMessage)
    if (fresh.length > 0) {
      const merged = [...existing, ...fresh].sort((a, b) => a.seq - b.seq)
      messages.value.set(convId, merged)
      bumpSyncedSeq(convId, merged[merged.length - 1].seq)
    }
  }

  /** 发送文本消息：本地插入发送中气泡 → WS 发送 → ACK 更新 */
  function sendText(convId: number, content: string): void {
    const reqId = crypto.randomUUID()
    const me = auth.user!.id
    const localMsg: ChatMessage = {
      msgId: 0,
      conversationId: convId,
      seq: getSyncedSeq(convId) + 1, // 预占位，ACK 后替换为服务端 seq
      senderId: me,
      msgType: MsgType.Text,
      content,
      status: 1,
      createdAt: new Date().toISOString(),
      sendState: 'sending',
      reqId,
    }
    messages.value.set(convId, [...convMessages(convId), localMsg])
    client?.sendWithAck({
      event: ClientEvent.MessageSend,
      reqId,
      ts: Date.now(),
      data: { conversationId: convId, msgType: MsgType.Text, content },
    })
  }

  /** 失败重发：复用同一 reqId */
  function resend(convId: number, reqId: string): void {
    const list = convMessages(convId)
    const target = list.find((m) => m.reqId === reqId)
    if (!target) return
    target.sendState = 'sending'
    messages.value.set(convId, [...list])
    client?.sendWithAck({
      event: ClientEvent.MessageSend,
      reqId,
      ts: Date.now(),
      data: { conversationId: convId, msgType: target.msgType, content: target.content },
    })
  }

  function receiveMessage(p: MessageNewPayload): void {
    mergeMessages(p.conversationId, [
      {
        msgId: p.msgId,
        conversationId: p.conversationId,
        seq: p.seq,
        senderId: p.senderId,
        msgType: p.msgType,
        content: p.content,
        status: 1,
        createdAt: p.createdAt,
      },
    ])
    void loadConversations()
    // 正在看这个会话 → 立即上报已读
    if (p.conversationId === activeConvId.value) {
      markRead(p.conversationId)
    }
  }

  function onSendAck(p: MessageSendAckPayload & { code?: number }): void {
    if (p.code !== undefined && p.code !== 0) {
      markSendFailed(p.reqId)
      return
    }
    const list = convMessages(p.conversationId)
    const idx = list.findIndex((m) => m.reqId === p.reqId)
    if (idx >= 0) {
      list[idx] = {
        ...list[idx],
        msgId: p.msgId,
        seq: p.seq,
        createdAt: p.createdAt,
        sendState: 'sent',
      }
      messages.value.set(p.conversationId, [...list])
      bumpSyncedSeq(p.conversationId, p.seq)
    }
    void loadConversations()
  }

  function markSendFailed(reqId: string): void {
    for (const [convId, list] of messages.value) {
      const idx = list.findIndex((m) => m.reqId === reqId)
      if (idx >= 0) {
        list[idx] = { ...list[idx], sendState: 'failed' }
        messages.value.set(convId, [...list])
        return
      }
    }
  }

  function applyRecall(convId: number, msgId: number): void {
    const list = convMessages(convId)
    const idx = list.findIndex((m) => m.msgId === msgId)
    if (idx >= 0) {
      list[idx] = { ...list[idx], status: 0 }
      messages.value.set(convId, [...list])
    }
  }

  // ---------- 已读 ----------

  function markRead(convId: number): void {
    const list = convMessages(convId)
    if (list.length === 0) return
    const maxSeq = list[list.length - 1].seq
    client?.send({
      event: ClientEvent.MessageRead,
      ts: Date.now(),
      data: { conversationId: convId, lastReadSeq: maxSeq },
    })
    // 本地未读清零
    const conv = conversations.value.find((c) => c.id === convId)
    if (conv) {
      conv.unread = 0
    }
  }

  async function recallMessage(convId: number, msgId: number): Promise<void> {
    await msgApi.recall(msgId)
    applyRecall(convId, msgId)
  }

  // ---------- 好友事件联动 ----------

  function bindContactEvents(): void {
    const contact = useContactStore()
    client?.on(ServerEvent.FriendRequestNew, () => contact.loadRequests())
    client?.on(ServerEvent.FriendRequestAgreed, () => {
      void contact.loadFriends()
      void loadConversations()
    })
    client?.on(ServerEvent.FriendDeleted, () => {
      void contact.loadFriends()
      void loadConversations()
    })
  }

  function toChatMessage(r: MessageRecord): ChatMessage {
    return {
      msgId: r.msgId,
      conversationId: r.conversationId,
      seq: r.seq,
      senderId: r.senderId,
      msgType: r.msgType,
      content: r.content,
      status: r.status,
      createdAt: r.createdAt,
      sendState: 'sent',
    }
  }

  return {
    wsState,
    conversations,
    activeConvId,
    activeConv,
    messages,
    peerReadSeq,
    convMessages,
    connectWs,
    disconnectWs,
    getClient,
    bindContactEvents,
    loadConversations,
    openConversationWith,
    setActive,
    loadOlder,
    syncAll,
    sendText,
    resend,
    markRead,
    recallMessage,
  }
})

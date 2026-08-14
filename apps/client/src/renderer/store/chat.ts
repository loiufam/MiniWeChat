import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { ElMessage } from 'element-plus'
import {
  ClientEvent,
  MsgType,
  ServerEvent,
  type ConversationItem,
  type FileContent,
  type MessageNewPayload,
  type MessageReadAckPayload,
  type MessageRecord,
  type MessageSendAckPayload,
  type RedPacketGrabbedPayload,
} from '@miniwechat/shared'
import { convApi, msgApi } from '../api/http'
import { useAuthStore } from './auth'
import { resolveWsUrl, WsClient, type WsState } from '../ws/client'
import { useContactStore } from './contact'
import { useGroupStore } from './group'
import { useRedPacketStore } from './redpacket'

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
  /** 本次运行内已拉过历史首页的会话（WS 推送可能只带来零星新消息，不等于已加载历史） */
  const historyLoaded = new Set<number>()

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
    client.on(ServerEvent.RedPacketGrabbed, (env) => {
      const p = env.data as RedPacketGrabbedPayload
      useRedPacketStore().onGrabbed(p, auth.user?.id)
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
    const list = await convApi.list()
    // 正在查看的会话视为已读，覆盖服务端尚未同步的未读数（避免已读上报与列表刷新竞态导致红点重现）
    const active = list.find((c) => c.id === activeConvId.value)
    if (active) {
      active.unread = 0
    }
    conversations.value = list
  }

  async function openConversationWith(targetUserId: number): Promise<number> {
    const { conversationId } = await convApi.openSingle(targetUserId)
    await loadConversations()
    activeConvId.value = conversationId
    await ensureHistory(conversationId)
    markRead(conversationId)
    return conversationId
  }

  /** 打开群会话（群创建/群列表点击后进入） */
  async function openGroupConversation(conversationId: number): Promise<void> {
    await loadConversations()
    activeConvId.value = conversationId
    await ensureHistory(conversationId)
    markRead(conversationId)
  }

  function setActive(convId: number): void {
    // 再次点击当前会话则关闭（回到微信图标占位）
    if (activeConvId.value === convId) {
      activeConvId.value = 0
      return
    }
    activeConvId.value = convId
    // 等历史消息就绪后再上报已读，否则消息列表为空会导致 markRead 提前返回、红点前端不消
    void ensureHistory(convId).then(() => markRead(convId))
  }

  function closeActive(): void {
    activeConvId.value = 0
  }

  /** 删除会话记录：服务端清除游标推进 + 本地状态清理（对端发新消息后会话重现） */
  async function removeConversation(convId: number): Promise<void> {
    await convApi.remove(convId)
    conversations.value = conversations.value.filter((c) => c.id !== convId)
    messages.value.delete(convId)
    peerReadSeq.value.delete(convId)
    historyLoaded.delete(convId)
    if (lastSyncedSeq.value.delete(convId)) {
      persistLastSeq()
    }
    if (activeConvId.value === convId) {
      activeConvId.value = 0
    }
  }

  // ---------- 消息 ----------

  function convMessages(convId: number): ChatMessage[] {
    return messages.value.get(convId) ?? []
  }

  /** 进入会话：首次拉一页最新历史；之后每次进入都增量同步，保证打开即最新 */
  async function ensureHistory(convId: number): Promise<void> {
    try {
      if (!historyLoaded.has(convId)) {
        // 首次进入：拉最新一页历史（与 WS 推送的零星消息合并，按 seq 去重排序）
        const list = await msgApi.history(convId, 0, 30)
        mergeMessages(convId, list)
        historyLoaded.add(convId)
        return
      }
      // 再次进入：增量补齐缓存之后的新消息
      const fresh = await msgApi.sync(convId, getSyncedSeq(convId))
      mergeMessages(convId, fresh)
    } catch {
      // 拉取失败时仍展示本地缓存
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

  /** 单会话增量同步：REST 触发的消息（如发红包）服务端不会回推给发送者自己 */
  async function syncConversation(convId: number): Promise<void> {
    try {
      const list = await msgApi.sync(convId, getSyncedSeq(convId))
      if (list.length > 0) mergeMessages(convId, list)
      await loadConversations()
    } catch {
      // 同步失败不影响已发出的红包，下次进入会话会补齐
    }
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

  /** 发送消息（文本/图片/表情通用）：本地插入发送中气泡 → WS 发送 → ACK 更新 */
  function sendMessage(convId: number, msgType: MsgType, content: string): void {
    const reqId = crypto.randomUUID()
    const me = auth.user!.id
    const localMsg: ChatMessage = {
      msgId: 0,
      conversationId: convId,
      seq: getSyncedSeq(convId) + 1, // 预占位，ACK 后替换为服务端 seq
      senderId: me,
      msgType,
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
      data: { conversationId: convId, msgType, content },
    })
  }

  /** 发送文本消息 */
  function sendText(convId: number, content: string): void {
    sendMessage(convId, MsgType.Text, content)
  }

  /** 发送图片消息（content 为 ImageContent JSON） */
  function sendImage(convId: number, url: string): void {
    sendMessage(convId, MsgType.Image, JSON.stringify({ url }))
  }

  /** 发送文件消息（content 为 FileContent JSON） */
  function sendFile(convId: number, meta: FileContent): void {
    sendMessage(convId, MsgType.File, JSON.stringify(meta))
  }

  /** 发送表情消息（content 为表情图片 URL 或标识） */
  function sendEmoji(convId: number, emoji: string): void {
    sendMessage(convId, MsgType.Emoji, emoji)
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

  function onSendAck(p: MessageSendAckPayload & { code?: number; message?: string }): void {
    if (p.code !== undefined && p.code !== 0) {
      markSendFailed(p.reqId)
      // 携带服务端失败原因（如「对方不是你的好友」）
      ElMessage.warning(p.message || '发送失败')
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
    // 本地未读先清零，红点立即消失
    const conv = conversations.value.find((c) => c.id === convId)
    if (conv) {
      conv.unread = 0
    }
    const list = convMessages(convId)
    if (list.length === 0) return
    const maxSeq = list[list.length - 1].seq
    client?.send({
      event: ClientEvent.MessageRead,
      ts: Date.now(),
      data: { conversationId: convId, lastReadSeq: maxSeq },
    })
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
      // 对方同意了我的申请：刷新好友与「我发出的」处理结果
      void contact.loadFriends()
      void contact.loadSentRequests()
      void loadConversations()
    })
    client?.on(ServerEvent.FriendDeleted, () => {
      // 服务端已清理双方之间的申请记录，新的朋友列表同步刷新
      void contact.loadFriends()
      void contact.loadRequests()
      void contact.loadSentRequests()
      void loadConversations()
    })
    client?.on(ServerEvent.GroupEvent, (env) => {
      const p = env.data as { groupId: number; type: string; target?: number | number[] }
      handleGroupEvent(p)
    })
  }

  /** 群事件联动：刷新群列表与会话列表；本人被移出/群解散时关闭对应会话 */
  function handleGroupEvent(p: {
    groupId: number
    type: string
    target?: number | number[]
  }): void {
    const group = useGroupStore()
    void group.loadGroups()

    const me = auth.user?.id
    const affectsMe =
      p.type === 'dissolved' ||
      (p.type === 'kicked' &&
        (p.target === me || (Array.isArray(p.target) && p.target.includes(me!))))

    if (affectsMe) {
      const conv = conversations.value.find((c) => c.type === 2 && c.targetId === p.groupId)
      if (conv && conv.id === activeConvId.value) {
        activeConvId.value = 0
      }
    }
    void loadConversations()
    // 已在该群详情页则刷新成员
    if (group.details.has(p.groupId) && p.type !== 'dissolved') {
      void group.loadDetail(p.groupId)
    }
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
    openGroupConversation,
    setActive,
    closeActive,
    removeConversation,
    loadOlder,
    syncAll,
    syncConversation,
    sendText,
    sendImage,
    sendFile,
    sendEmoji,
    resend,
    markRead,
    recallMessage,
  }
})

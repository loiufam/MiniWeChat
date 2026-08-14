<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Loading, Picture, Close, More, Folder, Download } from '@element-plus/icons-vue'
import { userApi, uploadApi } from '../api/http'
import { useAuthStore } from '../store/auth'
import { useChatStore, type ChatMessage } from '../store/chat'
import { useContactStore } from '../store/contact'
import { useGroupStore } from '../store/group'
import { useRedPacketStore } from '../store/redpacket'
import { MsgType, type FileContent, type RedPacketContent, type UserInfo } from '@miniwechat/shared'
import { EMOJI_LIST } from '../constants/emoji'
import UserProfileDialog from './UserProfileDialog.vue'
import GroupInfoDrawer from './GroupInfoDrawer.vue'
import SendRedPacketDialog from './SendRedPacketDialog.vue'
import RedPacketDetailDialog from './RedPacketDetailDialog.vue'

const auth = useAuthStore()
const chat = useChatStore()
const contact = useContactStore()
const group = useGroupStore()
const redPacket = useRedPacketStore()

/** 与服务端 upload 限额保持一致 */
const MAX_IMAGE_MB = 10
const MAX_FILE_MB = 50
const RECALL_WINDOW_MS = 2 * 60 * 1000

const input = ref('')
const listRef = ref<HTMLElement>()
const loadingOlder = ref(false)
const noMoreHistory = ref(false)
const imageInput = ref<HTMLInputElement>()
const fileInput = ref<HTMLInputElement>()
const emojiVisible = ref(false)
const uploading = ref(false)
const uploadPercent = ref(0)
const uploadLabel = ref('')
const dragOver = ref(false)
/** 每秒推进的时钟，用于撤回按钮到期自动消失 */
const now = ref(Date.now())
let clockTimer: number | undefined

const msgs = computed<ChatMessage[]>(() => chat.convMessages(chat.activeConvId))
const peerRead = computed(() => chat.peerReadSeq.get(chat.activeConvId) ?? 0)

// ---------- 群聊上下文 ----------
const isGroup = computed(() => chat.activeConv?.type === 2)
const groupId = computed(() => (isGroup.value ? (chat.activeConv?.targetId ?? 0) : 0))
const groupDrawerVisible = ref(false)

/** 群成员资料索引：userId -> {nickname/alias, avatar} */
const groupMemberMap = computed(() => {
  const map = new Map<number, { name: string; avatar: string }>()
  if (!isGroup.value) return map
  const detail = group.details.get(groupId.value)
  detail?.members.forEach((m) => {
    map.set(m.userId, { name: m.alias || m.nickname, avatar: m.avatar })
  })
  return map
})

function openGroupDrawer(): void {
  if (groupId.value) groupDrawerVisible.value = true
}

// 进入群会话时预取成员资料，保证头像/昵称展示
watch(
  () => chat.activeConvId,
  () => {
    if (isGroup.value && groupId.value && !group.details.has(groupId.value)) {
      void group.loadDetail(groupId.value)
    }
  },
  { immediate: true },
)

// ---------- 头像资料预览 ----------
const profileVisible = ref(false)
const profileUser = ref<UserInfo | null>(null)
const profileLoading = ref(false)
const userCache = new Map<number, UserInfo>()

function avatarOf(senderId: number): string | undefined {
  if (senderId === auth.user?.id) return auth.user?.avatar || undefined
  const gm = groupMemberMap.value.get(senderId)
  if (gm?.avatar) return gm.avatar
  return userCache.get(senderId)?.avatar || chat.activeConv?.avatar || undefined
}

function displayName(senderId: number): string {
  if (senderId === auth.user?.id) return auth.user?.nickname ?? ''
  const gm = groupMemberMap.value.get(senderId)
  if (gm?.name) return gm.name
  return userCache.get(senderId)?.nickname ?? chat.activeConv?.name ?? ''
}

function nameCharOf(senderId: number): string {
  return (displayName(senderId) || '?').charAt(0)
}

function isSystem(m: ChatMessage): boolean {
  return m.msgType === MsgType.System
}

async function openProfile(senderId: number): Promise<void> {
  profileVisible.value = true
  const cached = senderId === auth.user?.id ? auth.user : userCache.get(senderId)
  if (cached) {
    profileUser.value = cached
    return
  }
  profileLoading.value = true
  profileUser.value = null
  try {
    const u = await userApi.getById(senderId)
    userCache.set(senderId, u)
    profileUser.value = u
  } catch {
    ElMessage.error('获取用户信息失败')
    profileVisible.value = false
  } finally {
    profileLoading.value = false
  }
}

const lastMyMsg = computed(() => {
  const me = auth.user?.id
  for (let i = msgs.value.length - 1; i >= 0; i--) {
    if (msgs.value[i].senderId === me && msgs.value[i].sendState === 'sent') {
      return msgs.value[i]
    }
  }
  return null
})

const readHint = computed(() => {
  if (isGroup.value) return ''
  if (!lastMyMsg.value || lastMyMsg.value.seq <= 0) return ''
  return peerRead.value >= lastMyMsg.value.seq ? '已读' : '未读'
})

watch(
  () => msgs.value.length,
  async () => {
    await nextTick()
    scrollToBottom()
  },
)

watch(
  () => chat.activeConvId,
  async () => {
    noMoreHistory.value = false
    await nextTick()
    scrollToBottom()
  },
)

// 重新进入会话时组件重新挂载（v-if 销毁/重建），
// 此时消息已在缓存、两个 watcher 都不会触发，需挂载后主动滚到底部
onMounted(async () => {
  clockTimer = window.setInterval(() => (now.value = Date.now()), 1000)
  await nextTick()
  scrollToBottom()
})

onBeforeUnmount(() => {
  if (clockTimer) window.clearInterval(clockTimer)
})

function scrollToBottom(): void {
  if (listRef.value) {
    listRef.value.scrollTop = listRef.value.scrollHeight
  }
}

async function onScroll(): Promise<void> {
  const el = listRef.value
  if (!el || el.scrollTop > 40 || loadingOlder.value || noMoreHistory.value) return
  loadingOlder.value = true
  const prevHeight = el.scrollHeight
  try {
    const loaded = await chat.loadOlder(chat.activeConvId)
    if (loaded === 0) noMoreHistory.value = true
    await nextTick()
    el.scrollTop = el.scrollHeight - prevHeight // 保持视口位置
  } finally {
    loadingOlder.value = false
  }
}

/** 单聊且对方已非好友时禁止发送（删除好友后不能互发信息） */
const peerBlocked = computed(() => {
  const conv = chat.activeConv
  return !!conv && conv.type === 1 && !contact.isFriend(conv.targetId)
})

function send(): void {
  const text = input.value.trim()
  if (!text || !chat.activeConvId || peerBlocked.value) return
  chat.sendText(chat.activeConvId, text)
  input.value = ''
}

function onPickEmoji(emoji: string): void {
  if (!chat.activeConvId) return
  chat.sendEmoji(chat.activeConvId, emoji)
  emojiVisible.value = false
}

function triggerImageUpload(): void {
  imageInput.value?.click()
}

function triggerFileUpload(): void {
  fileInput.value?.click()
}

/** 统一的上传前置校验与进度管理 */
async function runUpload(label: string, task: (onProgress: (p: number) => void) => Promise<void>) {
  uploading.value = true
  uploadPercent.value = 0
  uploadLabel.value = label
  try {
    await task((p) => (uploadPercent.value = p))
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '上传失败')
  } finally {
    uploading.value = false
    uploadPercent.value = 0
    uploadLabel.value = ''
  }
}

async function uploadImage(file: File): Promise<void> {
  if (file.size > MAX_IMAGE_MB * 1024 * 1024) {
    ElMessage.warning(`图片不能超过 ${MAX_IMAGE_MB}MB`)
    return
  }
  const convId = chat.activeConvId
  await runUpload(`发送图片 ${file.name}`, async (onProgress) => {
    const url = await uploadApi.image(file, 'image', onProgress)
    chat.sendImage(convId, url)
  })
}

async function uploadFile(file: File): Promise<void> {
  if (file.size > MAX_FILE_MB * 1024 * 1024) {
    ElMessage.warning(`文件不能超过 ${MAX_FILE_MB}MB`)
    return
  }
  const convId = chat.activeConvId
  await runUpload(`发送文件 ${file.name}`, async (onProgress) => {
    const meta = await uploadApi.file(file, onProgress)
    chat.sendFile(convId, meta)
  })
}

async function onImageChange(e: Event): Promise<void> {
  const target = e.target as HTMLInputElement
  const file = target.files?.[0]
  target.value = '' // 允许重复选同一文件
  if (!file || !chat.activeConvId) return
  await uploadImage(file)
}

async function onFileChange(e: Event): Promise<void> {
  const target = e.target as HTMLInputElement
  const file = target.files?.[0]
  target.value = ''
  if (!file || !chat.activeConvId) return
  await uploadFile(file)
}

// ---------- 拖拽 / 粘贴发送 ----------

async function dispatchUpload(file: File): Promise<void> {
  if (file.type.startsWith('image/')) {
    await uploadImage(file)
  } else {
    await uploadFile(file)
  }
}

async function onDrop(e: DragEvent): Promise<void> {
  dragOver.value = false
  if (!chat.activeConvId || uploading.value) return
  const file = e.dataTransfer?.files?.[0]
  if (file) await dispatchUpload(file)
}

async function onPaste(e: ClipboardEvent): Promise<void> {
  if (!chat.activeConvId || uploading.value) return
  const item = Array.from(e.clipboardData?.items ?? []).find((i) => i.kind === 'file')
  const file = item?.getAsFile()
  if (file) {
    e.preventDefault()
    await dispatchUpload(file)
  }
}

// ---------- 消息内容解析 ----------

function imageUrl(m: ChatMessage): string {
  try {
    return (JSON.parse(m.content) as { url: string }).url
  } catch {
    return m.content
  }
}

function fileMeta(m: ChatMessage): FileContent {
  try {
    const meta = JSON.parse(m.content) as FileContent
    return { url: meta.url, name: meta.name || '未知文件', size: meta.size ?? 0, ext: meta.ext }
  } catch {
    return { url: m.content, name: '未知文件', size: 0 }
  }
}

function fmtSize(bytes: number): string {
  if (!bytes) return ''
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

function fileIconText(meta: FileContent): string {
  const ext = (meta.ext || meta.name.split('.').pop() || '').toUpperCase()
  return ext.slice(0, 4) || 'FILE'
}

function downloadFile(m: ChatMessage): void {
  const meta = fileMeta(m)
  const a = document.createElement('a')
  a.href = meta.url
  a.download = meta.name
  a.target = '_blank'
  a.rel = 'noopener'
  document.body.appendChild(a)
  a.click()
  a.remove()
}

// ---------- 红包 ----------

const sendRpVisible = ref(false)
const rpDetailVisible = ref(false)
const rpDetailId = ref(0)

/** 群成员数（发红包对话框提示份数参考） */
const groupMemberCount = computed(() => group.details.get(groupId.value)?.memberCount ?? 0)

function rpContent(m: ChatMessage): RedPacketContent {
  try {
    const c = JSON.parse(m.content) as RedPacketContent
    return { redPacketId: c.redPacketId ?? 0, blessing: c.blessing || '恭喜发财，大吉大利' }
  } catch {
    return { redPacketId: 0, blessing: '恭喜发财，大吉大利' }
  }
}

function rpView(m: ChatMessage) {
  return redPacket.view(rpContent(m).redPacketId)
}

/** 气泡副标题：优先展示终态，其次展示我的领取结果 */
function rpSubText(m: ChatMessage): string {
  const v = rpView(m)
  if (v.expired) return '红包已过期'
  if (v.grabbedByMe) return `已领取 ¥${(v.myAmount / 100).toFixed(2)}`
  if (v.finished) return '红包已被抢完'
  return '领取红包'
}

/** 已成终态（抢完/过期/我已领）的红包气泡置灰 */
function rpDimmed(m: ChatMessage): boolean {
  const v = rpView(m)
  return v.expired || v.finished || v.grabbedByMe
}

function openSendRp(): void {
  if (!chat.activeConvId) return
  sendRpVisible.value = true
}

/** 发红包成功：服务端广播时跳过发送者自己，需主动增量同步把红包消息拉回本地 */
function onRpSent(): void {
  void chat.syncConversation(chat.activeConvId)
}

function openRpDetail(id: number): void {
  if (!id) return
  rpDetailId.value = id
  rpDetailVisible.value = true
}

/**
 * 点击红包气泡：
 * 已领过/已抢完/已过期直接看详情，否则先抢，抢到后再展示详情。
 */
async function onClickRedPacket(m: ChatMessage): Promise<void> {
  const { redPacketId } = rpContent(m)
  if (!redPacketId) {
    ElMessage.warning('红包信息异常')
    return
  }
  const v = redPacket.view(redPacketId)
  if (v.expired || v.finished || v.grabbedByMe) {
    openRpDetail(redPacketId)
    return
  }
  if (redPacket.grabbing.has(redPacketId)) return

  const res = await redPacket.grab(redPacketId)
  if (res.ok) {
    ElMessage.success(`抢到 ¥${(res.amount / 100).toFixed(2)}`)
  } else {
    ElMessage.info(res.reason)
  }
  openRpDetail(redPacketId)
}

// 渲染到红包消息时按需拉取一次状态快照，保证重进会话/翻历史也能显示已领进度
watch(
  msgs,
  (list) => {
    list.forEach((m) => {
      if (m.msgType === MsgType.RedPacket && m.status === 1) {
        void redPacket.ensureView(rpContent(m).redPacketId)
      }
    })
  },
  { immediate: true, deep: false },
)

// ---------- 时间分割 ----------

function msgTime(m: ChatMessage): number {
  return new Date(m.createdAt.replace(' ', 'T')).getTime()
}

/** 与上一条间隔超过 5 分钟时插入时间分割线 */
function showTimeDivider(index: number): boolean {
  if (index === 0) return true
  const prev = msgs.value[index - 1]
  const cur = msgs.value[index]
  return msgTime(cur) - msgTime(prev) > 5 * 60 * 1000
}

function fmtDividerTime(m: ChatMessage): string {
  const d = new Date(msgTime(m))
  const today = new Date()
  const sameDay = d.toDateString() === today.toDateString()
  const hhmm = `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
  if (sameDay) return hhmm
  return `${d.getMonth() + 1}月${d.getDate()}日 ${hhmm}`
}

function onRecall(m: ChatMessage): void {
  if (!m.msgId) return
  void chat.recallMessage(chat.activeConvId, m.msgId).catch((e) => {
    ElMessage.warning(e instanceof Error ? e.message : '撤回失败')
  })
}

function isMine(m: ChatMessage): boolean {
  return m.senderId === auth.user?.id
}

function canRecall(m: ChatMessage): boolean {
  if (!isMine(m) || m.status !== 1 || m.sendState !== 'sent') return false
  return now.value - msgTime(m) < RECALL_WINDOW_MS
}

/** 撤回提示文案：自己撤回 vs 对方撤回 */
function recallTip(m: ChatMessage): string {
  return isMine(m) ? '你撤回了一条消息' : `${displayName(m.senderId) || '对方'}撤回了一条消息`
}
</script>

<template>
  <div class="chat-panel">
    <header class="chat-header">
      <span class="title">{{ chat.activeConv?.name }}</span>
      <div class="header-actions">
        <el-icon v-if="isGroup" class="header-btn" title="群聊信息" @click="openGroupDrawer">
          <More />
        </el-icon>
        <el-icon class="header-btn" title="关闭会话" @click="chat.closeActive()"><Close /></el-icon>
      </div>
    </header>

    <div
      ref="listRef"
      class="msg-list"
      :class="{ 'drag-over': dragOver }"
      @scroll="onScroll"
      @dragover.prevent="dragOver = true"
      @dragleave.prevent="dragOver = false"
      @drop.prevent="onDrop"
    >
      <div v-if="loadingOlder" class="loading">加载中...</div>
      <div v-else-if="noMoreHistory && msgs.length > 0" class="loading">没有更多消息了</div>
      <template v-for="(m, i) in msgs" :key="m.msgId || m.reqId">
        <div v-if="showTimeDivider(i)" class="time-divider">{{ fmtDividerTime(m) }}</div>
        <div v-if="m.status === 0" class="recall-tip">{{ recallTip(m) }}</div>
        <!-- 系统消息：居中展示 -->
        <div v-else-if="isSystem(m)" class="system-tip">{{ m.content }}</div>
        <div v-else class="msg-row" :class="{ mine: isMine(m) }">
          <el-avatar
            :size="36"
            :src="avatarOf(m.senderId)"
            class="msg-avatar"
            @click="openProfile(m.senderId)"
          >
            {{ nameCharOf(m.senderId) }}
          </el-avatar>
          <div class="bubble-wrap">
            <!-- 群聊显示发送者昵称 -->
            <div v-if="isGroup && !isMine(m)" class="sender-name">
              {{ displayName(m.senderId) }}
            </div>
            <!-- 图片消息 -->
            <div
              v-if="m.msgType === MsgType.Image"
              class="bubble bubble-img"
              :class="{ sending: m.sendState === 'sending' }"
            >
              <el-image
                :src="imageUrl(m)"
                :preview-src-list="[imageUrl(m)]"
                :preview-teleported="true"
                fit="cover"
                class="chat-image"
              >
                <template #error>
                  <div class="img-error">图片加载失败</div>
                </template>
              </el-image>
            </div>
            <!-- 文件消息 -->
            <div
              v-else-if="m.msgType === MsgType.File"
              class="bubble bubble-file"
              :class="{ sending: m.sendState === 'sending' }"
              @click="downloadFile(m)"
            >
              <div class="file-icon">{{ fileIconText(fileMeta(m)) }}</div>
              <div class="file-info">
                <div class="file-name">{{ fileMeta(m).name }}</div>
                <div class="file-size">{{ fmtSize(fileMeta(m).size) }}</div>
              </div>
              <el-icon class="file-download"><Download /></el-icon>
            </div>
            <!-- 表情消息 -->
            <div
              v-else-if="m.msgType === MsgType.Emoji"
              class="bubble bubble-emoji"
              :class="{ sending: m.sendState === 'sending' }"
            >
              {{ m.content }}
            </div>
            <!-- 红包消息 -->
            <div
              v-else-if="m.msgType === MsgType.RedPacket"
              class="bubble bubble-rp"
              :class="{ sending: m.sendState === 'sending', dimmed: rpDimmed(m) }"
              @click="onClickRedPacket(m)"
            >
              <div class="rp-icon">
                <el-icon v-if="redPacket.grabbing.has(rpContent(m).redPacketId)" class="is-loading">
                  <Loading />
                </el-icon>
                <span v-else>🧧</span>
              </div>
              <div class="rp-body">
                <div class="rp-blessing">{{ rpContent(m).blessing }}</div>
                <div class="rp-sub">{{ rpSubText(m) }}</div>
              </div>
              <div class="rp-tail">红包</div>
            </div>
            <!-- 文本消息 -->
            <div v-else class="bubble" :class="{ sending: m.sendState === 'sending' }">
              {{ m.content }}
            </div>
            <div class="meta">
              <el-icon v-if="m.sendState === 'sending'" class="is-loading"><Loading /></el-icon>
              <el-tooltip v-else-if="m.sendState === 'failed'" content="发送失败，点击重发">
                <span class="failed" @click="chat.resend(chat.activeConvId, m.reqId!)">!</span>
              </el-tooltip>
              <span
                v-else-if="isMine(m) && m.msgId === lastMyMsg?.msgId && readHint"
                class="read-hint"
                >{{ readHint }}</span
              >
              <span v-if="canRecall(m)" class="recall" @click="onRecall(m)">撤回</span>
            </div>
          </div>
        </div>
      </template>
      <div v-if="dragOver" class="drop-hint">松开鼠标发送文件</div>
    </div>

    <footer class="input-area">
      <div v-if="peerBlocked" class="blocked-tip">对方不是你的好友，无法发送消息</div>
      <template v-else>
        <div v-if="uploading" class="upload-progress">
          <span class="upload-label">{{ uploadLabel }}</span>
          <el-progress :percentage="uploadPercent" :stroke-width="4" class="upload-bar" />
        </div>
        <div class="toolbar">
          <el-popover :visible="emojiVisible" placement="top-start" :width="300" trigger="manual">
            <template #reference>
              <span class="tool-btn" title="表情" @click="emojiVisible = !emojiVisible">😊</span>
            </template>
            <div class="emoji-grid">
              <span
                v-for="emoji in EMOJI_LIST"
                :key="emoji"
                class="emoji-item"
                @click="onPickEmoji(emoji)"
                >{{ emoji }}</span
              >
            </div>
          </el-popover>
          <el-icon
            class="tool-btn"
            :title="`发送图片（≤${MAX_IMAGE_MB}MB）`"
            :class="{ disabled: uploading }"
            @click="triggerImageUpload"
          >
            <Picture />
          </el-icon>
          <el-icon
            class="tool-btn"
            :title="`发送文件（≤${MAX_FILE_MB}MB）`"
            :class="{ disabled: uploading }"
            @click="triggerFileUpload"
          >
            <Folder />
          </el-icon>
          <input
            ref="imageInput"
            type="file"
            accept="image/*"
            style="display: none"
            @change="onImageChange"
          />
          <input ref="fileInput" type="file" style="display: none" @change="onFileChange" />
          <span class="tool-btn rp-tool" title="发红包" @click="openSendRp">🧧</span>
        </div>
        <el-input
          v-model="input"
          type="textarea"
          :rows="3"
          resize="none"
          placeholder="输入消息，Enter 发送，Shift+Enter 换行；支持拖拽或粘贴发送图片/文件"
          @paste="onPaste"
          @keydown.enter.exact.prevent="send"
        />
        <div class="actions">
          <el-button type="primary" :disabled="!input.trim()" @click="send">发送</el-button>
        </div>
      </template>
    </footer>

    <UserProfileDialog v-model="profileVisible" :user="profileUser" :loading="profileLoading" />

    <GroupInfoDrawer v-if="isGroup" v-model="groupDrawerVisible" :group-id="groupId" />

    <SendRedPacketDialog
      v-model="sendRpVisible"
      :conversation-id="chat.activeConvId"
      :member-count="groupMemberCount"
      @sent="onRpSent"
    />

    <RedPacketDetailDialog
      v-model="rpDetailVisible"
      :red-packet-id="rpDetailId"
      :name-map="groupMemberMap"
    />
  </div>
</template>

<style scoped>
.chat-panel {
  display: flex;
  flex-direction: column;
  height: 100%;
}
.chat-header {
  height: 52px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 16px;
  border-bottom: 1px solid #ebeef5;
  flex-shrink: 0;
}
.title {
  font-size: 15px;
  font-weight: 600;
}
.header-actions {
  display: flex;
  align-items: center;
  gap: 12px;
}
.header-btn {
  cursor: pointer;
  color: #909399;
  font-size: 18px;
}
.header-btn:hover {
  color: #409eff;
}
.msg-list {
  flex: 1;
  overflow-y: auto;
  padding: 16px;
  background: #f5f7fa;
  position: relative;
}
.msg-list.drag-over {
  background: #eef5ff;
  outline: 2px dashed #409eff;
  outline-offset: -6px;
}
.drop-hint {
  position: sticky;
  bottom: 8px;
  text-align: center;
  font-size: 13px;
  color: #409eff;
  pointer-events: none;
}
.loading {
  text-align: center;
  font-size: 12px;
  color: #909399;
  padding: 4px 0;
}
.time-divider {
  text-align: center;
  font-size: 12px;
  color: #b4b8bf;
  margin: 12px 0 8px;
}
.recall-tip {
  text-align: center;
  font-size: 12px;
  color: #c0c4cc;
  margin: 8px 0;
}
.system-tip {
  text-align: center;
  font-size: 12px;
  color: #a0a4ab;
  background: #ebeef2;
  border-radius: 4px;
  padding: 3px 10px;
  margin: 10px auto;
  width: fit-content;
  max-width: 80%;
}
.sender-name {
  font-size: 12px;
  color: #909399;
  margin-bottom: 2px;
  padding-left: 2px;
}
.msg-row {
  display: flex;
  gap: 8px;
  margin-bottom: 12px;
}
.msg-row.mine {
  flex-direction: row-reverse;
}
.msg-avatar {
  cursor: pointer;
  flex-shrink: 0;
}
.bubble-wrap {
  max-width: 60%;
  display: flex;
  flex-direction: column;
}
.msg-row.mine .bubble-wrap {
  align-items: flex-end;
}
.bubble {
  padding: 10px 14px;
  border-radius: 8px;
  background: #fff;
  font-size: 14px;
  line-height: 1.5;
  word-break: break-word;
  white-space: pre-wrap;
}
.msg-row.mine .bubble {
  background: #95ec69;
}
.bubble-img {
  padding: 4px;
  background: #fff;
}
.msg-row.mine .bubble-img {
  background: #95ec69;
}
.chat-image {
  max-width: 200px;
  max-height: 200px;
  border-radius: 4px;
  display: block;
  cursor: zoom-in;
}
.img-error {
  width: 120px;
  height: 80px;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 12px;
  color: #909399;
  background: #f0f2f5;
  border-radius: 4px;
}
.bubble-file {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 220px;
  cursor: pointer;
  padding: 10px 12px;
}
.bubble-file:hover {
  filter: brightness(0.97);
}
.file-icon {
  width: 38px;
  height: 38px;
  flex-shrink: 0;
  border-radius: 4px;
  background: #409eff;
  color: #fff;
  font-size: 11px;
  font-weight: 600;
  display: flex;
  align-items: center;
  justify-content: center;
}
.file-info {
  flex: 1;
  min-width: 0;
}
.file-name {
  font-size: 13px;
  color: #303133;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.file-size {
  font-size: 11px;
  color: #909399;
  margin-top: 2px;
}
.file-download {
  color: #909399;
  flex-shrink: 0;
}
.bubble-emoji {
  font-size: 32px;
  background: transparent;
  padding: 4px 6px;
}
.msg-row.mine .bubble-emoji {
  background: transparent;
}
.bubble-rp {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 210px;
  padding: 0;
  cursor: pointer;
  overflow: hidden;
  background: #f5a623;
  color: #fff;
}
.msg-row.mine .bubble-rp {
  background: #f5a623;
}
.bubble-rp:hover {
  filter: brightness(1.04);
}
.bubble-rp.dimmed {
  background: #e5c39a;
}
.rp-icon {
  width: 42px;
  height: 42px;
  margin: 10px 0 10px 12px;
  flex-shrink: 0;
  border-radius: 6px;
  background: rgba(255, 255, 255, 0.22);
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 22px;
}
.rp-body {
  flex: 1;
  min-width: 0;
  padding: 10px 0;
}
.rp-blessing {
  font-size: 14px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.rp-sub {
  font-size: 11px;
  opacity: 0.85;
  margin-top: 3px;
}
.rp-tail {
  align-self: stretch;
  display: flex;
  align-items: center;
  padding: 0 10px;
  font-size: 11px;
  background: rgba(0, 0, 0, 0.08);
  flex-shrink: 0;
}
.rp-tool {
  font-size: 18px;
}
.bubble.sending {
  opacity: 0.6;
}
.meta {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 4px;
  font-size: 12px;
  color: #c0c4cc;
  height: 16px;
}
.failed {
  color: #f56c6c;
  font-weight: bold;
  cursor: pointer;
  border: 1px solid #f56c6c;
  border-radius: 50%;
  width: 16px;
  height: 16px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}
.read-hint {
  color: #909399;
}
.recall {
  cursor: pointer;
  color: #909399;
}
.recall:hover {
  color: #409eff;
}
.input-area {
  border-top: 1px solid #ebeef5;
  padding: 8px 16px 12px;
  flex-shrink: 0;
}
.blocked-tip {
  padding: 18px 0;
  text-align: center;
  font-size: 13px;
  color: #909399;
  background: #f5f7fa;
  border-radius: 6px;
}
.upload-progress {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 6px 2px 0;
}
.upload-label {
  font-size: 12px;
  color: #606266;
  max-width: 220px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  flex-shrink: 0;
}
.upload-bar {
  flex: 1;
}
.toolbar {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 4px 2px 8px;
}
.tool-btn {
  cursor: pointer;
  font-size: 20px;
  color: #606266;
  display: inline-flex;
  align-items: center;
}
.tool-btn:hover {
  color: #409eff;
}
.tool-btn.disabled {
  opacity: 0.5;
  pointer-events: none;
}
.emoji-grid {
  display: grid;
  grid-template-columns: repeat(8, 1fr);
  gap: 4px;
  max-height: 200px;
  overflow-y: auto;
}
.emoji-item {
  cursor: pointer;
  font-size: 22px;
  text-align: center;
  padding: 2px;
  border-radius: 4px;
}
.emoji-item:hover {
  background: #f0f2f5;
}
.actions {
  display: flex;
  justify-content: flex-end;
  margin-top: 8px;
}
</style>

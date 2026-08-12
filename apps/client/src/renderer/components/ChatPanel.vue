<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Loading } from '@element-plus/icons-vue'
import { useAuthStore } from '../store/auth'
import { useChatStore, type ChatMessage } from '../store/chat'

const auth = useAuthStore()
const chat = useChatStore()

const input = ref('')
const listRef = ref<HTMLElement>()
const loadingOlder = ref(false)

const msgs = computed<ChatMessage[]>(() => chat.convMessages(chat.activeConvId))
const peerRead = computed(() => chat.peerReadSeq.get(chat.activeConvId) ?? 0)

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
    await nextTick()
    scrollToBottom()
  },
)

function scrollToBottom(): void {
  if (listRef.value) {
    listRef.value.scrollTop = listRef.value.scrollHeight
  }
}

async function onScroll(): Promise<void> {
  const el = listRef.value
  if (!el || el.scrollTop > 40 || loadingOlder.value) return
  loadingOlder.value = true
  const prevHeight = el.scrollHeight
  try {
    await chat.loadOlder(chat.activeConvId)
    await nextTick()
    el.scrollTop = el.scrollHeight - prevHeight // 保持视口位置
  } finally {
    loadingOlder.value = false
  }
}

function send(): void {
  const text = input.value.trim()
  if (!text || !chat.activeConvId) return
  chat.sendText(chat.activeConvId, text)
  input.value = ''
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
  return Date.now() - new Date(m.createdAt.replace(' ', 'T')).getTime() < 2 * 60 * 1000
}
</script>

<template>
  <div class="chat-panel">
    <header class="chat-header">
      <span class="title">{{ chat.activeConv?.name }}</span>
    </header>

    <div ref="listRef" class="msg-list" @scroll="onScroll">
      <div v-if="loadingOlder" class="loading">加载中...</div>
      <template v-for="m in msgs" :key="m.msgId || m.reqId">
        <div v-if="m.status === 0" class="recall-tip">一条消息被撤回</div>
        <div v-else class="msg-row" :class="{ mine: isMine(m) }">
          <div class="bubble-wrap">
            <div class="bubble" :class="{ sending: m.sendState === 'sending' }">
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
    </div>

    <footer class="input-area">
      <el-input
        v-model="input"
        type="textarea"
        :rows="3"
        resize="none"
        placeholder="输入消息，Enter 发送，Shift+Enter 换行"
        @keydown.enter.exact.prevent="send"
      />
      <div class="actions">
        <el-button type="primary" :disabled="!input.trim()" @click="send">发送</el-button>
      </div>
    </footer>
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
  padding: 0 16px;
  border-bottom: 1px solid #ebeef5;
}
.title {
  font-size: 15px;
  font-weight: 600;
}
.msg-list {
  flex: 1;
  overflow-y: auto;
  padding: 16px;
  background: #f5f7fa;
}
.loading {
  text-align: center;
  font-size: 12px;
  color: #909399;
  padding: 4px 0;
}
.recall-tip {
  text-align: center;
  font-size: 12px;
  color: #c0c4cc;
  margin: 8px 0;
}
.msg-row {
  display: flex;
  margin-bottom: 12px;
}
.msg-row.mine {
  justify-content: flex-end;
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
  padding: 12px 16px;
}
.actions {
  display: flex;
  justify-content: flex-end;
  margin-top: 8px;
}
</style>

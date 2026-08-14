<script setup lang="ts">
import { ref } from 'vue'
import { ElMessage, ElMessageBox, type DropdownInstance } from 'element-plus'
import type { ConversationItem } from '@miniwechat/shared'
import { useChatStore } from '../store/chat'

const chat = useChatStore()

// ---------- 右键菜单：删除会话记录 ----------
const ctxMenuRef = ref<DropdownInstance>()
const ctxPosition = ref({ top: 0, left: 0, bottom: 0, right: 0 } as DOMRect)
const ctxTriggerRef = ref({ getBoundingClientRect: () => ctxPosition.value })
const ctxConv = ref<ConversationItem | null>(null)

function onConvContextMenu(e: MouseEvent, conv: ConversationItem): void {
  ctxConv.value = conv
  ctxPosition.value = DOMRect.fromRect({ x: e.clientX, y: e.clientY, width: 0, height: 0 })
  ctxMenuRef.value?.handleOpen()
}

async function onDeleteConversation(): Promise<void> {
  const conv = ctxConv.value
  if (!conv) return
  try {
    await ElMessageBox.confirm('删除后，该会话的聊天记录将被清空（不影响对方）。', '删除会话记录', {
      confirmButtonText: '删除',
      cancelButtonText: '取消',
      type: 'warning',
      confirmButtonClass: 'el-button--danger',
    })
  } catch {
    return // 取消
  }
  try {
    await chat.removeConversation(conv.id)
    ElMessage.success('已删除会话记录')
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '删除失败')
  }
}

function fmtTime(t: string | null): string {
  if (!t) return ''
  const d = new Date(t.replace(' ', 'T'))
  const now = new Date()
  const sameDay = d.toDateString() === now.toDateString()
  return sameDay ? d.toTimeString().slice(0, 5) : `${d.getMonth() + 1}/${d.getDate()}`
}

function previewText(content: string): string {
  if (!content) return '暂无消息'
  // 服务端已按 msgType 生成 [图片]/[文件]/[红包]/[系统通知]，此处兜底处理 JSON 内容
  if (content.startsWith('{')) {
    try {
      const meta = JSON.parse(content) as { url?: string; name?: string; redPacketId?: number }
      if (meta.redPacketId) return '[红包]'
      if (meta.name) return `[文件] ${meta.name}`
      if (meta.url) return '[图片]'
    } catch {
      return content
    }
  }
  return content
}
</script>

<template>
  <div class="conv-panel">
    <div
      v-for="conv in chat.conversations"
      :key="conv.id"
      class="conv-item"
      :class="{ active: conv.id === chat.activeConvId }"
      @click="chat.setActive(conv.id)"
      @contextmenu.prevent="onConvContextMenu($event, conv)"
    >
      <el-badge :value="conv.unread" :hidden="!conv.unread" :max="99">
        <el-avatar :size="40" :src="conv.avatar || undefined" shape="square">
          {{ conv.name.charAt(0) }}
        </el-avatar>
      </el-badge>
      <div class="info">
        <div class="row">
          <span class="name">{{ conv.name }}</span>
          <span class="time">{{ fmtTime(conv.lastMsgAt) }}</span>
        </div>
        <div class="preview">{{ previewText(conv.lastMsgContent) }}</div>
      </div>
    </div>
    <el-empty v-if="chat.conversations.length === 0" description="暂无会话" :image-size="80" />
    <el-dropdown
      ref="ctxMenuRef"
      trigger="contextmenu"
      virtual-triggering
      :virtual-ref="ctxTriggerRef"
      placement="bottom-start"
    >
      <template #dropdown>
        <el-dropdown-menu>
          <el-dropdown-item class="danger-item" @click="onDeleteConversation">
            删除会话记录
          </el-dropdown-item>
        </el-dropdown-menu>
      </template>
    </el-dropdown>
  </div>
</template>

<style scoped>
.conv-item {
  display: flex;
  gap: 10px;
  padding: 12px;
  cursor: pointer;
  border-bottom: 1px solid #f5f7fa;
}
.conv-item:hover,
.conv-item.active {
  background: #f5f7fa;
}
.info {
  flex: 1;
  min-width: 0;
}
.row {
  display: flex;
  justify-content: space-between;
  align-items: center;
}
.name {
  font-size: 14px;
  color: #303133;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.time {
  font-size: 12px;
  color: #c0c4cc;
  flex-shrink: 0;
}
.preview {
  font-size: 12px;
  color: #909399;
  margin-top: 4px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.danger-item {
  color: #f56c6c;
}
.danger-item:hover {
  color: #f56c6c;
  background: #fef0f0;
}
</style>

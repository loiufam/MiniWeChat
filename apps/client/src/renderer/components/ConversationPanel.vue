<script setup lang="ts">
import { useChatStore } from '../store/chat'

const chat = useChatStore()

function fmtTime(t: string | null): string {
  if (!t) return ''
  const d = new Date(t.replace(' ', 'T'))
  const now = new Date()
  const sameDay = d.toDateString() === now.toDateString()
  return sameDay ? d.toTimeString().slice(0, 5) : `${d.getMonth() + 1}/${d.getDate()}`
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
        <div class="preview">{{ conv.lastMsgContent || '暂无消息' }}</div>
      </div>
    </div>
    <el-empty v-if="chat.conversations.length === 0" description="暂无会话" :image-size="80" />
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
</style>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useGroupStore } from '../store/group'
import { useChatStore } from '../store/chat'
import CreateGroupDialog from './CreateGroupDialog.vue'

const group = useGroupStore()
const chat = useChatStore()

const createVisible = ref(false)

onMounted(() => {
  void group.loadGroups()
})

async function openGroup(conversationId: number): Promise<void> {
  if (conversationId) {
    await chat.openGroupConversation(conversationId)
  }
}
</script>

<template>
  <div class="group-panel">
    <div class="toolbar">
      <el-button type="primary" size="small" style="width: 100%" @click="createVisible = true">
        + 发起群聊
      </el-button>
    </div>

    <div
      v-for="g in group.groups"
      :key="g.id"
      class="group-item"
      @click="openGroup(g.conversationId)"
    >
      <el-avatar :size="40" :src="g.avatar || undefined" shape="square">
        {{ g.name.charAt(0) }}
      </el-avatar>
      <div class="info">
        <div class="name">{{ g.name }}</div>
        <div class="count">{{ g.memberCount }} 人</div>
      </div>
    </div>

    <el-empty
      v-if="group.groups.length === 0"
      description="还没有群聊，点上方按钮发起"
      :image-size="80"
    />

    <CreateGroupDialog v-model="createVisible" />
  </div>
</template>

<style scoped>
.toolbar {
  padding: 12px;
  border-bottom: 1px solid #f5f7fa;
}
.group-item {
  display: flex;
  gap: 10px;
  padding: 12px;
  cursor: pointer;
  border-bottom: 1px solid #f5f7fa;
  align-items: center;
}
.group-item:hover {
  background: #f5f7fa;
}
.info {
  flex: 1;
  min-width: 0;
}
.name {
  font-size: 14px;
  color: #303133;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.count {
  font-size: 12px;
  color: #909399;
  margin-top: 4px;
}
</style>

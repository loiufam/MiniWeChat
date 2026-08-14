<script setup lang="ts">
import { ref } from 'vue'
import { ElMessage } from 'element-plus'
import { friendApi, userApi } from '../api/http'
import { useChatStore } from '../store/chat'
import { useContactStore } from '../store/contact'
import type { UserInfo, FriendInfo } from '@miniwechat/shared'
import UserProfileDialog from './UserProfileDialog.vue'

const chat = useChatStore()
const contact = useContactStore()

const keyword = ref('')
const searchResults = ref<UserInfo[]>([])
const searching = ref(false)

const profileVisible = ref(false)
const profileUser = ref<UserInfo | null>(null)

async function onSearch(): Promise<void> {
  const kw = keyword.value.trim()
  if (!kw) return
  searching.value = true
  try {
    searchResults.value = await userApi.search(kw)
    if (searchResults.value.length === 0) {
      ElMessage.info('未找到匹配的用户')
    }
  } finally {
    searching.value = false
  }
}

async function addFriend(target: UserInfo): Promise<void> {
  try {
    await friendApi.sendRequest({ toUserId: target.id, message: '' })
    ElMessage.success('好友申请已发送')
    await contact.loadSentRequests()
  } catch (e) {
    ElMessage.warning(e instanceof Error ? e.message : '发送失败')
  }
}

async function openChat(friendUserId: number): Promise<void> {
  await chat.openConversationWith(friendUserId)
}

function previewUser(u: UserInfo): void {
  profileUser.value = u
  profileVisible.value = true
}

function previewFriend(f: FriendInfo): void {
  profileUser.value = {
    id: f.userId,
    username: f.username,
    phone: f.phone,
    nickname: f.nickname,
    avatar: f.avatar,
    gender: 0,
    signature: f.signature,
  }
  profileVisible.value = true
}
</script>

<template>
  <div class="contact-panel">
    <div class="search">
      <el-input
        v-model="keyword"
        placeholder="搜索手机号 / 账号 / 昵称"
        clearable
        @keyup.enter="onSearch"
      >
        <template #append>
          <el-button :loading="searching" @click="onSearch">搜索</el-button>
        </template>
      </el-input>
      <div v-if="searchResults.length" class="search-results">
        <div v-for="u in searchResults" :key="u.id" class="search-item">
          <el-avatar :size="32" :src="u.avatar || undefined" @click="previewUser(u)">
            {{ u.nickname.charAt(0) }}
          </el-avatar>
          <div class="meta" @click="previewUser(u)">
            <div class="nick">{{ u.nickname }}</div>
            <div class="uname">{{ u.phone ? `📱 ${u.phone}` : `@${u.username}` }}</div>
          </div>
          <el-button size="small" type="primary" plain @click="addFriend(u)">加好友</el-button>
        </div>
      </div>
    </div>

    <div v-if="contact.requests.length" class="section">
      <div class="section-title">新的朋友</div>
      <div v-for="r in contact.requests" :key="r.id" class="req-item">
        <el-avatar :size="36" :src="r.fromUser.avatar || undefined">
          {{ r.fromUser.nickname.charAt(0) }}
        </el-avatar>
        <div class="meta">
          <div class="nick">{{ r.fromUser.nickname }}</div>
          <div class="msg">{{ r.message || '请求添加你为好友' }}</div>
        </div>
        <div v-if="r.status === 0" class="ops">
          <el-button size="small" type="primary" @click="contact.accept(r.id)">同意</el-button>
          <el-button size="small" @click="contact.reject(r.id)">拒绝</el-button>
        </div>
        <el-tag v-else size="small" :type="r.status === 1 ? 'success' : 'info'">
          {{ r.status === 1 ? '已同意' : '已拒绝' }}
        </el-tag>
      </div>
    </div>

    <div v-if="contact.sentRequests.length" class="section">
      <div class="section-title">我发出的</div>
      <div v-for="r in contact.sentRequests" :key="r.id" class="req-item">
        <el-avatar :size="36" :src="r.toUser?.avatar || undefined">
          {{ (r.toUser?.nickname ?? '?').charAt(0) }}
        </el-avatar>
        <div class="meta">
          <div class="nick">{{ r.toUser?.nickname ?? `用户${r.toUserId}` }}</div>
          <div class="msg">{{ r.message || '请求添加对方为好友' }}</div>
        </div>
        <el-tag
          size="small"
          :type="r.status === 1 ? 'success' : r.status === 0 ? 'warning' : 'info'"
        >
          {{ r.status === 1 ? '已同意' : r.status === 0 ? '待处理' : '已拒绝' }}
        </el-tag>
      </div>
    </div>

    <div class="section">
      <div class="section-title">我的好友（{{ contact.friends.length }}）</div>
      <div
        v-for="f in contact.friends"
        :key="f.userId"
        class="friend-item"
        @dblclick="openChat(f.userId)"
      >
        <el-badge is-dot :type="f.online ? 'success' : 'info'" class="online-dot">
          <el-avatar :size="36" :src="f.avatar || undefined" @click="previewFriend(f)">
            {{ (f.remark || f.nickname).charAt(0) }}
          </el-avatar>
        </el-badge>
        <div class="meta">
          <div class="nick">{{ f.remark || f.nickname }}</div>
          <div class="msg">{{ f.online ? '在线' : '离线' }}</div>
        </div>
        <el-button size="small" text type="primary" @click="openChat(f.userId)">发消息</el-button>
      </div>
      <el-empty
        v-if="contact.friends.length === 0"
        description="暂无好友，去搜索添加吧"
        :image-size="80"
      />
    </div>

    <UserProfileDialog v-model="profileVisible" :user="profileUser" />
  </div>
</template>

<style scoped>
.contact-panel {
  padding: 12px;
}
.search-results {
  margin-top: 8px;
  border: 1px solid #ebeef5;
  border-radius: 6px;
}
.search-item,
.req-item,
.friend-item {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 8px;
  border-bottom: 1px solid #f5f7fa;
}
.friend-item {
  cursor: default;
}
.search-item .el-avatar,
.friend-item .el-avatar {
  cursor: pointer;
}
.meta {
  flex: 1;
  min-width: 0;
}
.search-item .meta {
  cursor: pointer;
}
.nick {
  font-size: 14px;
  color: #303133;
}
.uname,
.msg {
  font-size: 12px;
  color: #909399;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.section {
  margin-top: 16px;
}
.section-title {
  font-size: 12px;
  color: #909399;
  padding: 4px 8px;
}
.ops {
  display: flex;
  gap: 4px;
}
</style>

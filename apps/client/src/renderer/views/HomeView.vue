<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { userApi, uploadApi } from '../api/http'
import { useAuthStore } from '../store/auth'
import { useChatStore } from '../store/chat'
import { useContactStore } from '../store/contact'
import { useGroupStore } from '../store/group'
import ConversationPanel from '../components/ConversationPanel.vue'
import ChatPanel from '../components/ChatPanel.vue'
import ContactPanel from '../components/ContactPanel.vue'
import GroupPanel from '../components/GroupPanel.vue'

const router = useRouter()
const auth = useAuthStore()
const chat = useChatStore()
const contact = useContactStore()
const group = useGroupStore()

const activeTab = ref<'chat' | 'contact' | 'group'>('chat')

onMounted(async () => {
  chat.connectWs()
  chat.bindContactEvents()
  await Promise.all([
    chat.loadConversations(),
    contact.loadFriends(),
    contact.loadRequests(),
    contact.loadSentRequests(),
    group.loadGroups(),
  ])
  await chat.syncAll()
})

onBeforeUnmount(() => chat.disconnectWs())

// ---------- 资料编辑 ----------

const profileVisible = ref(false)
const profilePopoverRef = ref<{ hide: () => void }>()
const profileFormRef = ref<FormInstance>()
const avatarUploading = ref(false)
const avatarInput = ref<HTMLInputElement>()
const profileForm = reactive({
  nickname: '',
  signature: '',
  gender: 0 as 0 | 1 | 2,
  phone: '',
  avatar: '',
})
const profileRules: FormRules = {
  nickname: [{ required: true, min: 1, max: 32, message: '长度 1-32 个字符', trigger: 'blur' }],
  phone: [
    {
      validator: (_r, v: string, cb) =>
        !v || /^1[3-9]\d{9}$/.test(v) ? cb() : cb(new Error('请输入正确的手机号')),
      trigger: 'blur',
    },
  ],
}

function openProfile(): void {
  profilePopoverRef.value?.hide()
  profileForm.nickname = auth.user?.nickname ?? ''
  profileForm.signature = auth.user?.signature ?? ''
  profileForm.gender = auth.user?.gender ?? 0
  profileForm.phone = auth.user?.phone ?? ''
  profileForm.avatar = auth.user?.avatar ?? ''
  profileVisible.value = true
}

function triggerAvatarUpload(): void {
  avatarInput.value?.click()
}

async function onAvatarChange(e: Event): Promise<void> {
  const target = e.target as HTMLInputElement
  const file = target.files?.[0]
  target.value = ''
  if (!file) return
  avatarUploading.value = true
  try {
    const url = await uploadApi.image(file, 'avatar')
    profileForm.avatar = url
    ElMessage.success('头像已上传，保存后生效')
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '头像上传失败')
  } finally {
    avatarUploading.value = false
  }
}

async function saveProfile(): Promise<void> {
  await profileFormRef.value?.validate()
  try {
    const updated = await userApi.updateMe({
      nickname: profileForm.nickname,
      signature: profileForm.signature,
      gender: profileForm.gender,
      phone: profileForm.phone,
      avatar: profileForm.avatar,
    })
    auth.setUser(updated)
    profileVisible.value = false
    ElMessage.success('资料已更新')
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '更新失败')
  }
}

// ---------- 修改密码 ----------

const pwdVisible = ref(false)
const pwdFormRef = ref<FormInstance>()
const pwdForm = reactive({ oldPassword: '', newPassword: '', confirm: '' })
const pwdRules: FormRules = {
  oldPassword: [{ required: true, message: '请输入原密码', trigger: 'blur' }],
  newPassword: [
    { required: true, message: '请输入新密码', trigger: 'blur' },
    { min: 6, max: 64, message: '长度至少 6 位', trigger: 'blur' },
  ],
  confirm: [
    { required: true, message: '请再次输入新密码', trigger: 'blur' },
    {
      validator: (_r, v: string, cb) =>
        v === pwdForm.newPassword ? cb() : cb(new Error('两次密码不一致')),
      trigger: 'blur',
    },
  ],
}

async function savePassword(): Promise<void> {
  await pwdFormRef.value?.validate()
  try {
    await userApi.changePassword({
      oldPassword: pwdForm.oldPassword,
      newPassword: pwdForm.newPassword,
    })
    pwdVisible.value = false
    ElMessage.success('密码已修改，请重新登录')
    chat.disconnectWs()
    auth.clear()
    void router.push('/login')
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '修改失败')
  }
}

// ---------- 个人信息预览 ----------

const genderText = computed(() => {
  const g = auth.user?.gender ?? 0
  return g === 1 ? '男' : g === 2 ? '女' : '保密'
})

// ---------- 列表栏拖动缩放 ----------

const LIST_MIN_WIDTH = 200
const LIST_MAX_WIDTH = 400
const listWidth = ref(260)

function startListResize(e: MouseEvent): void {
  e.preventDefault()
  const startX = e.clientX
  const startWidth = listWidth.value
  const onMove = (ev: MouseEvent): void => {
    const next = startWidth + ev.clientX - startX
    listWidth.value = Math.min(LIST_MAX_WIDTH, Math.max(LIST_MIN_WIDTH, next))
  }
  const onUp = (): void => {
    document.removeEventListener('mousemove', onMove)
    document.removeEventListener('mouseup', onUp)
    document.body.style.cursor = ''
    document.body.style.userSelect = ''
  }
  document.addEventListener('mousemove', onMove)
  document.addEventListener('mouseup', onUp)
  document.body.style.cursor = 'col-resize'
  document.body.style.userSelect = 'none'
}

// ---------- 退出 ----------

async function onLogout(): Promise<void> {
  chat.disconnectWs()
  await auth.logout()
  ElMessage.success('已退出登录')
  void router.push('/login')
}
</script>

<template>
  <div class="home">
    <aside class="sidebar">
      <div v-if="auth.user" class="me">
        <el-popover ref="profilePopoverRef" placement="right-start" :width="260" trigger="click">
          <template #reference>
            <el-avatar :size="40" :src="auth.user.avatar || undefined" class="me-avatar">
              {{ auth.user.nickname.charAt(0) }}
            </el-avatar>
          </template>
          <div class="profile-card">
            <div class="profile-card-header">
              <el-avatar :size="56" :src="auth.user.avatar || undefined" shape="square">
                {{ auth.user.nickname.charAt(0) }}
              </el-avatar>
              <div class="profile-card-title">
                <div class="profile-card-name">{{ auth.user.nickname }}</div>
                <div class="profile-card-account">账号：{{ auth.user.username }}</div>
              </div>
            </div>
            <div class="profile-card-row">
              <span class="profile-card-label">性别</span>
              <span>{{ genderText }}</span>
            </div>
            <div class="profile-card-row">
              <span class="profile-card-label">电话</span>
              <span>{{ auth.user.phone || '未填写' }}</span>
            </div>
            <div class="profile-card-row">
              <span class="profile-card-label">签名</span>
              <span>{{ auth.user.signature || '未填写' }}</span>
            </div>
            <el-button class="profile-card-btn" size="small" @click="openProfile">
              编辑资料
            </el-button>
          </div>
        </el-popover>
        <el-tag
          :type="
            chat.wsState === 'open'
              ? 'success'
              : chat.wsState === 'connecting'
                ? 'warning'
                : 'danger'
          "
          size="small"
          class="ws-dot"
        >
          {{ chat.wsState === 'open' ? '在线' : chat.wsState === 'connecting' ? '连接中' : '离线' }}
        </el-tag>
      </div>

      <div class="tabs">
        <div class="tab" :class="{ active: activeTab === 'chat' }" @click="activeTab = 'chat'">
          <el-badge
            :value="chat.conversations.reduce((s, c) => s + c.unread, 0)"
            :hidden="chat.conversations.every((c) => !c.unread)"
            :max="99"
          >
            <span>消息</span>
          </el-badge>
        </div>
        <div
          class="tab"
          :class="{ active: activeTab === 'contact' }"
          @click="activeTab = 'contact'"
        >
          <el-badge
            :value="contact.requests.filter((r) => r.status === 0).length"
            :hidden="contact.requests.every((r) => r.status !== 0)"
            :max="99"
          >
            <span>通讯录</span>
          </el-badge>
        </div>
        <div class="tab" :class="{ active: activeTab === 'group' }" @click="activeTab = 'group'">
          <span>群聊</span>
        </div>
      </div>

      <div class="menu">
        <el-dropdown trigger="click">
          <el-button text class="menu-btn">☰</el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item @click="openProfile">编辑资料</el-dropdown-item>
              <el-dropdown-item @click="pwdVisible = true">修改密码</el-dropdown-item>
              <el-dropdown-item divided @click="onLogout">退出登录</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </div>
    </aside>

    <section class="list" :style="{ width: `${listWidth}px` }">
      <div class="list-body">
        <ConversationPanel v-if="activeTab === 'chat'" />
        <ContactPanel v-else-if="activeTab === 'contact'" />
        <GroupPanel v-else />
      </div>
      <div class="list-resizer" @mousedown="startListResize" />
    </section>

    <section class="content">
      <ChatPanel v-if="chat.activeConvId" />
      <div v-else class="placeholder">
        <div class="wechat-logo">
          <svg viewBox="0 0 1024 1024" width="96" height="96">
            <path
              fill="#7ed321"
              d="M690.1 377.4c5.9 0 11.8.2 17.6.5-24.6-113.9-146.2-198.7-285-198.7C273.5 179.2 140 279.8 140 421.8c0 82 44.3 149.4 118.4 201.5l-29.6 88.9 103.5-51.9c37 7.3 66.7 14.9 103.6 14.9 9.3 0 18.5-.5 27.7-1.2-5.8-19.8-9.2-40.5-9.2-62 .1-129.1 110.9-234.5 262.2-234.5z"
            />
            <path
              fill="#7ed321"
              d="M894 671.2c0-119.4-119.4-216.7-253.4-216.7-141.9 0-253.5 97.4-253.5 216.7 0 119.5 111.6 216.6 253.5 216.6 29.7 0 59.6-7.4 89.4-14.9l81.7 44.6-22.4-74.2C853.5 795.9 894 738.9 894 671.2z"
            />
          </svg>
          <p class="placeholder-tip">选择一个会话开始聊天，或到通讯录添加好友</p>
        </div>
      </div>
    </section>

    <el-dialog v-model="profileVisible" title="编辑资料" width="400px">
      <el-form ref="profileFormRef" :model="profileForm" :rules="profileRules" label-width="70px">
        <el-form-item label="头像">
          <div class="avatar-edit">
            <el-avatar :size="64" :src="profileForm.avatar || undefined" shape="square">
              {{ profileForm.nickname.charAt(0) }}
            </el-avatar>
            <el-button size="small" :loading="avatarUploading" @click="triggerAvatarUpload">
              更换头像
            </el-button>
            <input
              ref="avatarInput"
              type="file"
              accept="image/*"
              style="display: none"
              @change="onAvatarChange"
            />
          </div>
        </el-form-item>
        <el-form-item label="昵称" prop="nickname">
          <el-input v-model="profileForm.nickname" />
        </el-form-item>
        <el-form-item label="电话" prop="phone">
          <el-input
            v-model="profileForm.phone"
            placeholder="11 位手机号，可用于登录"
            maxlength="11"
          />
        </el-form-item>
        <el-form-item label="签名">
          <el-input v-model="profileForm.signature" maxlength="128" />
        </el-form-item>
        <el-form-item label="性别">
          <el-radio-group v-model="profileForm.gender">
            <el-radio :value="0">保密</el-radio>
            <el-radio :value="1">男</el-radio>
            <el-radio :value="2">女</el-radio>
          </el-radio-group>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="profileVisible = false">取消</el-button>
        <el-button type="primary" @click="saveProfile">保存</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="pwdVisible" title="修改密码" width="400px">
      <el-form ref="pwdFormRef" :model="pwdForm" :rules="pwdRules" label-width="70px">
        <el-form-item label="原密码" prop="oldPassword">
          <el-input v-model="pwdForm.oldPassword" type="password" show-password />
        </el-form-item>
        <el-form-item label="新密码" prop="newPassword">
          <el-input v-model="pwdForm.newPassword" type="password" show-password />
        </el-form-item>
        <el-form-item label="确认" prop="confirm">
          <el-input v-model="pwdForm.confirm" type="password" show-password />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="pwdVisible = false">取消</el-button>
        <el-button type="primary" @click="savePassword">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.home {
  height: 100vh;
  display: flex;
  overflow: hidden;
}
.sidebar {
  width: 64px;
  background: #2e2e2e;
  display: flex;
  flex-direction: column;
  align-items: center;
  padding: 16px 0;
  gap: 24px;
  flex-shrink: 0;
}
.me {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
}
.tabs {
  display: flex;
  flex-direction: column;
  gap: 8px;
  flex: 1;
}
.tab {
  color: #909399;
  font-size: 13px;
  padding: 8px 4px;
  cursor: pointer;
  border-radius: 6px;
  text-align: center;
}
.tab.active,
.tab:hover {
  color: #fff;
  background: #3f3f3f;
}
.menu {
  margin-top: auto;
}
.menu-btn {
  font-size: 20px;
  color: #909399;
  padding: 4px 8px;
}
.menu-btn:hover {
  color: #fff;
}
.list {
  display: flex;
  border-right: 1px solid #ebeef5;
  flex-shrink: 0;
  height: 100vh;
}
.list-body {
  flex: 1;
  min-width: 0;
  overflow-y: auto;
  overflow-x: hidden;
}
.list-resizer {
  width: 4px;
  flex-shrink: 0;
  cursor: col-resize;
}
.list-resizer:hover {
  background: rgba(64, 158, 255, 0.3);
}
.me-avatar {
  cursor: pointer;
}
.profile-card {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.profile-card-header {
  display: flex;
  align-items: center;
  gap: 12px;
}
.profile-card-title {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}
.profile-card-name {
  font-size: 16px;
  font-weight: 600;
  color: #303133;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.profile-card-account {
  font-size: 12px;
  color: #909399;
}
.profile-card-row {
  display: flex;
  gap: 12px;
  font-size: 13px;
  color: #606266;
}
.profile-card-label {
  width: 32px;
  flex-shrink: 0;
  color: #909399;
}
.profile-card-btn {
  align-self: flex-end;
}
.content {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
  height: 100vh;
  overflow: hidden;
}
.placeholder {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  background: #f5f7fa;
}
.wechat-logo {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 16px;
}
.placeholder-tip {
  color: #909399;
  font-size: 14px;
  margin: 0;
}
.avatar-edit {
  display: flex;
  align-items: center;
  gap: 12px;
}
</style>

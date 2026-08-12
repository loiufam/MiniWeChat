<script setup lang="ts">
import { onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { userApi } from '../api/http'
import { useAuthStore } from '../store/auth'
import { useChatStore } from '../store/chat'
import { useContactStore } from '../store/contact'
import ConversationPanel from '../components/ConversationPanel.vue'
import ChatPanel from '../components/ChatPanel.vue'
import ContactPanel from '../components/ContactPanel.vue'

const router = useRouter()
const auth = useAuthStore()
const chat = useChatStore()
const contact = useContactStore()

const activeTab = ref<'chat' | 'contact'>('chat')

onMounted(async () => {
  chat.connectWs()
  chat.bindContactEvents()
  await Promise.all([chat.loadConversations(), contact.loadFriends(), contact.loadRequests()])
  await chat.syncAll()
})

onBeforeUnmount(() => chat.disconnectWs())

// ---------- 资料编辑 ----------

const profileVisible = ref(false)
const profileFormRef = ref<FormInstance>()
const profileForm = reactive({ nickname: '', signature: '', gender: 0 as 0 | 1 | 2 })
const profileRules: FormRules = {
  nickname: [{ required: true, min: 1, max: 32, message: '长度 1-32 个字符', trigger: 'blur' }],
}

function openProfile(): void {
  profileForm.nickname = auth.user?.nickname ?? ''
  profileForm.signature = auth.user?.signature ?? ''
  profileForm.gender = auth.user?.gender ?? 0
  profileVisible.value = true
}

async function saveProfile(): Promise<void> {
  await profileFormRef.value?.validate()
  try {
    const updated = await userApi.updateMe({ ...profileForm })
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
        <el-avatar :size="40" :src="auth.user.avatar || undefined">
          {{ auth.user.nickname.charAt(0) }}
        </el-avatar>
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
      </div>

      <div class="menu">
        <el-dropdown trigger="click">
          <el-button text size="large">☰</el-button>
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

    <section class="list">
      <ConversationPanel v-if="activeTab === 'chat'" />
      <ContactPanel v-else />
    </section>

    <section class="content">
      <ChatPanel v-if="chat.activeConvId" />
      <div v-else class="placeholder">
        <el-empty description="选择一个会话开始聊天，或到通讯录添加好友" />
      </div>
    </section>

    <el-dialog v-model="profileVisible" title="编辑资料" width="400px">
      <el-form ref="profileFormRef" :model="profileForm" :rules="profileRules" label-width="70px">
        <el-form-item label="昵称" prop="nickname">
          <el-input v-model="profileForm.nickname" />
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
}
.sidebar {
  width: 64px;
  background: #2e2e2e;
  display: flex;
  flex-direction: column;
  align-items: center;
  padding: 16px 0;
  gap: 24px;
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
.list {
  width: 260px;
  border-right: 1px solid #ebeef5;
  overflow-y: auto;
}
.content {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.placeholder {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
}
</style>

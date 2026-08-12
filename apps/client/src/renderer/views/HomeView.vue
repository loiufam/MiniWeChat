<script setup lang="ts">
import { onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { ServerEvent, type ConnectedPayload, type Envelope } from '@miniwechat/shared'
import { userApi } from '../api/http'
import { useAuthStore } from '../store/auth'
import { resolveWsUrl, WsClient, type WsState } from '../ws/client'

const router = useRouter()
const auth = useAuthStore()

const wsState = ref<WsState>('closed')
const events = ref<string[]>([])
let client: WsClient | null = null

const stateText: Record<WsState, string> = {
  connecting: '连接中',
  open: '已连接',
  closed: '已断开',
  error: '连接异常',
}

function connectWs(): void {
  client?.close()
  client = new WsClient(resolveWsUrl(), auth.accessToken)
  client.connect(
    (env: Envelope) => {
      if (env.event === ServerEvent.Connected) {
        const payload = env.data as ConnectedPayload
        events.value.unshift(
          `[connected] connId=${payload.connId} user=${payload.userInfo.nickname}`,
        )
        return
      }
      if (env.event === ServerEvent.HeartbeatPong) {
        return // 心跳日志不刷屏
      }
      events.value.unshift(`[${env.event}] ${JSON.stringify(env.data ?? {})}`)
    },
    (state) => {
      wsState.value = state
    },
  )
}

onMounted(connectWs)
onBeforeUnmount(() => client?.close())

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
    client?.close()
    auth.clear()
    void router.push('/login')
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '修改失败')
  }
}

// ---------- 退出 ----------

async function onLogout(): Promise<void> {
  client?.close()
  await auth.logout()
  ElMessage.success('已退出登录')
  void router.push('/login')
}
</script>

<template>
  <div class="home">
    <header class="header">
      <h2>MiniWeChat</h2>
      <div v-if="auth.user" class="user">
        <el-avatar :size="36" :src="auth.user.avatar || undefined">
          {{ auth.user.nickname.charAt(0) }}
        </el-avatar>
        <div class="meta">
          <div class="nickname">{{ auth.user.nickname }}</div>
          <div class="signature">{{ auth.user.signature || '暂无签名' }}</div>
        </div>
        <el-tag :type="wsState === 'open' ? 'success' : 'danger'" size="small">
          {{ stateText[wsState] }}
        </el-tag>
        <el-dropdown trigger="click">
          <el-button text>···</el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item @click="openProfile">编辑资料</el-dropdown-item>
              <el-dropdown-item @click="pwdVisible = true">修改密码</el-dropdown-item>
              <el-dropdown-item divided @click="onLogout">退出登录</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </div>
    </header>

    <main class="main">
      <el-empty
        description="M1 用户模块已完成：注册 / 登录 / 资料 / 密码 / WS 鉴权在线，聊天功能 M2 见"
      >
        <div class="events">
          <div v-for="(e, i) in events" :key="i" class="event">{{ e }}</div>
        </div>
      </el-empty>
    </main>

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
  flex-direction: column;
}
.header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 20px;
  height: 64px;
  border-bottom: 1px solid #ebeef5;
}
.header h2 {
  margin: 0;
}
.user {
  display: flex;
  align-items: center;
  gap: 10px;
}
.meta .nickname {
  font-size: 14px;
  color: #303133;
}
.meta .signature {
  font-size: 12px;
  color: #909399;
  max-width: 200px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.main {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
}
.events {
  margin-top: 12px;
  font-size: 12px;
  color: #909399;
}
</style>

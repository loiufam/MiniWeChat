<script setup lang="ts">
import { computed } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { MoreFilled } from '@element-plus/icons-vue'
import type { UserInfo } from '@miniwechat/shared'
import { friendApi } from '../api/http'
import { useAuthStore } from '../store/auth'
import { useChatStore } from '../store/chat'
import { useContactStore } from '../store/contact'

const props = defineProps<{
  modelValue: boolean
  user: UserInfo | null
  loading?: boolean
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', v: boolean): void
}>()

const auth = useAuthStore()
const chat = useChatStore()
const contact = useContactStore()

const visible = computed({
  get: () => props.modelValue,
  set: (v) => emit('update:modelValue', v),
})

const genderText = computed(() => {
  switch (props.user?.gender) {
    case 1:
      return '男'
    case 2:
      return '女'
    default:
      return '保密'
  }
})

/** 仅好友（且非本人）展示右上角更多菜单 */
const showMore = computed(
  () => !!props.user && props.user.id !== auth.user?.id && contact.isFriend(props.user.id),
)

/** 当前备注（响应式：设置后立即生效），无备注为空串 */
const remark = computed(
  () => contact.friends.find((f) => f.userId === props.user?.id)?.remark ?? '',
)

async function onSetRemark(): Promise<void> {
  const u = props.user
  if (!u) return
  let value: string
  try {
    const res = await ElMessageBox.prompt('给好友设置备注名，留空则清除备注', '设置备注', {
      confirmButtonText: '保存',
      cancelButtonText: '取消',
      inputValue: remark.value,
      inputValidator: (v) => (v ?? '').trim().length <= 32 || '备注最长 32 个字符',
    })
    value = (res.value ?? '').trim()
  } catch {
    return // 取消
  }
  if (value === remark.value) return
  try {
    await friendApi.setRemark(u.id, value)
    await contact.loadFriends()
    // 会话列表名称按「备注优先」展示，需联动刷新
    await chat.loadConversations()
    ElMessage.success('备注已更新')
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '设置失败')
  }
}

async function onDeleteFriend(): Promise<void> {
  const u = props.user
  if (!u) return
  try {
    await ElMessageBox.confirm(`删除好友「${u.nickname}」后，你们将无法互发消息。`, '删除好友', {
      confirmButtonText: '删除',
      cancelButtonText: '取消',
      type: 'warning',
      confirmButtonClass: 'el-button--danger',
    })
  } catch {
    return // 取消
  }
  try {
    await contact.remove(u.id)
    ElMessage.success('已删除好友')
    visible.value = false
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '删除失败')
  }
}
</script>

<template>
  <el-dialog v-model="visible" width="340px" align-center>
    <template #header>
      <div class="dlg-header">
        <span class="dlg-title">用户信息</span>
        <el-dropdown v-if="showMore" trigger="click" placement="bottom-end">
          <el-icon class="more-btn" title="更多"><MoreFilled /></el-icon>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item @click="onSetRemark">设置备注</el-dropdown-item>
              <el-dropdown-item class="danger-item" @click="onDeleteFriend">
                删除好友
              </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </div>
    </template>
    <div v-loading="loading" class="profile-card">
      <template v-if="user">
        <el-avatar :size="72" :src="user.avatar || undefined" shape="square" class="avatar">
          {{ user.nickname.charAt(0) }}
        </el-avatar>
        <div class="nickname">{{ user.nickname }}</div>
        <div class="fields">
          <div v-if="remark" class="field">
            <span class="label">备注</span>
            <span class="value">{{ remark }}</span>
          </div>
          <div class="field">
            <span class="label">账号</span>
            <span class="value">{{ user.username }}</span>
          </div>
          <div class="field">
            <span class="label">电话</span>
            <span class="value">{{ user.phone || '未设置' }}</span>
          </div>
          <div class="field">
            <span class="label">性别</span>
            <span class="value">{{ genderText }}</span>
          </div>
          <div class="field">
            <span class="label">签名</span>
            <span class="value">{{ user.signature || '这个人很懒，什么都没留下' }}</span>
          </div>
        </div>
      </template>
    </div>
  </el-dialog>
</template>

<style scoped>
.dlg-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
}
.dlg-title {
  font-size: 16px;
  font-weight: 600;
  color: #303133;
}
.more-btn {
  cursor: pointer;
  color: #909399;
  font-size: 18px;
}
.more-btn:hover {
  color: #409eff;
}
.danger-item {
  color: #f56c6c;
}
.danger-item:hover {
  color: #f56c6c;
  background: #fef0f0;
}
.profile-card {
  display: flex;
  flex-direction: column;
  align-items: center;
  min-height: 120px;
}
.avatar {
  margin-bottom: 12px;
}
.nickname {
  font-size: 18px;
  font-weight: 600;
  color: #303133;
  margin-bottom: 16px;
}
.fields {
  width: 100%;
}
.field {
  display: flex;
  padding: 8px 4px;
  border-bottom: 1px solid #f0f2f5;
  font-size: 14px;
}
.field:last-child {
  border-bottom: none;
}
.label {
  width: 48px;
  color: #909399;
  flex-shrink: 0;
}
.value {
  color: #303133;
  word-break: break-all;
}
</style>

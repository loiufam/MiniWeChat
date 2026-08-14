<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { GroupRole, type GroupDetail } from '@miniwechat/shared'
import { groupApi } from '../api/http'
import { useAuthStore } from '../store/auth'
import { useContactStore } from '../store/contact'
import { useGroupStore } from '../store/group'
import { useChatStore } from '../store/chat'

const props = defineProps<{ modelValue: boolean; groupId: number }>()
const emit = defineEmits<{ (e: 'update:modelValue', v: boolean): void }>()

const auth = useAuthStore()
const contact = useContactStore()
const group = useGroupStore()
const chat = useChatStore()

const visible = computed({
  get: () => props.modelValue,
  set: (v) => emit('update:modelValue', v),
})

const detail = ref<GroupDetail | null>(null)
const loading = ref(false)

const myRole = computed(() => detail.value?.myRole ?? GroupRole.Member)
const isOwner = computed(() => myRole.value === GroupRole.Owner)
const canManage = computed(() => myRole.value >= GroupRole.Admin)

watch(
  () => [visible.value, props.groupId] as const,
  async ([v, gid]) => {
    if (v && gid) {
      await refresh()
    }
  },
  { immediate: true },
)

async function refresh(): Promise<void> {
  loading.value = true
  try {
    detail.value = await group.loadDetail(props.groupId)
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '加载群信息失败')
    visible.value = false
  } finally {
    loading.value = false
  }
}

// ---------- 群名 ----------
const editingName = ref(false)
const nameInput = ref('')
function startEditName(): void {
  if (!canManage.value) return
  nameInput.value = detail.value?.name ?? ''
  editingName.value = true
}
async function saveName(): Promise<void> {
  const name = nameInput.value.trim()
  if (!name || name === detail.value?.name) {
    editingName.value = false
    return
  }
  try {
    await groupApi.update(props.groupId, { name })
    editingName.value = false
    await refresh()
    await chat.loadConversations()
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '修改失败')
  }
}

// ---------- 公告 ----------
const editingAnn = ref(false)
const annInput = ref('')
function startEditAnn(): void {
  if (!canManage.value) return
  annInput.value = detail.value?.announcement ?? ''
  editingAnn.value = true
}
async function saveAnn(): Promise<void> {
  try {
    await groupApi.setAnnouncement(props.groupId, annInput.value.trim())
    editingAnn.value = false
    await refresh()
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '发布失败')
  }
}

// ---------- 我的群昵称 ----------
const editingAlias = ref(false)
const aliasInput = ref('')
const myAlias = computed(
  () => detail.value?.members.find((m) => m.userId === auth.user?.id)?.alias ?? '',
)
function startEditAlias(): void {
  aliasInput.value = myAlias.value
  editingAlias.value = true
}
async function saveAlias(): Promise<void> {
  try {
    await groupApi.setAlias(props.groupId, aliasInput.value.trim())
    editingAlias.value = false
    await refresh()
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '修改失败')
  }
}

// ---------- 邀请成员 ----------
const inviteVisible = ref(false)
const inviteSelected = ref<number[]>([])
const invitableFriends = computed(() => {
  const memberIds = new Set(detail.value?.members.map((m) => m.userId) ?? [])
  return contact.friends.filter((f) => !memberIds.has(f.userId))
})
function openInvite(): void {
  inviteSelected.value = []
  inviteVisible.value = true
}
async function submitInvite(): Promise<void> {
  if (inviteSelected.value.length === 0) {
    inviteVisible.value = false
    return
  }
  try {
    await groupApi.invite(props.groupId, inviteSelected.value)
    inviteVisible.value = false
    await refresh()
    ElMessage.success('已邀请')
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '邀请失败')
  }
}

// ---------- 成员操作 ----------
function canKick(role: GroupRole, userId: number): boolean {
  return canManage.value && userId !== auth.user?.id && role < myRole.value
}
async function kick(userId: number, nickname: string): Promise<void> {
  try {
    await ElMessageBox.confirm(`确定将「${nickname}」移出群聊？`, '移出成员', { type: 'warning' })
  } catch {
    return
  }
  try {
    await groupApi.removeMember(props.groupId, userId)
    await refresh()
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '移出失败')
  }
}
async function transfer(userId: number, nickname: string): Promise<void> {
  try {
    await ElMessageBox.confirm(`确定将群主转让给「${nickname}」？`, '转让群主', { type: 'warning' })
  } catch {
    return
  }
  try {
    await groupApi.transfer(props.groupId, userId)
    await refresh()
    ElMessage.success('已转让')
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '转让失败')
  }
}

// ---------- 退群 / 解散 ----------
async function quit(): Promise<void> {
  try {
    await ElMessageBox.confirm('确定退出该群聊？', '退出群聊', { type: 'warning' })
  } catch {
    return
  }
  try {
    await groupApi.quit(props.groupId)
    visible.value = false
    chat.closeActive()
    await Promise.all([group.loadGroups(), chat.loadConversations()])
    ElMessage.success('已退出群聊')
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '退出失败')
  }
}
async function dissolve(): Promise<void> {
  try {
    await ElMessageBox.confirm('解散后群聊将不可恢复，确定解散？', '解散群聊', { type: 'error' })
  } catch {
    return
  }
  try {
    await groupApi.dissolve(props.groupId)
    visible.value = false
    chat.closeActive()
    await Promise.all([group.loadGroups(), chat.loadConversations()])
    ElMessage.success('群聊已解散')
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '解散失败')
  }
}

function roleText(role: GroupRole): string {
  return role === GroupRole.Owner ? '群主' : role === GroupRole.Admin ? '管理员' : ''
}
</script>

<template>
  <el-drawer v-model="visible" title="群聊信息" size="340px" direction="rtl">
    <div v-loading="loading" class="group-info">
      <template v-if="detail">
        <!-- 群名 -->
        <div class="section">
          <div class="section-label">群名称</div>
          <div v-if="!editingName" class="editable" @click="startEditName">
            <span>{{ detail.name }}</span>
            <span v-if="canManage" class="edit-hint">修改</span>
          </div>
          <div v-else class="edit-row">
            <el-input v-model="nameInput" size="small" maxlength="64" @keyup.enter="saveName" />
            <el-button size="small" type="primary" @click="saveName">保存</el-button>
          </div>
        </div>

        <!-- 公告 -->
        <div class="section">
          <div class="section-label">群公告</div>
          <div v-if="!editingAnn" class="editable ann" @click="startEditAnn">
            <span>{{ detail.announcement || '暂无公告' }}</span>
            <span v-if="canManage" class="edit-hint">编辑</span>
          </div>
          <div v-else class="edit-col">
            <el-input v-model="annInput" type="textarea" :rows="3" maxlength="512" />
            <div class="edit-actions">
              <el-button size="small" @click="editingAnn = false">取消</el-button>
              <el-button size="small" type="primary" @click="saveAnn">发布</el-button>
            </div>
          </div>
        </div>

        <!-- 我的群昵称 -->
        <div class="section">
          <div class="section-label">我在本群的昵称</div>
          <div v-if="!editingAlias" class="editable" @click="startEditAlias">
            <span>{{ myAlias || '未设置' }}</span>
            <span class="edit-hint">修改</span>
          </div>
          <div v-else class="edit-row">
            <el-input v-model="aliasInput" size="small" maxlength="32" @keyup.enter="saveAlias" />
            <el-button size="small" type="primary" @click="saveAlias">保存</el-button>
          </div>
        </div>

        <!-- 成员 -->
        <div class="section">
          <div class="section-label">
            群成员（{{ detail.memberCount }}）
            <el-button size="small" text type="primary" @click="openInvite">+ 邀请</el-button>
          </div>
          <div class="member-grid">
            <div v-for="m in detail.members" :key="m.userId" class="member-cell">
              <el-dropdown
                v-if="canKick(m.role, m.userId) || (isOwner && m.userId !== auth.user?.id)"
                trigger="click"
              >
                <el-avatar :size="40" :src="m.avatar || undefined">
                  {{ (m.alias || m.nickname).charAt(0) }}
                </el-avatar>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item
                      v-if="canKick(m.role, m.userId)"
                      @click="kick(m.userId, m.alias || m.nickname)"
                    >
                      移出群聊
                    </el-dropdown-item>
                    <el-dropdown-item
                      v-if="isOwner && m.userId !== auth.user?.id"
                      @click="transfer(m.userId, m.alias || m.nickname)"
                    >
                      转让群主
                    </el-dropdown-item>
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
              <el-avatar v-else :size="40" :src="m.avatar || undefined">
                {{ (m.alias || m.nickname).charAt(0) }}
              </el-avatar>
              <span class="member-cell-name">{{ m.alias || m.nickname }}</span>
              <span v-if="roleText(m.role)" class="member-role">{{ roleText(m.role) }}</span>
            </div>
          </div>
        </div>

        <!-- 危险操作 -->
        <div class="danger">
          <el-button v-if="!isOwner" type="danger" plain @click="quit">退出群聊</el-button>
          <el-button v-else type="danger" @click="dissolve">解散群聊</el-button>
        </div>
      </template>
    </div>

    <!-- 邀请成员对话框 -->
    <el-dialog v-model="inviteVisible" title="邀请入群" width="360px" append-to-body>
      <el-checkbox-group v-model="inviteSelected" class="invite-picker">
        <el-checkbox
          v-for="f in invitableFriends"
          :key="f.userId"
          :value="f.userId"
          class="invite-item"
        >
          <div class="member-line">
            <el-avatar :size="28" :src="f.avatar || undefined">
              {{ (f.remark || f.nickname).charAt(0) }}
            </el-avatar>
            <span>{{ f.remark || f.nickname }}</span>
          </div>
        </el-checkbox>
      </el-checkbox-group>
      <el-empty
        v-if="invitableFriends.length === 0"
        description="好友都已在群里"
        :image-size="60"
      />
      <template #footer>
        <el-button @click="inviteVisible = false">取消</el-button>
        <el-button type="primary" :disabled="inviteSelected.length === 0" @click="submitInvite">
          邀请
        </el-button>
      </template>
    </el-dialog>
  </el-drawer>
</template>

<style scoped>
.group-info {
  display: flex;
  flex-direction: column;
  gap: 20px;
}
.section-label {
  font-size: 12px;
  color: #909399;
  margin-bottom: 8px;
  display: flex;
  justify-content: space-between;
  align-items: center;
}
.editable {
  display: flex;
  justify-content: space-between;
  align-items: center;
  font-size: 14px;
  color: #303133;
  cursor: pointer;
  padding: 6px 0;
}
.editable.ann {
  align-items: flex-start;
}
.edit-hint {
  font-size: 12px;
  color: #409eff;
  flex-shrink: 0;
  margin-left: 8px;
}
.edit-row {
  display: flex;
  gap: 8px;
}
.edit-col {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.edit-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
.member-grid {
  display: grid;
  grid-template-columns: repeat(5, 1fr);
  gap: 12px 8px;
}
.member-cell {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
}
.member-cell .el-avatar {
  cursor: pointer;
}
.member-cell-name {
  font-size: 11px;
  color: #606266;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.member-role {
  font-size: 10px;
  color: #e6a23c;
}
.danger {
  margin-top: 12px;
  display: flex;
  justify-content: center;
}
.invite-picker {
  display: flex;
  flex-direction: column;
  max-height: 300px;
  overflow-y: auto;
}
.invite-item {
  height: 40px;
}
.member-line {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}
</style>

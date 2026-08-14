<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { RedPacketStatus, type UserInfo } from '@miniwechat/shared'
import { userApi } from '../api/http'
import { useAuthStore } from '../store/auth'
import { useRedPacketStore } from '../store/redpacket'

const props = defineProps<{
  modelValue: boolean
  redPacketId: number
  /** 群成员昵称索引：userId -> 展示名（群昵称优先） */
  nameMap?: Map<number, { name: string; avatar: string }>
}>()

const emit = defineEmits<{ 'update:modelValue': [boolean] }>()

const auth = useAuthStore()
const rp = useRedPacketStore()

const loading = ref(false)
const userCache = ref<Map<number, UserInfo>>(new Map())

const visible = computed({
  get: () => props.modelValue,
  set: (v: boolean) => emit('update:modelValue', v),
})

const detail = computed(() => rp.details.get(props.redPacketId) ?? null)

const yuan = (fen: number): string => (fen / 100).toFixed(2)

const statusText = computed(() => {
  const d = detail.value
  if (!d) return ''
  if (d.status === RedPacketStatus.Expired) return '已过期，未领取金额已退回'
  if (d.status === RedPacketStatus.Finished || d.remainCount <= 0) {
    return `${d.totalCount} 个红包已被抢完`
  }
  return `已领取 ${d.totalCount - d.remainCount}/${d.totalCount} 个`
})

function displayName(userId: number): string {
  if (userId === auth.user?.id) return auth.user?.nickname ?? '我'
  const fromGroup = props.nameMap?.get(userId)?.name
  if (fromGroup) return fromGroup
  return userCache.value.get(userId)?.nickname ?? `用户${userId}`
}

function avatarOf(userId: number): string | undefined {
  if (userId === auth.user?.id) return auth.user?.avatar || undefined
  return props.nameMap?.get(userId)?.avatar || userCache.value.get(userId)?.avatar || undefined
}

/** 单聊场景 nameMap 为空，按需补拉领取人资料（失败则退回「用户{id}」占位） */
async function fillMissingUsers(ids: number[]): Promise<void> {
  const missing = ids.filter(
    (id) => id !== auth.user?.id && !props.nameMap?.has(id) && !userCache.value.get(id),
  )
  if (missing.length === 0) return
  const fetched = await Promise.all(missing.map((id) => userApi.getById(id).catch(() => null)))
  const next = new Map(userCache.value)
  fetched.forEach((u) => {
    if (u) next.set(u.id, u)
  })
  userCache.value = next
}

watch(
  () => [visible.value, props.redPacketId] as const,
  async ([open, id]) => {
    if (!open || !id) return
    loading.value = true
    try {
      const d = await rp.loadDetail(id)
      if (d) await fillMissingUsers(d.records.map((r) => r.userId))
    } finally {
      loading.value = false
    }
  },
  { immediate: true },
)

// 详情打开期间收到 redpacket.grabbed 推送 → store 会刷新详情，这里补齐新领取人的资料
watch(
  () => detail.value?.records.length ?? 0,
  () => {
    if (detail.value) void fillMissingUsers(detail.value.records.map((r) => r.userId))
  },
)
</script>

<template>
  <el-dialog v-model="visible" title="红包详情" width="400px" append-to-body>
    <div v-if="loading && !detail" class="rp-loading">加载中...</div>
    <div v-else-if="!detail" class="rp-loading">红包信息获取失败</div>
    <template v-else>
      <div class="rp-head">
        <div class="rp-blessing">{{ detail.blessing || '恭喜发财，大吉大利' }}</div>
        <div v-if="detail.myAmount > 0" class="rp-my-amount">¥{{ yuan(detail.myAmount) }}</div>
        <div class="rp-total">共 ¥{{ yuan(detail.totalAmount) }} · {{ statusText }}</div>
      </div>

      <el-divider class="rp-divider" />

      <div v-if="detail.records.length === 0" class="rp-empty">还没有人领取</div>
      <div v-else class="rp-records">
        <div v-for="r in detail.records" :key="r.userId" class="rp-record">
          <el-avatar :size="32" :src="avatarOf(r.userId)">
            {{ (displayName(r.userId) || '?').charAt(0) }}
          </el-avatar>
          <div class="rp-record-main">
            <div class="rp-record-name">
              {{ displayName(r.userId) }}
              <el-tag v-if="r.isLuckiest" size="small" type="warning" effect="plain">
                手气最佳
              </el-tag>
            </div>
            <div class="rp-record-time">{{ r.createdAt }}</div>
          </div>
          <div class="rp-record-amount">¥{{ yuan(r.amount) }}</div>
        </div>
      </div>
    </template>
  </el-dialog>
</template>

<style scoped>
.rp-loading,
.rp-empty {
  text-align: center;
  color: #909399;
  font-size: 13px;
  padding: 20px 0;
}
.rp-head {
  text-align: center;
}
.rp-blessing {
  font-size: 15px;
  color: #303133;
}
.rp-my-amount {
  font-size: 28px;
  font-weight: 600;
  color: #e6a23c;
  margin: 8px 0 4px;
}
.rp-total {
  font-size: 12px;
  color: #909399;
}
.rp-divider {
  margin: 14px 0;
}
.rp-records {
  max-height: 300px;
  overflow-y: auto;
}
.rp-record {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 2px;
}
.rp-record-main {
  flex: 1;
  min-width: 0;
}
.rp-record-name {
  font-size: 13px;
  color: #303133;
  display: flex;
  align-items: center;
  gap: 6px;
}
.rp-record-time {
  font-size: 11px;
  color: #b4b8bf;
  margin-top: 2px;
}
.rp-record-amount {
  font-size: 14px;
  color: #303133;
  flex-shrink: 0;
}
</style>

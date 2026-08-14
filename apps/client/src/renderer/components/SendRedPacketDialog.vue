<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { redPacketApi } from '../api/http'
import { ApiError } from '../api/http'

const props = defineProps<{
  modelValue: boolean
  conversationId: number
  /** 群会话的成员数，用于提示份数上限参考 */
  memberCount?: number
}>()

const emit = defineEmits<{
  'update:modelValue': [boolean]
  /** 发送成功：携带红包 ID，供父组件同步会话消息 */
  sent: [redPacketId: number]
}>()

/** 与服务端 Create 校验保持一致：份数 1~1000，每份至少 1 分 */
const MAX_COUNT = 1000
/** 单个红包总额上限（元），对齐服务端 redpacket.maxAmount = 20_000_000 分 */
const MAX_YUAN = 200000

const visible = computed({
  get: () => props.modelValue,
  set: (v: boolean) => emit('update:modelValue', v),
})

const amountYuan = ref<number | undefined>(undefined)
const count = ref<number>(1)
const blessing = ref('')
const submitting = ref(false)

watch(visible, (v) => {
  if (v) {
    amountYuan.value = undefined
    count.value = 1
    blessing.value = ''
  }
})

/** 元 → 分：先四舍五入到分再取整，规避浮点误差（0.1+0.2 !== 0.3） */
const totalFen = computed(() => Math.round((amountYuan.value ?? 0) * 100))

const perAvg = computed(() => {
  if (!totalFen.value || !count.value) return ''
  return (totalFen.value / count.value / 100).toFixed(2)
})

const invalidReason = computed(() => {
  if (!totalFen.value || totalFen.value <= 0) return '请输入金额'
  if (totalFen.value > MAX_YUAN * 100) return `单个红包不超过 ${MAX_YUAN} 元`
  if (!count.value || count.value < 1) return '请输入份数'
  if (count.value > MAX_COUNT) return `份数不超过 ${MAX_COUNT}`
  if (totalFen.value < count.value) return '金额需 ≥ 份数（每份至少 1 分）'
  return ''
})

async function submit(): Promise<void> {
  if (invalidReason.value || submitting.value) return
  submitting.value = true
  try {
    const { redPacketId } = await redPacketApi.create({
      conversationId: props.conversationId,
      totalAmount: totalFen.value,
      totalCount: count.value,
      blessing: blessing.value.trim() || '恭喜发财，大吉大利',
    })
    ElMessage.success('红包已发出')
    emit('sent', redPacketId)
    visible.value = false
  } catch (e) {
    ElMessage.error(e instanceof ApiError ? e.message : '发红包失败')
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <el-dialog v-model="visible" title="发红包" width="380px" append-to-body>
    <el-form label-width="72px" @submit.prevent>
      <el-form-item label="总金额">
        <el-input-number
          v-model="amountYuan"
          :min="0.01"
          :max="MAX_YUAN"
          :step="1"
          :precision="2"
          controls-position="right"
          placeholder="0.00"
          style="width: 100%"
        />
      </el-form-item>
      <el-form-item label="红包个数">
        <el-input-number
          v-model="count"
          :min="1"
          :max="MAX_COUNT"
          :step="1"
          :precision="0"
          controls-position="right"
          style="width: 100%"
        />
      </el-form-item>
      <el-form-item label="祝福语">
        <el-input
          v-model="blessing"
          maxlength="30"
          show-word-limit
          placeholder="恭喜发财，大吉大利"
        />
      </el-form-item>
    </el-form>

    <div class="rp-hint">
      <span v-if="perAvg">平均每个 ¥{{ perAvg }}，金额随机分配</span>
      <span v-if="props.memberCount" class="rp-member">当前群 {{ props.memberCount }} 人</span>
    </div>
    <div v-if="invalidReason && (amountYuan || count > 1)" class="rp-invalid">
      {{ invalidReason }}
    </div>

    <template #footer>
      <el-button @click="visible = false">取消</el-button>
      <el-button type="danger" :loading="submitting" :disabled="!!invalidReason" @click="submit">
        塞进红包
      </el-button>
    </template>
  </el-dialog>
</template>

<style scoped>
.rp-hint {
  display: flex;
  justify-content: space-between;
  font-size: 12px;
  color: #909399;
  padding: 0 4px;
}
.rp-member {
  color: #b4b8bf;
}
.rp-invalid {
  font-size: 12px;
  color: #f56c6c;
  padding: 6px 4px 0;
}
</style>

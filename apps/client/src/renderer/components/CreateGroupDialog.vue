<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { groupApi } from '../api/http'
import { useContactStore } from '../store/contact'
import { useChatStore } from '../store/chat'
import { useGroupStore } from '../store/group'

const props = defineProps<{ modelValue: boolean }>()
const emit = defineEmits<{ (e: 'update:modelValue', v: boolean): void }>()

const contact = useContactStore()
const chat = useChatStore()
const group = useGroupStore()

const visible = computed({
  get: () => props.modelValue,
  set: (v) => emit('update:modelValue', v),
})

const groupName = ref('')
const selected = ref<number[]>([])
const creating = ref(false)

watch(visible, (v) => {
  if (v) {
    groupName.value = ''
    selected.value = []
  }
})

const canCreate = computed(() => groupName.value.trim().length > 0 && selected.value.length > 0)

async function submit(): Promise<void> {
  if (!canCreate.value) {
    ElMessage.warning('请填写群名并至少选择一位好友')
    return
  }
  creating.value = true
  try {
    const detail = await groupApi.create({
      name: groupName.value.trim(),
      memberIds: selected.value,
    })
    await group.loadGroups()
    visible.value = false
    ElMessage.success('群聊创建成功')
    if (detail.conversationId) {
      await chat.openGroupConversation(detail.conversationId)
    }
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '创建失败')
  } finally {
    creating.value = false
  }
}
</script>

<template>
  <el-dialog v-model="visible" title="发起群聊" width="420px">
    <el-form label-width="60px">
      <el-form-item label="群名称">
        <el-input v-model="groupName" placeholder="请输入群名称" maxlength="64" />
      </el-form-item>
      <el-form-item label="选成员">
        <el-checkbox-group v-model="selected" class="member-picker">
          <el-checkbox
            v-for="f in contact.friends"
            :key="f.userId"
            :value="f.userId"
            class="member-item"
          >
            <div class="member-line">
              <el-avatar :size="28" :src="f.avatar || undefined">
                {{ (f.remark || f.nickname).charAt(0) }}
              </el-avatar>
              <span class="member-name">{{ f.remark || f.nickname }}</span>
            </div>
          </el-checkbox>
        </el-checkbox-group>
        <el-empty
          v-if="contact.friends.length === 0"
          description="暂无好友，先去添加好友"
          :image-size="60"
        />
      </el-form-item>
    </el-form>
    <template #footer>
      <span class="picked">已选 {{ selected.length }} 人</span>
      <el-button @click="visible = false">取消</el-button>
      <el-button type="primary" :loading="creating" :disabled="!canCreate" @click="submit">
        创建
      </el-button>
    </template>
  </el-dialog>
</template>

<style scoped>
.member-picker {
  display: flex;
  flex-direction: column;
  max-height: 260px;
  overflow-y: auto;
  width: 100%;
}
.member-item {
  height: 40px;
  margin-right: 0;
}
.member-line {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}
.member-name {
  font-size: 14px;
}
.picked {
  margin-right: auto;
  font-size: 12px;
  color: #909399;
}
</style>

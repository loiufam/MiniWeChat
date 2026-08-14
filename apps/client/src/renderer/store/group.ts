import { ref } from 'vue'
import { defineStore } from 'pinia'
import type { GroupInfo, GroupDetail } from '@miniwechat/shared'
import { groupApi } from '../api/http'

export const useGroupStore = defineStore('group', () => {
  const groups = ref<GroupInfo[]>([])
  /** 群详情缓存：groupId -> detail */
  const details = ref<Map<number, GroupDetail>>(new Map())

  async function loadGroups(): Promise<void> {
    groups.value = await groupApi.list()
  }

  async function loadDetail(groupId: number): Promise<GroupDetail> {
    const detail = await groupApi.detail(groupId)
    details.value.set(groupId, detail)
    return detail
  }

  /** 通过会话 id 反查群（会话列表项 targetId 即 groupId） */
  function groupByConversation(conversationId: number): GroupInfo | undefined {
    return groups.value.find((g) => g.conversationId === conversationId)
  }

  function reset(): void {
    groups.value = []
    details.value.clear()
  }

  return { groups, details, loadGroups, loadDetail, groupByConversation, reset }
})

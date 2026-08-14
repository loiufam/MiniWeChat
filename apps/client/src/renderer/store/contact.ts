import { ref } from 'vue'
import { defineStore } from 'pinia'
import type { FriendInfo, FriendRequestInfo } from '@miniwechat/shared'
import { friendApi } from '../api/http'

export const useContactStore = defineStore('contact', () => {
  const friends = ref<FriendInfo[]>([])
  /** 我收到的申请 */
  const requests = ref<FriendRequestInfo[]>([])
  /** 我发出的申请（含处理结果：待处理/已同意/已拒绝） */
  const sentRequests = ref<FriendRequestInfo[]>([])

  async function loadFriends(): Promise<void> {
    friends.value = await friendApi.list()
  }

  async function loadRequests(): Promise<void> {
    requests.value = await friendApi.requestList('received')
  }

  async function loadSentRequests(): Promise<void> {
    sentRequests.value = await friendApi.requestList('sent')
  }

  async function accept(id: number): Promise<void> {
    await friendApi.handleRequest(id, 'accept')
    await Promise.all([loadRequests(), loadFriends()])
  }

  async function reject(id: number): Promise<void> {
    await friendApi.handleRequest(id, 'reject')
    await loadRequests()
  }

  /** 删除好友（双向），删除后双方无法互发消息；服务端同时清理双方之间的申请记录 */
  async function remove(friendId: number): Promise<void> {
    await friendApi.delete(friendId)
    friends.value = friends.value.filter((f) => f.userId !== friendId)
    await Promise.all([loadRequests(), loadSentRequests()])
  }

  function isFriend(userId: number): boolean {
    return friends.value.some((f) => f.userId === userId)
  }

  return {
    friends,
    requests,
    sentRequests,
    loadFriends,
    loadRequests,
    loadSentRequests,
    accept,
    reject,
    remove,
    isFriend,
  }
})

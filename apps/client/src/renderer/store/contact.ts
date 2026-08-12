import { ref } from 'vue'
import { defineStore } from 'pinia'
import type { FriendInfo, FriendRequestInfo } from '@miniwechat/shared'
import { friendApi } from '../api/http'

export const useContactStore = defineStore('contact', () => {
  const friends = ref<FriendInfo[]>([])
  const requests = ref<FriendRequestInfo[]>([])

  async function loadFriends(): Promise<void> {
    friends.value = await friendApi.list()
  }

  async function loadRequests(): Promise<void> {
    requests.value = await friendApi.requestList('received')
  }

  async function accept(id: number): Promise<void> {
    await friendApi.handleRequest(id, 'accept')
    await Promise.all([loadRequests(), loadFriends()])
  }

  async function reject(id: number): Promise<void> {
    await friendApi.handleRequest(id, 'reject')
    await loadRequests()
  }

  return { friends, requests, loadFriends, loadRequests, accept, reject }
})

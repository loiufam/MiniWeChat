import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import type { UserInfo } from '@miniwechat/shared'
import { authApi, type TokenResp } from '../api/http'

const LS_KEYS = {
  accessToken: 'mw_access_token',
  refreshToken: 'mw_refresh_token',
  userInfo: 'mw_user_info',
} as const

export const useAuthStore = defineStore('auth', () => {
  const accessToken = ref(localStorage.getItem(LS_KEYS.accessToken) ?? '')
  const refreshToken = ref(localStorage.getItem(LS_KEYS.refreshToken) ?? '')
  const user = ref<UserInfo | null>(readUserInfo())

  const isLoggedIn = computed(() => !!accessToken.value)

  function readUserInfo(): UserInfo | null {
    try {
      const raw = localStorage.getItem(LS_KEYS.userInfo)
      return raw ? (JSON.parse(raw) as UserInfo) : null
    } catch {
      return null
    }
  }

  function setSession(resp: TokenResp): void {
    accessToken.value = resp.accessToken
    refreshToken.value = resp.refreshToken
    user.value = resp.userInfo
    localStorage.setItem(LS_KEYS.accessToken, resp.accessToken)
    localStorage.setItem(LS_KEYS.refreshToken, resp.refreshToken)
    localStorage.setItem(LS_KEYS.userInfo, JSON.stringify(resp.userInfo))
  }

  function setUser(info: UserInfo): void {
    user.value = info
    localStorage.setItem(LS_KEYS.userInfo, JSON.stringify(info))
  }

  function clear(): void {
    accessToken.value = ''
    refreshToken.value = ''
    user.value = null
    localStorage.removeItem(LS_KEYS.accessToken)
    localStorage.removeItem(LS_KEYS.refreshToken)
    localStorage.removeItem(LS_KEYS.userInfo)
  }

  /** 用 refreshToken 换新会话；失败返回 false */
  async function refreshSession(): Promise<boolean> {
    if (!refreshToken.value) {
      return false
    }
    try {
      const resp = await authApi.refresh(refreshToken.value)
      setSession(resp)
      return true
    } catch {
      return false
    }
  }

  async function logout(): Promise<void> {
    if (refreshToken.value) {
      try {
        await authApi.logout(refreshToken.value)
      } catch {
        // 服务端退出失败不阻塞本地清理
      }
    }
    clear()
  }

  return {
    accessToken,
    refreshToken,
    user,
    isLoggedIn,
    setSession,
    setUser,
    clear,
    refreshSession,
    logout,
  }
})

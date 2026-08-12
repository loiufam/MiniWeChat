import {
  ErrCode,
  type ConversationItem,
  type FriendInfo,
  type FriendRequestInfo,
  type MessageRecord,
  type UserInfo,
} from '@miniwechat/shared'
import { useAuthStore } from '../store/auth'
import router from '../router'

const API_BASE: string = import.meta.env.VITE_API_BASE ?? ''

interface ApiBody<T = unknown> {
  code: number
  message: string
  data?: T
}

export class ApiError extends Error {
  constructor(
    public readonly code: number,
    message: string,
  ) {
    super(message)
  }
}

async function rawRequest<T>(path: string, init?: RequestInit): Promise<ApiBody<T>> {
  const auth = useAuthStore()
  const headers: Record<string, string> = { 'Content-Type': 'application/json' }
  if (auth.accessToken) {
    headers.Authorization = `Bearer ${auth.accessToken}`
  }
  const resp = await fetch(`${API_BASE}${path}`, { ...init, headers })
  const body = (await resp.json()) as ApiBody<T>
  return body
}

/** 统一请求：携带 token，401(40001) 时自动刷新一次并重试 */
async function request<T>(path: string, init?: RequestInit, allowRetry = true): Promise<T> {
  const body = await rawRequest<T>(path, init)
  if (body.code === ErrCode.OK) {
    return body.data as T
  }
  if (body.code === ErrCode.Unauthorized && allowRetry) {
    const auth = useAuthStore()
    const ok = await auth.refreshSession()
    if (ok) {
      return request<T>(path, init, false)
    }
    auth.clear()
    void router.push('/login')
    throw new ApiError(body.code, '登录已过期，请重新登录')
  }
  throw new ApiError(body.code, body.message)
}

const jsonInit = (method: string, data?: unknown): RequestInit => ({
  method,
  body: data === undefined ? undefined : JSON.stringify(data),
})

// ---------- auth ----------

export interface TokenResp {
  accessToken: string
  refreshToken: string
  expiresIn: number
  userInfo: UserInfo
}

export const authApi = {
  register: (data: { username: string; password: string; nickname: string }) =>
    request<{ userId: number }>('/api/v1/auth/register', jsonInit('POST', data)),
  login: (data: { username: string; password: string; device?: string }) =>
    request<TokenResp>('/api/v1/auth/login', jsonInit('POST', data)),
  refresh: (refreshToken: string) =>
    request<TokenResp>('/api/v1/auth/refresh', jsonInit('POST', { refreshToken }), false),
  logout: (refreshToken: string) =>
    request<null>('/api/v1/auth/logout', jsonInit('POST', { refreshToken })),
}

// ---------- user ----------

export const userApi = {
  me: () => request<UserInfo>('/api/v1/user/me'),
  updateMe: (data: Partial<Pick<UserInfo, 'nickname' | 'avatar' | 'signature' | 'gender'>>) =>
    request<UserInfo>('/api/v1/user/me', jsonInit('PUT', data)),
  changePassword: (data: { oldPassword: string; newPassword: string }) =>
    request<null>('/api/v1/user/me/password', jsonInit('PUT', data)),
  search: (keyword: string) =>
    request<UserInfo[]>(`/api/v1/user/search?keyword=${encodeURIComponent(keyword)}`),
}

// ---------- friend ----------

export const friendApi = {
  list: () => request<FriendInfo[]>('/api/v1/friend/list'),
  sendRequest: (data: { toUserId: number; message: string }) =>
    request<{ requestId: number }>('/api/v1/friend/request', jsonInit('POST', data)),
  requestList: (type: 'received' | 'sent') =>
    request<FriendRequestInfo[]>(`/api/v1/friend/request/list?type=${type}`),
  handleRequest: (id: number, action: 'accept' | 'reject') =>
    request<null>(`/api/v1/friend/request/${id}`, jsonInit('PUT', { action })),
  setRemark: (friendId: number, remark: string) =>
    request<null>(`/api/v1/friend/${friendId}/remark`, jsonInit('PUT', { remark })),
  delete: (friendId: number) => request<null>(`/api/v1/friend/${friendId}`, jsonInit('DELETE')),
}

// ---------- conversation & message ----------

export const convApi = {
  openSingle: (targetUserId: number) =>
    request<{ conversationId: number }>(
      '/api/v1/conversation/single',
      jsonInit('POST', { targetUserId }),
    ),
  list: () => request<ConversationItem[]>('/api/v1/conversation/list'),
  updateSetting: (id: number, data: { isTop?: number; isMute?: number }) =>
    request<null>(`/api/v1/conversation/${id}/setting`, jsonInit('PUT', data)),
}

export const msgApi = {
  history: (conversationId: number, beforeSeq = 0, size = 30) =>
    request<MessageRecord[]>(
      `/api/v1/message/history?conversationId=${conversationId}&beforeSeq=${beforeSeq}&size=${size}`,
    ),
  sync: (conversationId: number, afterSeq: number) =>
    request<MessageRecord[]>(
      `/api/v1/message/sync?conversationId=${conversationId}&afterSeq=${afterSeq}`,
    ),
  recall: (msgId: number) => request<null>(`/api/v1/message/${msgId}/recall`, jsonInit('POST')),
}

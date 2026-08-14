import {
  ErrCode,
  type ConversationItem,
  type FileContent,
  type FriendInfo,
  type FriendRequestInfo,
  type GroupDetail,
  type GroupInfo,
  type MessageRecord,
  type RedPacketDetail,
  type RedPacketGrabResult,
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
  register: (data: { username: string; password: string; nickname: string; phone?: string }) =>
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
  updateMe: (
    data: Partial<Pick<UserInfo, 'nickname' | 'avatar' | 'signature' | 'gender' | 'phone'>>,
  ) => request<UserInfo>('/api/v1/user/me', jsonInit('PUT', data)),
  changePassword: (data: { oldPassword: string; newPassword: string }) =>
    request<null>('/api/v1/user/me/password', jsonInit('PUT', data)),
  search: (keyword: string) =>
    request<UserInfo[]>(`/api/v1/user/search?keyword=${encodeURIComponent(keyword)}`),
  getById: (id: number) => request<UserInfo>(`/api/v1/user/${id}`),
}

// ---------- upload ----------

/** 上传进度回调：percent 为 0~100 */
export type UploadProgress = (percent: number) => void

/** 基于 XHR 上传，支持进度回调（fetch 无法获取上传进度） */
function uploadRequest<T>(path: string, form: FormData, onProgress?: UploadProgress): Promise<T> {
  const auth = useAuthStore()
  return new Promise<T>((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('POST', `${API_BASE}${path}`)
    if (auth.accessToken) {
      xhr.setRequestHeader('Authorization', `Bearer ${auth.accessToken}`)
    }
    if (onProgress) {
      xhr.upload.onprogress = (e) => {
        if (e.lengthComputable) {
          onProgress(Math.round((e.loaded / e.total) * 100))
        }
      }
    }
    xhr.onload = () => {
      try {
        const body = JSON.parse(xhr.responseText) as ApiBody<T>
        if (body.code !== ErrCode.OK) {
          reject(new ApiError(body.code, body.message))
          return
        }
        resolve(body.data as T)
      } catch {
        reject(new ApiError(ErrCode.Internal, '上传响应解析失败'))
      }
    }
    xhr.onerror = () => reject(new ApiError(ErrCode.Internal, '网络异常，上传失败'))
    xhr.onabort = () => reject(new ApiError(ErrCode.Internal, '上传已取消'))
    xhr.send(form)
  })
}

export const uploadApi = {
  async image(
    file: File,
    category: 'avatar' | 'image' = 'image',
    onProgress?: UploadProgress,
  ): Promise<string> {
    const form = new FormData()
    form.append('file', file)
    form.append('category', category)
    const data = await uploadRequest<{ url: string }>('/api/v1/upload/image', form, onProgress)
    return data.url
  },
  file(file: File, onProgress?: UploadProgress): Promise<FileContent> {
    const form = new FormData()
    form.append('file', file)
    return uploadRequest<FileContent>('/api/v1/upload/file', form, onProgress)
  },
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

// ---------- group ----------

export const groupApi = {
  create: (data: { name: string; avatar?: string; memberIds: number[] }) =>
    request<GroupDetail>('/api/v1/group', jsonInit('POST', data)),
  list: () => request<GroupInfo[]>('/api/v1/group/list'),
  detail: (id: number) => request<GroupDetail>(`/api/v1/group/${id}`),
  update: (id: number, data: { name?: string; avatar?: string }) =>
    request<null>(`/api/v1/group/${id}`, jsonInit('PUT', data)),
  setAnnouncement: (id: number, announcement: string) =>
    request<null>(`/api/v1/group/${id}/announcement`, jsonInit('PUT', { announcement })),
  invite: (id: number, memberIds: number[]) =>
    request<null>(`/api/v1/group/${id}/invite`, jsonInit('POST', { memberIds })),
  removeMember: (id: number, userId: number) =>
    request<null>(`/api/v1/group/${id}/member/${userId}`, jsonInit('DELETE')),
  quit: (id: number) => request<null>(`/api/v1/group/${id}/quit`, jsonInit('POST')),
  transfer: (id: number, userId: number) =>
    request<null>(`/api/v1/group/${id}/transfer`, jsonInit('POST', { userId })),
  dissolve: (id: number) => request<null>(`/api/v1/group/${id}`, jsonInit('DELETE')),
  setAlias: (id: number, alias: string) =>
    request<null>(`/api/v1/group/${id}/alias`, jsonInit('PUT', { alias })),
}

// ---------- conversation & message ----------

export const convApi = {
  openSingle: (targetUserId: number) =>
    request<{ conversationId: number }>(
      '/api/v1/conversation/single',
      jsonInit('POST', { targetUserId }),
    ),
  list: () => request<ConversationItem[]>('/api/v1/conversation/list'),
  /** 删除会话记录（仅本人视角：列表隐藏 + 历史清空） */
  remove: (id: number) => request<null>(`/api/v1/conversation/${id}`, jsonInit('DELETE')),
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

// ---------- red packet ----------

export const redPacketApi = {
  /** 发红包：totalAmount 单位为分 */
  create: (data: {
    conversationId: number
    totalAmount: number
    totalCount: number
    blessing?: string
  }) =>
    request<{ redPacketId: number; messageId?: number }>(
      '/api/v1/redpacket',
      jsonInit('POST', data),
    ),
  /** 抢红包（高并发接口）；已抢完/已领过/已过期均以 ApiError.code 返回 */
  grab: (id: number) =>
    request<RedPacketGrabResult>(`/api/v1/redpacket/${id}/grab`, jsonInit('POST')),
  detail: (id: number) => request<RedPacketDetail>(`/api/v1/redpacket/${id}`),
}

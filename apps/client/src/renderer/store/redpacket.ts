import { ref } from 'vue'
import { defineStore } from 'pinia'
import {
  ErrCode,
  RedPacketStatus,
  type RedPacketDetail,
  type RedPacketGrabbedPayload,
} from '@miniwechat/shared'
import { ApiError, redPacketApi } from '../api/http'

/**
 * 红包气泡的本地视图状态。
 * 服务端是唯一事实源：抢红包结果、剩余份数、是否已领取都以接口/推送为准，
 * 这里只缓存展示所需的快照，避免每个气泡重复请求详情。
 */
export interface RedPacketView {
  id: number
  /** 是否已抢完（remainCount 归零或服务端标记 finished） */
  finished: boolean
  /** 我是否已领取 */
  grabbedByMe: boolean
  /** 我领到的金额（分），未领取为 0 */
  myAmount: number
  /** 剩余份数，-1 表示尚未拉到过快照 */
  remainCount: number
  /** 是否已过期 */
  expired: boolean
}

const emptyView = (id: number): RedPacketView => ({
  id,
  finished: false,
  grabbedByMe: false,
  myAmount: 0,
  remainCount: -1,
  expired: false,
})

export const useRedPacketStore = defineStore('redpacket', () => {
  /** redPacketId -> 视图状态 */
  const views = ref<Map<number, RedPacketView>>(new Map())
  /** redPacketId -> 完整详情（打开详情弹窗时才拉取） */
  const details = ref<Map<number, RedPacketDetail>>(new Map())
  /** 正在抢的红包，用于按钮防重入 */
  const grabbing = ref<Set<number>>(new Set())

  const inflightViews = new Set<number>()

  function view(id: number): RedPacketView {
    return views.value.get(id) ?? emptyView(id)
  }

  function patch(id: number, part: Partial<RedPacketView>): void {
    views.value.set(id, { ...view(id), ...part, id })
  }

  function applyDetail(d: RedPacketDetail): void {
    details.value.set(d.id, d)
    patch(d.id, {
      finished: d.status === RedPacketStatus.Finished || d.remainCount <= 0,
      expired: d.status === RedPacketStatus.Expired,
      grabbedByMe: d.myAmount > 0,
      myAmount: d.myAmount,
      remainCount: d.remainCount,
    })
  }

  /**
   * 确保气泡有可展示的状态快照。
   * 同一红包并发调用只会真正发一次请求（气泡渲染与事件推送可能同时触发）。
   */
  async function ensureView(id: number): Promise<void> {
    if (!id || views.value.has(id) || inflightViews.has(id)) return
    inflightViews.add(id)
    try {
      applyDetail(await redPacketApi.detail(id))
    } catch {
      // 拉取失败不阻塞消息渲染，气泡按「未知状态」展示，点击时会再次校验
    } finally {
      inflightViews.delete(id)
    }
  }

  /** 强制刷新详情（打开详情弹窗、抢完后同步手气最佳） */
  async function loadDetail(id: number): Promise<RedPacketDetail | null> {
    try {
      const d = await redPacketApi.detail(id)
      applyDetail(d)
      return d
    } catch {
      return null
    }
  }

  /**
   * 抢红包。返回抢到的金额（分）。
   * 「已抢完/已领过/已过期」是正常业务结果而非异常，统一转成 reason 交由 UI 展示，
   * 同时把服务端结论写回本地状态，避免用户反复点击已失效的红包。
   */
  async function grab(
    id: number,
  ): Promise<{ ok: true; amount: number } | { ok: false; reason: string }> {
    if (grabbing.value.has(id)) return { ok: false, reason: '正在领取中' }
    grabbing.value = new Set(grabbing.value).add(id)
    try {
      const res = await redPacketApi.grab(id)
      patch(id, {
        grabbedByMe: true,
        myAmount: res.amount,
        remainCount: res.remainCount,
        finished: res.isFinished,
      })
      void loadDetail(id)
      return { ok: true, amount: res.amount }
    } catch (e) {
      if (e instanceof ApiError) {
        switch (e.code) {
          case ErrCode.RedPacketEmpty:
            patch(id, { finished: true, remainCount: 0 })
            break
          case ErrCode.RedPacketGrabbed:
            patch(id, { grabbedByMe: true })
            void loadDetail(id) // 已领过：补回我的金额用于气泡展示
            break
          case ErrCode.RedPacketExpired:
            patch(id, { expired: true })
            break
        }
        return { ok: false, reason: e.message }
      }
      return { ok: false, reason: '领取失败，请重试' }
    } finally {
      const next = new Set(grabbing.value)
      next.delete(id)
      grabbing.value = next
    }
  }

  /** 处理 redpacket.grabbed 广播：实时更新已领进度 */
  function onGrabbed(p: RedPacketGrabbedPayload, myUserId?: number): void {
    const part: Partial<RedPacketView> = {
      remainCount: p.remainCount,
      finished: p.isFinished,
    }
    if (p.userId === myUserId) part.grabbedByMe = true
    patch(p.redPacketId, part)
    // 详情弹窗开着时同步领取名单
    if (details.value.has(p.redPacketId)) {
      void loadDetail(p.redPacketId)
    }
  }

  return { views, details, grabbing, view, ensureView, loadDetail, grab, onGrabbed }
})

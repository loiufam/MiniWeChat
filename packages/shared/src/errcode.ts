/** 业务错误码（事实源：docs/04 第 4 节） */
export const ErrCode = {
  OK: 0,
  BadRequest: 40000,
  Unauthorized: 40001,
  Forbidden: 40003,
  NotFound: 40404,
  UsernameExists: 40901,
  AlreadyFriend: 40902,
  DuplicateMessage: 40903,
  NotFriend: 40904,
  NotConversationMember: 40905,
  RedPacketEmpty: 40906,
  RedPacketGrabbed: 40907,
  RedPacketExpired: 40908,
  RateLimited: 42901,
  Internal: 50000,
} as const

export type ErrCodeValue = (typeof ErrCode)[keyof typeof ErrCode]

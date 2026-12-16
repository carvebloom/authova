import { ApiError } from './client'

// An HTTP success without the expected state acknowledgement is not evidence
// that a credential mutation failed; classify it as unknown and reconcile.
export function unknownAcknowledgement(): never {
  throw new ApiError({
    status: 503,
    code: 'outcome_unknown',
    detail: '服务端状态变更响应不完整，请读取当前状态核对；系统不会自动重试。',
  })
}

export interface ListOptions {
  cursor?: string
  limit?: number
}

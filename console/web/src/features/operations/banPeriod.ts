import { ApiError } from '../../api/client'

export const periods = [
  ['1', '1 小时'],
  ['24', '24 小时'],
  ['168', '7 天'],
  ['720', '30 天'],
  ['custom', '自定义时间'],
  ['permanent', '永久'],
] as const
export type Period = (typeof periods)[number][0]

export function banUntil(period: Period, custom: string, now = new Date()) {
  if (period === 'permanent') return 0
  const limit = new Date(now)
  limit.setUTCFullYear(limit.getUTCFullYear() + 1)
  const time = period === 'custom' ? Date.parse(custom) : now.getTime() + Number(period) * 3600000
  const seconds = Math.floor(time / 1000)
  if (
    !Number.isSafeInteger(seconds) ||
    seconds <= 0 ||
    seconds <= Math.floor(now.getTime() / 1000) ||
    time > limit.getTime()
  )
    throw new ApiError({ status: 400, detail: '请选择未来一年内的到期时间。' })
  return seconds
}

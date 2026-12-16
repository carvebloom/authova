import { apiFetch, ApiError } from './client'
export type Policy = { hours: number; limit: number; overflow: string }
type Settings = { version: number; policy: Policy }

export async function readPolicy(path: string, signal: AbortSignal) {
  const settings = await apiFetch<Settings>(path, { signal })
  const p = settings?.policy
  if (
    !Number.isSafeInteger(settings?.version) ||
    settings.version < 0 ||
    !Number.isSafeInteger(p?.hours) ||
    p.hours < 1 ||
    p.hours > 720 ||
    !Number.isSafeInteger(p.limit) ||
    p.limit < 0 ||
    p.limit > 50 ||
    !(p.overflow === 'reject' || (p.overflow === 'oldest' && p.limit > 0))
  )
    throw Error('会话策略格式异常')
  return settings
}
export async function savePolicy(path: string, version: number, current: Policy, reason: string) {
  const ack = await apiFetch<Settings>(path, {
    method: 'POST',
    body: { version, ...current, reason },
  })
  if (
    ack?.version !== version + 1 ||
    ack.policy?.hours !== current.hours ||
    ack.policy.limit !== current.limit ||
    ack.policy.overflow !== current.overflow
  )
    throw new ApiError({ status: 0, detail: '返回策略不匹配，请重新读取。' })
}

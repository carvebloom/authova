import { apiFetch } from '../../api/client'
import { useAsync } from '../../shared/hooks/useAsync'
import { commands, endpoint, type Command } from './accountTypes'

type Access = {
  actions: Command[]
  review_actions: Command[]
  bulk_review_actions: Command[]
  review: boolean
  direct: boolean
}
export function useOperationAccess(app: string, enabled: boolean) {
  return useAsync<Access | null>(app + ':operations-access:' + enabled, async (signal) => {
    if (!enabled) return null
    const result = await apiFetch<Access>(endpoint(app), { query: { view: 'access' }, signal })
    if (
      !Array.isArray(result?.actions) ||
      !result.actions.every((k) => typeof k === 'string' && Object.hasOwn(commands, k)) ||
      ![result.review_actions, result.bulk_review_actions].every(
        (list) =>
          Array.isArray(list) && list.every((k) => result.review && result.actions.includes(k)),
      ) ||
      (result.review && result.direct) ||
      typeof result.review !== 'boolean' ||
      typeof result.direct !== 'boolean'
    )
      throw new Error('权限响应格式异常')
    return result
  })
}

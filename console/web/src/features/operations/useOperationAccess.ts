import { apiFetch } from '../../api/client'
import { useAsync } from '../../shared/hooks/useAsync'
import { endpoint, type Command } from './accountTypes'

type Access = { actions: Command[]; review: boolean; direct: boolean }
export function useOperationAccess(app: string, enabled: boolean) {
  return useAsync<Access | null>(app + ':operations-access:' + enabled, async (signal) => {
    if (!enabled) return null
    const result = await apiFetch<Access>(endpoint(app), { query: { view: 'access' }, signal })
    if (
      !Array.isArray(result?.actions) ||
      typeof result.review !== 'boolean' ||
      typeof result.direct !== 'boolean'
    )
      return null
    return result
  })
}

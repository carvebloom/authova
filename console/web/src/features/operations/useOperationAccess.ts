import { readAccess } from '../../api/governance'
import { useAsync } from '../../shared/hooks/useAsync'
export function useOperationAccess(app: string, enabled: boolean) {
  return useAsync(app + ':operations-access:' + enabled, (signal) =>
    enabled ? readAccess(app, signal) : Promise.resolve(null),
  )
}

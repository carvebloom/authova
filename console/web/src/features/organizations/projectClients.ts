import type { Client } from '../../api/types'
import type { Organization } from '../../api/organizations'

export function projectClients(items: Client[], org: Organization) {
  return items.filter(
    (c) =>
      c.app_id === org.identity_app_id &&
      (c.organization_id === undefined || c.organization_id === org.id) &&
      !c.system &&
      c.client_id &&
      (c.kind === undefined || c.kind === 'public' || c.kind === 'confidential') &&
      c.grant_types.includes('authorization_code'),
  )
}

import { useParams } from 'react-router-dom'
import { useSession } from '../session/useSession'
import { EmptyState } from '../../shared/components/States'
import { Directory } from './OrganizationDirectory'
import { Detail } from './OrganizationDetail'

export function OrganizationsPage() {
  const { orgId } = useParams()
  const { canManageOperators } = useSession()
  if (!canManageOperators) return <EmptyState title="仅平台所有者可以管理团队组织" />
  return orgId ? <Detail key={orgId} id={orgId} /> : <Directory />
}

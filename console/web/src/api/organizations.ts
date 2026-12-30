import { ApiError, apiFetch } from './client'
import type { components } from './generated/management'
type Schema = components['schemas']
export type Organization = Schema['Organization']
export type Member = Schema['OrganizationMember']
export type Role = Schema['OrganizationMemberPatch']['role']
export type Admission = Schema['OrganizationClientAdmission']

const root = '/organizations'
const path = (org: string) => root + '/' + encodeURIComponent(org)
const members = (org: string) => path(org) + '/members'
const member = (org: string, user: string) => members(org) + '/' + encodeURIComponent(user)
const grant = (org: string, user: string, client: string) =>
  member(org, user) + '/clients/' + encodeURIComponent(client)

function requireAck(valid: unknown): asserts valid {
  if (!valid)
    throw new ApiError({
      status: 0,
      code: 'outcome_unknown',
      detail: '返回对象或版本不匹配，请先核对最新状态。',
    })
}

export function listOrganizations(cursor?: string, search = '', activeOnly = false) {
  return apiFetch<Schema['OrganizationPage']>(root, {
    query: {
      cursor,
      limit: 20,
      search: search || undefined,
      active_only: activeOnly ? 'true' : undefined,
    },
  })
}
export async function createOrganization(
  body: Schema['OrganizationCreate'],
  idempotencyKey: string,
  expectedRealm?: string,
) {
  const result = await apiFetch<Schema['OrganizationResult']>(root, {
    method: 'POST',
    expectedStatus: 201,
    body,
    idempotencyKey,
  })
  const org = result?.organization
  requireAck(
    org?.id &&
      org.slug === body.slug &&
      org.name === body.name &&
      org.identity_app_id &&
      org.identity_app_id === result?.app?.id &&
      (!body.share_realm_with ||
        (!!expectedRealm &&
          expectedRealm === org.identity_app_id &&
          org.id !== body.share_realm_with)) &&
      org.status === 'pending_bootstrap' &&
      org.config_version === 1,
  )
  return org
}
export async function getOrganization(id: string) {
  const result = await apiFetch<Schema['OrganizationResult']>(path(id))
  if (
    result?.organization?.id !== id ||
    !result.app?.id ||
    result.app.id !== result.organization.identity_app_id ||
    result.app.id === id ||
    !Number.isSafeInteger(result.organization.config_version) ||
    result.organization.config_version < 1 ||
    !['pending_bootstrap', 'disabled', 'active'].includes(result.organization.status)
  )
    throw new ApiError({ status: 502, detail: '组织与身份域不一致。' })
  return result
}
export async function changeStatus(
  org: Organization,
  status: 'active' | 'disabled',
  reason: string,
) {
  const result = await apiFetch<Organization>(path(org.id), {
    method: 'PUT',
    expectedStatus: 200,
    body: { config_version: org.config_version, status, reason },
  })
  requireAck(
    result?.id === org.id &&
      result.identity_app_id === org.identity_app_id &&
      result.status === status &&
      result.config_version === org.config_version + 1,
  )
}
export async function listMembers(org: Organization, cursor?: string) {
  const page = await apiFetch<Schema['OrganizationMemberPage']>(members(org.id), {
    query: { cursor, limit: 20 },
  })
  if (
    !Array.isArray(page?.items) ||
    page.items.some(
      (item) =>
        !item?.id ||
        !item.user_id ||
        item.organization_id !== org.id ||
        item.app_id !== org.identity_app_id ||
        !Number.isSafeInteger(item.config_version) ||
        item.config_version < 1 ||
        !['active', 'disabled'].includes(item.status) ||
        !['owner', 'admin', 'member'].includes(item.role),
    )
  )
    throw new ApiError({ status: 502, detail: '成员列表与当前组织或身份域不符。' })
  return page
}
export async function saveMember(
  org: Organization,
  user: string,
  body: Schema['OrganizationMemberPatch'],
) {
  const result = await apiFetch<Member>(member(org.id, user), {
    method: 'PUT',
    expectedStatus: 200,
    body,
  })
  requireAck(
    result?.id &&
      result.organization_id === org.id &&
      result.app_id === org.identity_app_id &&
      result.user_id === user &&
      result.role === body.role &&
      result.status === body.status &&
      result.config_version === body.config_version + 1,
  )
}
function matches(value: Admission, subject: Member, client: string) {
  return (
    value?.id &&
    value.member_id === subject.id &&
    value.app_id === subject.app_id &&
    value.organization_id === subject.organization_id &&
    value.client_id === client &&
    Number.isSafeInteger(value.config_version) &&
    value.config_version > 0 &&
    ['active', 'revoked'].includes(value.status)
  )
}
export async function getAdmission(subject: Member, client: string) {
  try {
    const value = await apiFetch<Admission>(grant(subject.organization_id, subject.user_id, client))
    if (!matches(value, subject, client))
      throw new ApiError({ status: 502, detail: '准入记录与当前成员或客户端不一致。' })
    return value
  } catch (error) {
    if (error instanceof ApiError && error.status === 404 && error.code === 'not_found') return null
    throw error
  }
}
export async function saveAdmission(
  subject: Member,
  client: string,
  body: Schema['OrganizationAdmissionPatch'],
) {
  const value = await apiFetch<Admission>(grant(subject.organization_id, subject.user_id, client), {
    method: 'PUT',
    expectedStatus: 200,
    body,
  })
  requireAck(
    matches(value, subject, client) &&
      value.status === body.status &&
      value.config_version === body.config_version + 1,
  )
}

// A missing grant is authoritative only for a verified snapshot of this
// client and member. A stale row must not look like an unassigned member.
export async function projectAdmissions(
  org: Organization,
  client: string,
  page: Member[],
  cursor: string | undefined,
  signal: AbortSignal,
) {
  if (!page.length) return []
  const result = await apiFetch<Schema['OrganizationMemberPage']>(members(org.id), {
    signal,
    query: { client_id: client, cursor, limit: page.length },
  })
  const grants = result.admissions
  if (
    result.admission_client_id !== client ||
    !Array.isArray(result.items) ||
    !Array.isArray(grants) ||
    result.items.length > page.length ||
    grants.length > result.items.length ||
    new Set(result.items.map((m) => m.id)).size !== result.items.length ||
    new Set(grants.map((g) => g.member_id)).size !== grants.length ||
    grants.some((g) => !result.items.some((m) => m.id === g.member_id))
  ) {
    throw new ApiError({ status: 502, detail: '项目准入结果不完整，请重新读取。' })
  }
  return page.map((person, i) => {
    const row = result.items[i]
    if (
      !row ||
      row.id !== person.id ||
      row.organization_id !== org.id ||
      row.user_id !== person.user_id ||
      row.app_id !== org.identity_app_id ||
      row.config_version !== person.config_version ||
      row.status !== person.status ||
      row.role !== person.role
    )
      return undefined
    const grant = grants.find((g) => g.member_id === person.id)
    if (!grant) return null
    return matches(grant, person, client) ? grant : undefined
  })
}

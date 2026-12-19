import { apiFetch, ApiError } from './client'
import { isCommand, endpoint, type Command, type RecordRow } from './accountTypes'
export type Access = {
  actions: Command[]
  review_actions: Command[]
  bulk_review_actions: Command[]
  review: boolean
  direct: boolean
}
export async function readAccess(app: string, signal: AbortSignal) {
  const result = await apiFetch<Access>(endpoint(app), { query: { view: 'access' }, signal })
  if (
    !Array.isArray(result?.actions) ||
    !result.actions.every((k) => isCommand(k)) ||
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
}
export async function submitUsers(
  app: string,
  action: Command,
  reason: string,
  until: number,
  rows: RecordRow[],
) {
  const ack = await apiFetch<{ changed: number; pending?: string }>(endpoint(app), {
    method: 'POST',
    body: {
      action,
      reason,
      until,
      targets: rows.map(({ id, epoch, revision }) => ({ id, epoch, revision })),
    },
  })
  if (
    !(typeof ack?.pending === 'string' && ack.pending.length > 0 && ack.changed === 0) &&
    !(ack?.pending === undefined && ack?.changed === rows.length)
  )
    throw new ApiError({
      status: 0,
      code: 'outcome_unknown',
      detail: '修改结果未核实，请刷新。',
    })
  return ack
}
export type Profile = 'default' | 'strict' | 'readonly' | 'support' | 'security'
type Rule = { principal: string; revision: number; profile: Profile; expires: number }

export function isTemporary(profile: Profile) {
  return profile === 'support' || profile === 'security'
}

function matchesRule(rule: Rule, principal: string) {
  if (
    !rule ||
    rule.principal !== principal ||
    !Number.isSafeInteger(rule.revision) ||
    rule.revision < 0
  )
    return false
  if (rule.revision === 0 && rule.profile !== 'default') return false
  if (!principal)
    return (rule.profile === 'default' || rule.profile === 'strict') && rule.expires === 0
  if (isTemporary(rule.profile))
    return Number.isSafeInteger(rule.expires) && rule.expires > 0 && rule.expires <= 8640000000000
  return (rule.profile === 'default' || rule.profile === 'readonly') && rule.expires === 0
}

export async function readRule(path: string, principal: string, signal: AbortSignal) {
  const rule = await apiFetch<Rule>(path, { signal, query: { view: 'rule', principal } })
  if (!matchesRule(rule, principal)) throw Error('权限策略不匹配')
  return rule
}
export async function saveRule(
  path: string,
  rule: Rule,
  principal: string,
  change: Profile,
  hours: number,
  reason: string,
) {
  const expires = isTemporary(change) ? Math.floor(Date.now() / 1000) + hours * 3600 : 0
  const result = await apiFetch<Rule>(path, {
    method: 'POST',
    query: { view: 'rule' },
    body: {
      principal,
      profile: change,
      expires,
      revision: rule.revision,
      reason,
    },
  })
  if (
    !matchesRule(result, principal) ||
    result.revision !== rule.revision + 1 ||
    result.profile !== change ||
    result.expires !== expires
  )
    throw new ApiError({ status: 0, code: 'outcome_unknown', detail: '保存结果未核实。' })
}

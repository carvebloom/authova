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
type Rule = { principal: string; revision: number; profile: string; expires: number }
export async function readRule(path: string, principal: string, signal: AbortSignal) {
  const rule = await apiFetch<Rule>(path, { signal, query: { view: 'rule', principal } })
  if (rule.principal !== principal || !Number.isSafeInteger(rule.revision) || rule.revision < 0)
    throw Error('权限策略不匹配')
  return rule
}
export async function saveRule(
  path: string,
  rule: Rule,
  principal: string,
  change: string,
  hours: number,
  reason: string,
) {
  const result = await apiFetch<Rule>(path, {
    method: 'POST',
    query: { view: 'rule' },
    body: {
      principal,
      profile: change,
      expires: ['support', 'security'].includes(change)
        ? Math.floor(Date.now() / 1000) + hours * 3600
        : 0,
      revision: rule.revision,
      reason,
    },
  })
  if (
    result?.revision !== rule.revision + 1 ||
    result.profile !== change ||
    result.principal !== principal
  )
    throw new ApiError({ status: 0, code: 'outcome_unknown', detail: '保存结果未核实。' })
}
